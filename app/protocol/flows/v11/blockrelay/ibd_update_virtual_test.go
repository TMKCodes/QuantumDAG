package blockrelay

import (
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/protocol/flowcontext"
	"github.com/QuantumDAG/QDAG/v2/domain"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/mempool"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/config"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database/ldb"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
)

// nearlySyncedConsensus is a nearly synced node's consensus, counting the bodies inserted with and without updating
// virtual, and the times virtual is resolved.
type nearlySyncedConsensus struct {
	externalapi.Consensus
	updating, deferring, resolving int
}

func (c *nearlySyncedConsensus) ResolveVirtual(progressReportCallback func(uint64, uint64)) error {
	c.resolving++
	return c.Consensus.ResolveVirtual(progressReportCallback)
}

func (c *nearlySyncedConsensus) IsNearlySynced() (bool, error) { return true, nil }

func (c *nearlySyncedConsensus) ValidateAndInsertBlock(block *externalapi.DomainBlock, updateVirtual bool, powSkip bool) error {
	if updateVirtual {
		c.updating++
	} else {
		c.deferring++
	}
	return c.Consensus.ValidateAndInsertBlock(block, updateVirtual, powSkip)
}

type nearlySyncedContext struct {
	*flowcontext.FlowContext
	domain domain.Domain
}

func (c *nearlySyncedContext) Domain() domain.Domain { return c.domain }

func ibdTestConfig() *consensus.Config {
	config := &consensus.Config{Params: dagconfig.TestnetParams}
	config.SkipProofOfWork = true
	return config
}

// mineChain mines count blocks, one on top of the other, on a consensus that holds only the blocks of on. extraData
// keeps chains mined from the same block apart.
func mineChain(t *testing.T, on []*externalapi.DomainBlock, count int, extraData string) []*externalapi.DomainBlock {
	t.Helper()
	miner, teardown, err := consensus.NewFactory().NewTestConsensus(ibdTestConfig(), t.Name()+extraData)
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardown(false)
	insertBlocks(t, miner, on)
	scriptPublicKey, _ := testutils.OpTrueScript()
	chain := make([]*externalapi.DomainBlock, 0, count)
	for range count {
		tips, err := miner.Tips()
		if err != nil {
			t.Fatalf("Tips: %+v", err)
		}
		hash, _, err := miner.AddBlock(tips,
			&externalapi.DomainCoinbaseData{ScriptPublicKey: scriptPublicKey, ExtraData: []byte(extraData)}, nil)
		if err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}
		block, found, err := miner.GetBlock(hash)
		if err != nil || !found {
			t.Fatalf("GetBlock %s: found=%t err=%+v", hash, found, err)
		}
		chain = append(chain, block)
	}
	return chain
}

func insertBlocks(t *testing.T, node externalapi.Consensus, blocks []*externalapi.DomainBlock) {
	t.Helper()
	for i, block := range blocks {
		if err := node.ValidateAndInsertBlock(block.Clone(), true, true); err != nil {
			t.Fatalf("block %d: %+v", i, err)
		}
	}
}

// TestIBDResolvesVirtualOncePerBatch runs the body sync of a nearly synced node over a chain that extends its own, and
// over one mined apart from it. Neither may update virtual for a body: with a branch of its own to merge, the node
// decided the same conflict and merged the same branch again for each. Virtual is resolved once per batch, and the node
// must end on the virtual of a node that updated virtual for every block.
func TestIBDResolvesVirtualOncePerBatch(t *testing.T) {
	common := mineChain(t, nil, 5, "common")
	own := mineChain(t, common, 10, "own")
	synced := mineChain(t, common, getIBDBatchSize()+25, "synced")
	const wantResolves = 2 // one full batch and one of 25

	for _, test := range []struct {
		name string
		own  []*externalapi.DomainBlock
	}{
		{name: "extending", own: nil},
		{name: "beside", own: own},
	} {
		t.Run(test.name, func(t *testing.T) {
			consensusConfig := ibdTestConfig()
			db, err := ldb.NewLevelDB(t.TempDir(), 8)
			if err != nil {
				t.Fatalf("NewLevelDB: %+v", err)
			}
			defer db.Close()
			node, err := domain.New(consensusConfig, mempool.DefaultConfig(&consensusConfig.Params), db)
			if err != nil {
				t.Fatalf("domain.New: %+v", err)
			}
			defer node.Consensus().Close()
			insertBlocks(t, node.Consensus(), common)
			insertBlocks(t, node.Consensus(), test.own)
			for i, block := range synced {
				header := &externalapi.DomainBlock{Header: block.Header}
				if err := node.Consensus().ValidateAndInsertBlock(header, false, true); err != nil {
					t.Fatalf("header %d: %+v", i, err)
				}
			}

			cfg := config.DefaultConfig()
			cfg.ActiveNetParams = &consensusConfig.Params
			recording := &nearlySyncedConsensus{Consensus: node.Consensus()}
			flow := &handleIBDFlow{
				IBDContext: &nearlySyncedContext{
					FlowContext: flowcontext.New(cfg, node, nil, &netadapter.NetAdapter{}, nil),
					domain:      &relayOrderDomain{Domain: node, consensus: recording},
				},
				incomingRoute:     router.NewRoute("incoming"),
				outgoingRoute:     router.NewRoute("outgoing"),
				lastRateCheckTime: time.Now(),
			}
			for _, block := range synced {
				enqueueIBDBlock(t, flow.incomingRoute, block)
			}
			if err := flow.syncMissingBlockBodies(consensushashing.BlockHash(synced[len(synced)-1])); err != nil {
				t.Fatalf("syncMissingBlockBodies: %+v", err)
			}
			if recording.updating != 0 || recording.deferring != len(synced) || recording.resolving != wantResolves {
				t.Errorf("inserted %d bodies updating virtual and %d without, and resolved virtual %d times, "+
					"want 0, %d and %d", recording.updating, recording.deferring, recording.resolving, len(synced),
					wantResolves)
			}

			reference, teardown, err := consensus.NewFactory().NewTestConsensus(ibdTestConfig(), "reference"+test.name)
			if err != nil {
				t.Fatalf("NewTestConsensus: %+v", err)
			}
			defer teardown(false)
			insertBlocks(t, reference, common)
			insertBlocks(t, reference, test.own)
			insertBlocks(t, reference, synced)
			assertSameVirtual(t, node.Consensus(), reference)
		})
	}
}

func assertSameVirtual(t *testing.T, node, reference externalapi.Consensus) {
	t.Helper()
	got, err := node.GetVirtualState()
	if err != nil {
		t.Fatalf("GetVirtualState: %+v", err)
	}
	want, err := reference.GetVirtualState()
	if err != nil {
		t.Fatalf("GetVirtualState: %+v", err)
	}
	gotSelectedParent, err := node.GetVirtualSelectedParent()
	if err != nil {
		t.Fatalf("GetVirtualSelectedParent: %+v", err)
	}
	wantSelectedParent, err := reference.GetVirtualSelectedParent()
	if err != nil {
		t.Fatalf("GetVirtualSelectedParent: %+v", err)
	}
	if !gotSelectedParent.Equal(wantSelectedParent) || got.BlueScore != want.BlueScore || got.DAAScore != want.DAAScore ||
		len(got.ParentHashes) != len(want.ParentHashes) {
		t.Fatalf("virtual has selected parent %s, %d parents, blue score %d and DAA score %d; want %s, %d, %d and %d",
			gotSelectedParent, len(got.ParentHashes), got.BlueScore, got.DAAScore,
			wantSelectedParent, len(want.ParentHashes), want.BlueScore, want.DAAScore)
	}
	gotUTXOs, err := node.GetVirtualUTXOs(got.ParentHashes, nil, 1000)
	if err != nil {
		t.Fatalf("GetVirtualUTXOs: %+v", err)
	}
	wantUTXOs, err := reference.GetVirtualUTXOs(want.ParentHashes, nil, 1000)
	if err != nil {
		t.Fatalf("GetVirtualUTXOs: %+v", err)
	}
	if len(gotUTXOs) != len(wantUTXOs) {
		t.Fatalf("virtual's UTXO set has %d coins, want %d", len(gotUTXOs), len(wantUTXOs))
	}
	for i := range gotUTXOs {
		if !gotUTXOs[i].Outpoint.Equal(wantUTXOs[i].Outpoint) || !gotUTXOs[i].UTXOEntry.Equal(wantUTXOs[i].UTXOEntry) {
			t.Fatalf("coin %d of virtual's UTXO set is %s, want %s", i, gotUTXOs[i].Outpoint, wantUTXOs[i].Outpoint)
		}
	}
}
