package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
	"github.com/pkg/errors"
)

const testScriptHex = "20" + "0101010101010101010101010101010101010101010101010101010101010101" + "ac"

func testOutpoint(n int) externalapi.DomainOutpoint {
	id := externalapi.DomainTransactionID(*externalapi.NewDomainHashFromByteArray(&[32]byte{byte(n), byte(n >> 8), 1}))
	return externalapi.DomainOutpoint{TransactionID: id, Index: uint32(n)}
}

func testEntry(amount, blockDAAScore uint64, isCoinbase bool) externalapi.UTXOEntry {
	return utxo.NewUTXOEntry(amount, &externalapi.ScriptPublicKey{Script: []byte{0x51}}, isCoinbase, blockDAAScore)
}

func rpcEntry(n int, amount, blockDAAScore uint64) *appmessage.UTXOsByAddressesEntry {
	outpoint := testOutpoint(n)
	return &appmessage.UTXOsByAddressesEntry{
		Outpoint: &appmessage.RPCOutpoint{TransactionID: outpoint.TransactionID.String(), Index: outpoint.Index},
		UTXOEntry: &appmessage.RPCUTXOEntry{
			Amount:          amount,
			ScriptPublicKey: &appmessage.RPCScriptPublicKey{Script: testScriptHex},
			BlockDAAScore:   blockDAAScore,
		},
	}
}

// The node's mempool refuses an input while virtual < its DAA score + the minimum age (+ coinbase
// maturity). A coin is handed out one unit after that, never before.
func TestPoolHandsOutOnlyAgedCoins(t *testing.T) {
	now := time.Now()
	p := newCoinPool(1000, 100, 1, 0)
	p.setVirtualDAAScore(5000)
	p.add(testOutpoint(1), testEntry(10_000, 5000, false), now)
	p.add(testOutpoint(2), testEntry(10_000, 5000, true), now)

	p.setVirtualDAAScore(6000)
	if coins := p.take(10, now); len(coins) != 0 {
		t.Fatalf("at the mempool's boundary a coin is not handed out yet, got %d", len(coins))
	}
	p.setVirtualDAAScore(6001)
	coins := p.take(10, now)
	if len(coins) != 1 || coins[0].outpoint != testOutpoint(1) {
		t.Fatalf("want the non-coinbase coin at 6001, got %v", coins)
	}
	p.setVirtualDAAScore(6100)
	if coins := p.take(10, now); len(coins) != 0 {
		t.Fatal("a coinbase coin also waits for coinbase maturity")
	}
	p.setVirtualDAAScore(6101)
	if coins := p.take(10, now); len(coins) != 1 {
		t.Fatal("want the coinbase coin once mature and aged")
	}

	p.add(testOutpoint(3), testEntry(10_000, constants.UnacceptedDAAScore, false), now)
	if p.size() != 2 {
		t.Fatal("a coin no block has accepted has no age and must not be pooled")
	}
}

// Rothschild put a coin back after submitting the transaction that spent it, then spent it again.
func TestPoolNeverHandsOutASpentCoin(t *testing.T) {
	now := time.Now()
	p := newCoinPool(0, 0, 1, 0)
	p.setVirtualDAAScore(10)
	p.add(testOutpoint(1), testEntry(10_000, 1, false), now)

	coins := p.take(1, now)
	if len(coins) != 1 {
		t.Fatal("want the coin")
	}
	p.submitted(coins, now)
	p.setVirtualDAAScore(1_000_000)
	if again := p.take(1, now); len(again) != 0 {
		t.Fatal("a submitted coin was handed out again")
	}

	p.remove(testOutpoint(1), now.Add(3*time.Second))
	counts := p.counts()
	if counts.total != 0 || counts.accepted != 1 || counts.acceptLatencySum != 3*time.Second {
		t.Fatalf("the node removing a pending coin accepts its transaction, got %+v", counts)
	}
	p.add(testOutpoint(1), testEntry(10_000, 1, false), now)
	if p.size() != 0 {
		t.Fatal("a coin the node reported spent came back")
	}
}

func TestPoolReleaseAndExpiry(t *testing.T) {
	now := time.Now()
	p := newCoinPool(0, 0, 1, 0)
	p.setVirtualDAAScore(100)
	p.add(testOutpoint(1), testEntry(10_000, 1, false), now)
	p.add(testOutpoint(2), testEntry(10_000, 1, false), now)

	coins := p.take(2, now)
	p.release(coins[:1], 50)
	if len(p.take(1, now)) != 0 {
		t.Fatal("a released coin waits out its delay")
	}
	p.setVirtualDAAScore(150)
	if len(p.take(1, now)) != 1 {
		t.Fatal("a released coin comes back after its delay")
	}

	p.submitted(coins[1:], now)
	if expired := p.expirePending(now.Add(time.Minute), 2*time.Minute); expired != 0 {
		t.Fatal("expired too early")
	}
	if expired := p.expirePending(now.Add(3*time.Minute), 2*time.Minute); expired != 2 {
		// Both coins: the one taken again above is pending too.
		t.Fatalf("want both pending coins expired, got %d", expired)
	}
	if len(p.take(5, now)) != 2 {
		t.Fatal("expired coins are spendable again")
	}
}

func TestPoolDropsDust(t *testing.T) {
	now := time.Now()
	p := newCoinPool(0, 0, 5_000, 0)
	p.setVirtualDAAScore(10)
	p.add(testOutpoint(1), testEntry(4_999, 1, false), now)
	p.add(testOutpoint(2), testEntry(5_000, 1, false), now)
	coins := p.take(5, now)
	if len(coins) != 1 || coins[0].entry.Amount() != 5_000 {
		t.Fatalf("want only the usable coin, got %d coins", len(coins))
	}
	if counts := p.counts(); counts.dustDropped != 1 || counts.total != 1 {
		t.Fatalf("want the dust dropped, got %+v", counts)
	}
}

func TestPoolSnapshot(t *testing.T) {
	start := time.Now()
	p := newCoinPool(0, 0, 1, 0)
	p.setVirtualDAAScore(100)
	err := p.applySnapshot([]*appmessage.UTXOsByAddressesEntry{
		rpcEntry(1, 10_000, 1), rpcEntry(2, 10_000, 1), rpcEntry(3, 10_000, 1),
	}, true, start, start)
	if err != nil {
		t.Fatal(err)
	}
	pending := p.take(1, start) // coin 1
	p.submitted(pending, start)

	// The node spent coin 1 (our transaction) and coin 2 vanished; coin 3 stays, coin 4 is new.
	// Coin 5 was reported spent after the snapshot began, so the snapshot's copy is stale.
	later := start.Add(time.Minute)
	p.add(testOutpoint(6), testEntry(10_000, 50, false), later.Add(time.Second))
	p.remove(testOutpoint(5), later.Add(time.Second))
	err = p.applySnapshot([]*appmessage.UTXOsByAddressesEntry{
		rpcEntry(3, 10_000, 1), rpcEntry(4, 10_000, 1), rpcEntry(5, 10_000, 1),
	}, true, later, later.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	counts := p.counts()
	if counts.accepted != 1 || counts.vanished != 1 {
		t.Fatalf("want coin 1 accepted and coin 2 vanished, got %+v", counts)
	}
	if counts.total != 3 {
		t.Fatalf("want coins 3, 4 and 6 (learned after the fetch began), got %d", counts.total)
	}
	for _, c := range p.take(10, later) {
		if c.outpoint == testOutpoint(5) {
			t.Fatal("a stale snapshot brought back a coin the node had reported spent")
		}
	}
}

func TestPoolNotification(t *testing.T) {
	now := time.Now()
	p := newCoinPool(10, 0, 1, 0)
	p.setVirtualDAAScore(100)
	err := p.applyNotification(&appmessage.UTXOsChangedNotificationMessage{
		Added: []*appmessage.UTXOsByAddressesEntry{rpcEntry(1, 10_000, 95), rpcEntry(2, 10_000, 80)},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	coins := p.take(10, now)
	if len(coins) != 1 || coins[0].outpoint != testOutpoint(2) {
		t.Fatalf("want only the coin old enough, got %d", len(coins))
	}
	err = p.applyNotification(&appmessage.UTXOsChangedNotificationMessage{
		Removed: []*appmessage.UTXOsByAddressesEntry{{Outpoint: rpcEntry(1, 0, 0).Outpoint}},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	p.setVirtualDAAScore(1000)
	if len(p.take(10, now)) != 0 {
		t.Fatal("a maturing coin the node removed must not be handed out")
	}
}

func TestClassifySubmitError(t *testing.T) {
	rejected := func(message string) error {
		return errors.Wrap(rpcclient.ErrRPC, fmt.Sprintf("Rejected transaction abc: %s", message))
	}
	tests := []struct {
		err  error
		want submitOutcome
	}{
		{nil, outcomeAccepted},
		{errors.New("timeout expired"), outcomeTransport},
		{rejected("transaction abc is already in the mempool"), outcomeDuplicate},
		{rejected("output abc:0 already spent by transaction def in the memory pool"), outcomeSpent},
		{rejected("transaction abc input #0 spends def:0 from DAA score 5, which this node accepts and relays only " +
			"from virtual DAA score 1005 (minimum input age 1000); virtual DAA score is 900"), outcomeImmature},
		{rejected("transaction abc spends 1 output(s) not in the virtual UTXO set (def:0): outputs of " +
			"unconfirmed or unknown transactions"), outcomeMissing},
		{rejected("Compound transaction rate limit exceeded for addresses: [x]"), outcomeRateLimited},
		{rejected("transaction abc has 10 fees which is under the required amount of 2000"), outcomeFee},
		{rejected("Rejected spam tx abc from mempool"), outcomeFee},
		{rejected("something new"), outcomeOtherRejection},
	}
	for _, test := range tests {
		if got := classifySubmitError(test.err); got != test.want {
			t.Errorf("%v: got %s, want %s", test.err, outcomeNames[got], outcomeNames[test.want])
		}
	}
}
