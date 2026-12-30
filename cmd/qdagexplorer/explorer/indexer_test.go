package explorer

import (
	"bytes"
	"encoding/hex"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/app/rpc/rpccontext"
	"github.com/QuantumDAG/QDAG/v2/app/rpc/rpchandlers"
	"github.com/QuantumDAG/QDAG/v2/domain"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/vfs"
)

// consensusDomain is a domain of which only the consensus is there.
type consensusDomain struct {
	domain.Domain
	consensus externalapi.Consensus
}

func (d *consensusDomain) Consensus() externalapi.Consensus { return d.consensus }

type testIndex struct {
	t       *testing.T
	context *rpccontext.Context
	params  *dagconfig.Params
	indexer *indexer
	state   *State
	limit   uint32
	removed int
}

func newTestIndex(t *testing.T, tc externalapi.Consensus, params *dagconfig.Params, limit uint32) *testIndex {
	store, err := OpenStore("", &pebble.Options{FS: vfs.NewMem()})
	if err != nil {
		t.Fatalf("OpenStore: %+v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return &testIndex{
		t: t, params: params, limit: limit,
		context: &rpccontext.Context{Domain: &consensusDomain{consensus: tc}},
		indexer: newIndexer(store, nil, params, true, nil),
		state: &State{
			Schema: schemaVersion, Network: params.Name, Genesis: params.GenesisHash.String(),
			Cursor: params.GenesisHash.String(),
		},
	}
}

// follow brings the index to the consensus's tip, in pieces of limit chain blocks, over the real RPC handler and the
// messages' wire format.
func (x *testIndex) follow() {
	x.t.Helper()
	for {
		response, err := rpchandlers.HandleGetChainUpdates(x.context, nil,
			appmessage.NewGetChainUpdatesRequestMessage(x.state.Cursor, x.limit))
		if err != nil {
			x.t.Fatalf("HandleGetChainUpdates: %+v", err)
		}
		updates := overTheWire(x.t, response).(*appmessage.GetChainUpdatesResponseMessage)
		if updates.Error != nil || updates.StartHashUnknown {
			x.t.Fatalf("HandleGetChainUpdates from %s: %+v", x.state.Cursor, updates)
		}
		x.removed += len(updates.RemovedChainBlockHashes)
		x.state, err = x.indexer.applyUpdates(x.state, updates)
		if err != nil {
			x.t.Fatalf("applyUpdates: %+v", err)
		}
		if updates.IsAtTip {
			return
		}
	}
}

// dump returns the records under the prefixes that must not depend on how the index got to where it is.
func (x *testIndex) dump() map[string][]byte {
	records := make(map[string][]byte)
	view := x.indexer.store.View()
	defer view.Close()
	for _, prefix := range []byte{keyChain, keyMerge, keySpender, keyAddress, keyHistory, keyCoin, keyRich, keyHour, keyLatest, keyPayment, keyTransaction} {
		err := view.scanPrefix([]byte{prefix}, false, func(k, value []byte) (bool, error) {
			if prefix == keyTransaction && k[33] != partAcceptance {
				return true, nil // Blocks that left the chain and were never merged again stay known
			}
			if prefix == keyHour && bytes.Count(value, []byte{0}) == len(value) {
				return true, nil
			}
			records[hex.EncodeToString(k)] = append([]byte{}, value...)
			return true, nil
		})
		if err != nil {
			x.t.Fatalf("scanPrefix: %+v", err)
		}
	}
	return records
}

// checkSums requires the records to agree with each other.
func (x *testIndex) checkSums() {
	x.t.Helper()
	view := x.indexer.store.View()
	defer view.Close()
	coins, balances, rich, addresses := uint64(0), uint64(0), uint64(0), uint64(0)
	check := func(err error) {
		if err != nil {
			x.t.Fatalf("%+v", err)
		}
	}
	check(view.scanPrefix([]byte{keyCoin}, false, func(_, value []byte) (bool, error) {
		d := decoder{data: value}
		coins += d.uint()
		return true, d.err
	}))
	check(view.scanPrefix([]byte{keyAddress}, false, func(k, value []byte) (bool, error) {
		address, err := decodeAddressRecord(value)
		if err != nil {
			return false, err
		}
		addresses++
		balances += address.Balance
		if address.Received-address.Sent != address.Balance {
			x.t.Errorf("an address received %d and sent %d but holds %d", address.Received, address.Sent, address.Balance)
		}
		today, err := view.balanceAt(scriptID(k[1:]), uint32(x.state.CursorTime/millisecondsPerDay))
		if today != address.Balance {
			x.t.Errorf("today's balance is %d and not %d", today, address.Balance)
		}
		return true, err
	}))
	last := ^uint64(0)
	check(view.scanRich(func(balance uint64, _ scriptID) (bool, error) {
		if balance > last {
			x.t.Errorf("the rich list goes from %d up to %d", last, balance)
		}
		last = balance
		rich += balance
		return true, nil
	}))
	if coins != balances || coins != rich || coins != x.state.Supply || addresses != x.state.Addresses {
		x.t.Errorf("the coins are %d, the balances %d, the rich list %d and the supply %d; %d addresses, counted %d",
			coins, balances, rich, x.state.Supply, addresses, x.state.Addresses)
	}
}

func requireSame(t *testing.T, got, want map[string][]byte) {
	t.Helper()
	differences := 0
	for k, value := range want {
		if other, ok := got[k]; !ok || !bytes.Equal(other, value) {
			t.Errorf("record %q %s is %x, want %x", k[:2], k, other, value)
			differences++
		}
		if differences > 5 {
			return
		}
	}
	for k, value := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("record %q %s is %x and should not be there", k[:2], k, value)
			differences++
		}
		if differences > 5 {
			return
		}
	}
}

// growRandomDAG adds blocks on random parents, which makes the chain change its mind now and then, with transactions
// that spend random coins, some of them twice.
func growRandomDAG(t *testing.T, tc testapi.TestConsensus, params *dagconfig.Params, random *rand.Rand, blocks int, onBlock func()) {
	recent := []*externalapi.DomainHash{params.GenesisHash}
	var coinbases []*externalapi.DomainTransaction
	scriptPublicKey, _ := testutils.OpTrueScript()
	for i := range blocks {
		parents := []*externalapi.DomainHash{}
		for range 1 + random.Intn(3) {
			parent := recent[max(0, len(recent)-1-random.Intn(6))]
			isNew := true
			for _, other := range parents {
				related, err := tc.DAGTopologyManager().IsAncestorOf(newStaging(), other, parent)
				if err != nil {
					t.Fatalf("IsAncestorOf: %+v", err)
				}
				relatedBack, err := tc.DAGTopologyManager().IsAncestorOf(newStaging(), parent, other)
				if err != nil {
					t.Fatalf("IsAncestorOf: %+v", err)
				}
				isNew = isNew && !related && !relatedBack
			}
			if isNew {
				parents = append(parents, parent)
			}
		}
		coinbase := &externalapi.DomainCoinbaseData{ScriptPublicKey: scriptPublicKey, ExtraData: []byte{byte(i), byte(i >> 8)}}
		var transactions []*externalapi.DomainTransaction
		if len(coinbases) > 10 && random.Intn(3) > 0 {
			spent := coinbases[random.Intn(len(coinbases))]
			transaction, err := testutils.CreateTransaction(spent, uint64(1000+random.Intn(3)))
			if err != nil {
				t.Fatalf("CreateTransaction: %+v", err)
			}
			transactions = append(transactions, transaction)
		}
		hash, _, err := tc.AddBlock(parents, coinbase, transactions)
		if err != nil {
			// The transaction does not fit this block's past
			hash, _, err = tc.AddBlock(parents, coinbase, nil)
		} else {
			coinbases = append(coinbases, transactions...)
		}
		if err != nil {
			// A block that spends a coin twice cannot be a selected parent
			continue
		}
		block, _, err := tc.GetBlock(hash)
		if err != nil {
			t.Fatalf("GetBlock: %+v", err)
		}
		if len(block.Transactions[0].Outputs) > 0 {
			coinbases = append(coinbases, block.Transactions[0])
		}
		recent = append(recent, hash)
		onBlock()
	}
}

func TestIndexFollowsReorgs(t *testing.T) {
	params := dagconfig.SimnetParams
	params.BlockCoinbaseMaturity = 0
	config := consensus.Config{Params: params}
	config.SkipProofOfWork = true

	reorgs, spends := 0, uint64(0)
	deadline := time.Now().Add(40 * time.Second)
	for seed := int64(1); seed <= 25 && time.Now().Before(deadline); seed++ {
		tc, teardown, err := consensus.NewFactory().NewTestConsensus(&config, "TestIndexFollowsReorgs")
		if err != nil {
			t.Fatalf("NewTestConsensus: %+v", err)
		}
		random := rand.New(rand.NewSource(seed))
		follower := newTestIndex(t, tc, &config.Params, 3)
		growRandomDAG(t, tc, &config.Params, random, 120, func() {
			if random.Intn(3) > 0 {
				follower.follow()
			}
		})
		follower.follow()
		follower.checkSums()

		fresh := newTestIndex(t, tc, &config.Params, 1000)
		fresh.follow()
		fresh.checkSums()
		requireSame(t, follower.dump(), fresh.dump())
		if follower.state.Cursor != fresh.state.Cursor || follower.state.Transactions != fresh.state.Transactions ||
			follower.state.Payments != fresh.state.Payments ||
			follower.state.Blocks != fresh.state.Blocks || follower.state.Fees != fresh.state.Fees {
			t.Errorf("seed %d: the states are %+v and %+v", seed, follower.state, fresh.state)
		}
		reorgs += follower.removed
		spends += follower.state.Payments
		teardown(false)
		if t.Failed() {
			t.Fatalf("seed %d", seed)
		}
	}
	if reorgs == 0 || spends == 0 {
		t.Fatalf("%d chain blocks were undone and %d payments accepted, so this tested nothing", reorgs, spends)
	}
	t.Logf("%d chain blocks undone, %d payments accepted", reorgs, spends)
}

// TestStartGap requires two gaps with no history between them to become one.
func TestStartGap(t *testing.T) {
	first := Gap{ToBlock: "a", ToTime: 10, ToDAAScore: 1}
	second := Gap{FromBlock: "b", FromTime: 20, FromDAAScore: 2, ToBlock: "c", ToTime: 30, ToDAAScore: 3}
	tests := []struct {
		name  string
		state State
		from  Gap
		kept  []Gap
	}{
		{"history since the last gap", State{Cursor: "d", CursorTime: 40, CursorDAAScore: 4, Gaps: []Gap{first, second}},
			Gap{FromBlock: "d", FromTime: 40, FromDAAScore: 4}, []Gap{first, second}},
		{"nothing applied since the last gap", State{Cursor: "c", CursorTime: 30, CursorDAAScore: 3, Gaps: []Gap{first, second}},
			Gap{FromBlock: "b", FromTime: 20, FromDAAScore: 2}, []Gap{first}},
		{"nothing applied since the index was made", State{Cursor: "a", CursorTime: 10, CursorDAAScore: 1, Gaps: []Gap{first}},
			Gap{}, []Gap{}},
		{"the last import did not finish", State{Cursor: "c", Importing: true, Gaps: []Gap{first, second}},
			Gap{FromBlock: "b", FromTime: 20, FromDAAScore: 2}, []Gap{first}},
	}
	for _, test := range tests {
		var gap Gap
		if kept := startGap(&test.state, &gap); !slices.Equal(kept, test.kept) || gap != test.from {
			t.Errorf("%s: the gap starts at %+v after %+v", test.name, gap, kept)
		}
	}
}
