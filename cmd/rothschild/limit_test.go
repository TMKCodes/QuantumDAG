package main

import (
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
)

// fakeUTXOSource serves entries in order, like the node's index. nodeLimit, when set, caps every page
// as the node's --utxo-default-max-limit does.
type fakeUTXOSource struct {
	entries   []*appmessage.UTXOsByAddressesEntry
	nodeLimit int
	requests  int
}

func (s *fakeUTXOSource) GetPaginatedUTXOsByAddresses(_ []string, offset, limit uint32) (
	*appmessage.GetPaginatedUTXOsByAddressesResponseMessage, error,
) {
	s.requests++
	page := s.entries[min(int(offset), len(s.entries)):]
	if limit > 0 {
		page = page[:min(int(limit), len(page))]
	}
	if s.nodeLimit > 0 {
		page = page[:min(s.nodeLimit, len(page))]
	}
	return appmessage.NewGetPaginatedUTXOsByAddressesResponseMessage(page), nil
}

func rpcEntries(from, to int, amount uint64) []*appmessage.UTXOsByAddressesEntry {
	var entries []*appmessage.UTXOsByAddressesEntry
	for n := from; n < to; n++ {
		entries = append(entries, rpcEntry(n, amount, 1))
	}
	return entries
}

func refresh(t *testing.T, source utxoSource, p *coinPool, limit uint32) {
	t.Helper()
	err := refreshPool(source, p, "address", limit)
	if err != nil {
		t.Fatal(err)
	}
}

func TestPoolHoldsAtMostItsLimit(t *testing.T) {
	now := time.Now()
	p := newCoinPool(0, 0, 1, 10)
	p.setVirtualDAAScore(100)
	source := &fakeUTXOSource{entries: rpcEntries(0, 50, 10_000)}
	refresh(t, source, p, 10)
	if p.size() != 10 {
		t.Fatalf("want 10 coins, got %d", p.size())
	}

	source.requests = 0
	refresh(t, source, p, 10)
	if source.requests != 0 {
		t.Fatal("a full pool needs no coins from the node")
	}

	// A payment to ourselves removes one coin and adds two; only one fits.
	spent := p.take(1, now)[0]
	err := p.applyNotification(&appmessage.UTXOsChangedNotificationMessage{
		Removed: []*appmessage.UTXOsByAddressesEntry{{Outpoint: &appmessage.RPCOutpoint{
			TransactionID: spent.outpoint.TransactionID.String(), Index: spent.outpoint.Index}}},
		Added: rpcEntries(100, 102, 10_000),
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if counts := p.counts(); counts.total != 10 || counts.accepted != 1 {
		t.Fatalf("want 10 coins and 1 accepted, got %+v", counts)
	}
}

// Coins left out of a page are not gone: dropping them would lose track of coins in flight, and the
// next refresh would hand them out a second time.
func TestPartialRefreshKeepsUnlistedCoins(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	for name, source := range map[string]*fakeUTXOSource{
		"limit":      {entries: rpcEntries(0, 200, 10_000)},
		"node limit": {entries: rpcEntries(0, 200, 10_000), nodeLimit: 3},
	} {
		p := newCoinPool(0, 0, 1, 10)
		p.setVirtualDAAScore(100)
		p.add(testOutpoint(199), testEntry(10_000, 1, false), past)
		p.submitted(p.take(1, past), past)

		refresh(t, source, p, 10)
		counts := p.counts()
		if counts.total != 10 || counts.pending != 1 || counts.accepted != 0 || counts.vanished != 0 {
			t.Errorf("%s: want the pending coin kept and the pool filled, got %+v", name, counts)
		}
	}
}

func TestCompleteRefreshRemovesMissingCoins(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	for _, held := range []int{0, 5} {
		p := newCoinPool(0, 0, 1, 10)
		p.setVirtualDAAScore(100)
		p.add(testOutpoint(99), testEntry(10_000, 1, false), past)
		refresh(t, &fakeUTXOSource{entries: rpcEntries(0, held, 10_000)}, p, 10)
		if counts := p.counts(); counts.total != held || counts.vanished != 1 {
			t.Errorf("want %d coins and 1 vanished, got %+v", held, counts)
		}
	}
}

// Dust is never spent, so over a long run it collects at the front of the node's listing.
func TestRefreshPagesPastDust(t *testing.T) {
	p := newCoinPool(0, 0, 5_000, 10)
	p.setVirtualDAAScore(100)
	source := &fakeUTXOSource{entries: append(rpcEntries(0, 25, 4_999), rpcEntries(25, 60, 10_000)...)}
	refresh(t, source, p, 10)
	if counts := p.counts(); counts.total != 10 || counts.value != 100_000 {
		t.Fatalf("want 10 usable coins from behind the dust, got %+v", counts)
	}
}

func TestResolveUTXOLimit(t *testing.T) {
	limit := func(n uint32) *uint32 { return &n }
	tests := []struct {
		name      string
		pool      uint64
		limit     *uint32
		wantPool  uint64
		wantLimit uint32
		wantErr   bool
	}{
		{"default pool", 0, nil, 1000, minDefaultUTXOLimit, false},
		{"large pool", 80_000, nil, 80_000, 160_000, false},
		{"pool over the node's limit", maxUTXOLimit + 1, nil, 0, 0, true},
		{"no limit", 5000, limit(0), 5000, 0, false},
		{"limit lowers the default pool", 0, limit(500), 500, 500, false},
		{"limit below a requested pool", 5000, limit(500), 0, 0, true},
		{"limit over the node's", 0, limit(maxUTXOLimit + 1), 0, 0, true},
	}
	for _, test := range tests {
		// targetTPS 0 makes the default pool 1000 coins on any network.
		cfg := &configFlags{UTXOPool: test.pool, UTXOLimit: test.limit, Inputs: 1}
		err := cfg.resolveUTXOPoolAndLimit()
		if (err != nil) != test.wantErr {
			t.Errorf("%s: unexpected error %v", test.name, err)
			continue
		}
		if err == nil && (cfg.UTXOPool != test.wantPool || cfg.utxoLimit != test.wantLimit) {
			t.Errorf("%s: got pool %d, limit %d", test.name, cfg.UTXOPool, cfg.utxoLimit)
		}
	}
}
