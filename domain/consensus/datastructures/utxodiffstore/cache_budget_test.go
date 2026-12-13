package utxodiffstore

import (
	"encoding/binary"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
)

// loadSizedUTXODiff builds a diff the size a block's diff reaches at about 2,500 tx/s: 500 created
// and 250 spent entries with P2PK-sized scripts. seed keeps the outpoints of different diffs apart.
func loadSizedUTXODiff(t *testing.T, seed uint32) externalapi.UTXODiff {
	t.Helper()
	collection := func(base uint32, n int) externalapi.UTXOCollection {
		entries := make(map[externalapi.DomainOutpoint]externalapi.UTXOEntry, n)
		for i := range n {
			var id [externalapi.DomainHashSize]byte
			binary.LittleEndian.PutUint32(id[:], base+uint32(i))
			binary.LittleEndian.PutUint32(id[4:], seed)
			script := make([]byte, 34)
			script[0] = 0x20
			outpoint := externalapi.DomainOutpoint{TransactionID: *externalapi.NewDomainTransactionIDFromByteArray(&id)}
			entries[outpoint] = utxo.NewUTXOEntry(uint64(1000+i), &externalapi.ScriptPublicKey{Script: script}, false, uint64(i))
		}
		return utxo.NewUTXOCollection(entries)
	}
	diff, err := utxo.NewUTXODiffFromCollections(collection(0, 500), collection(1_000_000, 250))
	if err != nil {
		t.Fatalf("NewUTXODiffFromCollections: %v", err)
	}
	return diff
}

// TestUTXODiffStoreCacheStaysWithinByteBudget pins that the diff cache is bounded by the estimated
// decoded size of its diffs and not only by their count, and that diffs it evicted still read back
// whole from the database. Bounded by count alone, the node's 250,000-diff cache held 3.2 GB of
// load-sized diffs after catching up, enough to keep the garbage collector running continuously.
func TestUTXODiffStoreCacheStaysWithinByteBudget(t *testing.T) {
	dbManager, prefixBucket, teardown := testutils.NewTestDB(t)
	defer teardown()

	const budget = 1 << 20
	store := New(prefixBucket, 1000, budget, false).(*utxoDiffStore)

	const diffs = 20
	stored := make([]externalapi.UTXODiff, diffs)
	for i := range diffs {
		stored[i] = loadSizedUTXODiff(t, uint32(i))
		stagingArea := model.NewStagingArea()
		store.Stage(stagingArea, testutils.Hash(byte(i)), stored[i], nil)
		testutils.Commit(t, dbManager, stagingArea)
	}
	weight := utxoDiffCacheWeight(stored[0])
	if weight < 180_000 {
		t.Fatalf("a 750-entry diff weighs %d bytes, below the 182 KB it decodes to", weight)
	}
	if got, max := store.utxoDiffCache.Len(), budget/weight; got > max {
		t.Fatalf("after committing %d diffs the cache holds %d, want at most %d within its %d-byte budget",
			diffs, got, max, budget)
	}
	if store.utxoDiffCache.Weight() > budget {
		t.Fatalf("the cache weighs %d bytes, over its %d-byte budget", store.utxoDiffCache.Weight(), budget)
	}

	for i := range diffs {
		got, err := store.UTXODiff(dbManager, model.NewStagingArea(), testutils.Hash(byte(i)))
		if err != nil {
			t.Fatalf("UTXODiff(%d): %v", i, err)
		}
		if !got.Equal(stored[i]) {
			t.Fatalf("diff %d read back different from what was stored", i)
		}
		if store.utxoDiffCache.Weight() > budget {
			t.Fatalf("reading diff %d left the cache at %d bytes, over its budget", i, store.utxoDiffCache.Weight())
		}
	}
}
