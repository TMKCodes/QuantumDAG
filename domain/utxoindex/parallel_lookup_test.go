package utxoindex

import (
	"sync"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database/binaryserialization"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database"
)

// TestLargeCommitAccountsLikeTheStoredSet pins the per-address count, the supply and the stored coins after a
// commit large enough to look its keys up in parallel, with every kind of write in it: coins spent that are stored,
// a coin spent that is not, coins created that are new, and a coin created that is already stored.
func TestLargeCommitAccountsLikeTheStoredSet(t *testing.T) {
	index, load := newLoadedPebbleIndex(t, 10_000)
	store := index.store
	countOf := func() uint64 {
		t.Helper()
		countBytes, err := store.database.Get(store.utxoCountKeyForScriptPublicKey(load.script))
		if err != nil {
			t.Fatalf("count: %s", err)
		}
		count, err := binaryserialization.DeserializeUint64(countBytes)
		if err != nil {
			t.Fatalf("count: %s", err)
		}
		return count
	}
	if count := countOf(); count != 10_000 {
		t.Fatalf("the preloaded index counts %d coins, want 10,000", count)
	}
	supplyBefore, err := store.getCirculatingSompiSupply()
	if err != nil {
		t.Fatalf("supply: %s", err)
	}

	spent := load.live[:300]
	alreadyStored := load.live[300]
	neverStored := load.newOutpoint()
	created := make([]externalapi.DomainOutpoint, 400)
	for i := range created {
		created[i] = load.newOutpoint()
	}
	wantSupply := supplyBefore
	for _, outpoint := range spent {
		if err := store.remove(load.script, &outpoint, load.entry(outpoint)); err != nil {
			t.Fatalf("remove: %s", err)
		}
		wantSupply -= load.entry(outpoint).Amount()
	}
	if err := store.remove(load.script, &neverStored, load.entry(neverStored)); err != nil {
		t.Fatalf("remove: %s", err)
	}
	for _, outpoint := range created {
		if err := store.add(load.script, &outpoint, load.entry(outpoint)); err != nil {
			t.Fatalf("add: %s", err)
		}
		wantSupply += load.entry(outpoint).Amount()
	}
	if err := store.add(load.script, &alreadyStored, load.entry(alreadyStored)); err != nil {
		t.Fatalf("add: %s", err)
	}
	if err := store.commit(); err != nil {
		t.Fatalf("commit: %s", err)
	}

	if count, want := countOf(), uint64(10_000-300+400); count != want {
		t.Fatalf("after the commit the index counts %d coins, want %d", count, want)
	}
	if supply, err := store.getCirculatingSompiSupply(); err != nil || supply != wantSupply {
		t.Fatalf("after the commit the supply is %d (%v), want %d", supply, err, wantSupply)
	}
	bucket := store.bucketForScriptPublicKey(load.script)
	stored := func(outpoint externalapi.DomainOutpoint) bool {
		key, err := store.convertOutpointToKey(bucket, &outpoint)
		if err != nil {
			t.Fatalf("key: %s", err)
		}
		has, err := store.database.Has(key)
		if err != nil {
			t.Fatalf("Has: %s", err)
		}
		return has
	}
	for _, outpoint := range spent {
		if stored(outpoint) {
			t.Fatalf("a spent coin is still stored")
		}
	}
	for _, outpoint := range append(created, alreadyStored) {
		if !stored(outpoint) {
			t.Fatalf("a created coin is not stored")
		}
	}
	if stored(neverStored) {
		t.Fatalf("a coin spent but never stored is stored")
	}
}

// overlapDetectingAccessor answers Get with not found, and reports whether two Gets ever ran at once: each waits
// briefly for another to arrive.
type overlapDetectingAccessor struct {
	database.DataAccessor
	mu       sync.Mutex
	inFlight int
	overlap  bool
}

func (a *overlapDetectingAccessor) Get(*database.Key) ([]byte, error) {
	a.mu.Lock()
	a.inFlight++
	if a.inFlight > 1 {
		a.overlap = true
	}
	a.mu.Unlock()
	deadline := time.Now().Add(20 * time.Millisecond)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		overlapped := a.overlap
		a.mu.Unlock()
		if overlapped {
			break
		}
		time.Sleep(time.Millisecond)
	}
	a.mu.Lock()
	a.inFlight--
	a.mu.Unlock()
	return nil, database.ErrNotFound
}

// TestStoredAmountsAreLookedUpInParallel pins that a commit's lookups run side by side. They were most of the index's
// update time, one after the other, and the index could not follow a 10 BPS chain carrying 2,500 tx/s.
func TestStoredAmountsAreLookedUpInParallel(t *testing.T) {
	load := &loadShapedChangeSets{script: testScript()}
	bucket := utxoIndexBucket.Bucket([]byte("script"))
	writes := make([]stagedWrite, 4*parallelLookupMinimum)
	for i := range writes {
		outpoint := load.newOutpoint()
		key, err := (&utxoIndexStore{}).convertOutpointToKey(bucket, &outpoint)
		if err != nil {
			t.Fatalf("key: %s", err)
		}
		writes[i] = stagedWrite{key: key}
	}
	accessor := &overlapDetectingAccessor{}
	stored, err := storedUTXOAmounts(accessor, writes)
	if err != nil {
		t.Fatalf("storedUTXOAmounts: %s", err)
	}
	if len(stored) != len(writes) {
		t.Fatalf("got %d results for %d writes", len(stored), len(writes))
	}
	if !accessor.overlap {
		t.Fatalf("no two of %d lookups ran at once", len(writes))
	}
}
