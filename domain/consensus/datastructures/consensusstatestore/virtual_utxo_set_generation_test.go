package consensusstatestore

import (
	"math/rand"
	"sync"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// hookedDB runs afterGet once, after a read got its answer and before the store sees it.
type hookedDB struct {
	model.DBReader
	afterGet func()
}

func (db *hookedDB) Get(key model.DBKey) ([]byte, error) {
	value, err := db.DBReader.Get(key)
	if hook := db.afterGet; hook != nil {
		db.afterGet = nil
		hook()
	}
	return value, err
}

// TestLookupAtGenerationDoesNotCacheAnswersFromBeforeACommit has a commit land between a lock-free lookup's
// database read and its cache fill, once for a coin the commit spends and once for one it creates. The old
// answer must not reach the caches, and the generation must tell the reader to discard it.
func TestLookupAtGenerationDoesNotCacheAnswersFromBeforeACommit(t *testing.T) {
	dbManager, prefixBucket, teardown := testutils.NewTestDB(t)
	defer teardown()
	store := New(prefixBucket, 100, false).(*consensusStateStore)
	random := rand.New(rand.NewSource(3))
	outpoint, entry := randomOutpoint(random), testutils.UTXOEntry(1, 1)
	coin := map[externalapi.DomainOutpoint]externalapi.UTXOEntry{*outpoint: entry}

	for _, test := range []struct {
		name          string
		before, after map[externalapi.DomainOutpoint]externalapi.UTXOEntry
	}{
		{"created meanwhile", nil, coin},
		{"spent meanwhile", coin, nil},
	} {
		// Drop what earlier commits cached, so that the lookup reads the database.
		store.virtualUTXOSetCache.Clear()
		store.absentVirtualUTXOCache.Clear()

		generation := store.VirtualUTXOSetGeneration()
		db := &hookedDB{DBReader: dbManager, afterGet: func() {
			stageAndCommitUTXOs(t, dbManager, store, test.after, test.before)
			// As if the commit's own cache entries were evicted: only the stale answer could be there now.
			store.virtualUTXOSetCache.Clear()
			store.absentVirtualUTXOCache.Clear()
		}}
		_, found, err := store.LookupUTXOByOutpointAtGeneration(db, outpoint, generation)
		if err != nil {
			t.Fatalf("%s: LookupUTXOByOutpointAtGeneration: %v", test.name, err)
		}
		if found != (test.before != nil) {
			t.Fatalf("%s: the read did not run before the commit", test.name)
		}
		if store.VirtualUTXOSetGeneration() == generation {
			t.Fatalf("%s: the generation did not move with the commit", test.name)
		}
		_, found, err = store.LookupUTXOByOutpoint(dbManager, model.NewStagingArea(), outpoint)
		if err != nil {
			t.Fatalf("%s: LookupUTXOByOutpoint: %v", test.name, err)
		}
		if found != (test.after != nil) {
			t.Fatalf("%s: found=%t after the commit, from an answer cached from before it", test.name, found)
		}
	}
}

// TestLookupAtGenerationFillsTheCaches pins that a lock-free lookup keeps its answers for block validation.
func TestLookupAtGenerationFillsTheCaches(t *testing.T) {
	dbManager, prefixBucket, teardown := testutils.NewTestDB(t)
	defer teardown()
	store := New(prefixBucket, 100, false).(*consensusStateStore)
	random := rand.New(rand.NewSource(4))
	held, absent := randomOutpoint(random), randomOutpoint(random)
	stageAndCommitUTXOs(t, dbManager, store,
		map[externalapi.DomainOutpoint]externalapi.UTXOEntry{*held: testutils.UTXOEntry(1, 1)}, nil)
	store.virtualUTXOSetCache.Clear()

	for _, outpoint := range []*externalapi.DomainOutpoint{held, absent} {
		if _, _, err := store.LookupUTXOByOutpointAtGeneration(
			dbManager, outpoint, store.VirtualUTXOSetGeneration()); err != nil {
			t.Fatalf("LookupUTXOByOutpointAtGeneration: %v", err)
		}
		db := &readCountingDB{DBReader: dbManager}
		_, found, err := store.LookupUTXOByOutpoint(db, model.NewStagingArea(), outpoint)
		if err != nil {
			t.Fatalf("LookupUTXOByOutpoint: %v", err)
		}
		if found != (outpoint == held) || db.reads != 0 {
			t.Fatalf("found=%t after %d database reads, want %t after none", found, db.reads, outpoint == held)
		}
	}
}

// TestLookupAtGenerationDuringCommits runs lock-free lookups against a stream of commits, with a coin cache
// too small to hold the coins. Every answer whose generation held must match the set committed at that
// generation, and after each commit the lookups of the committing side must match the committed set.
func TestLookupAtGenerationDuringCommits(t *testing.T) {
	dbManager, prefixBucket, teardown := testutils.NewTestDB(t)
	defer teardown()
	store := New(prefixBucket, 4, false).(*consensusStateStore)
	random := rand.New(rand.NewSource(5))
	pool := make([]*externalapi.DomainOutpoint, 30)
	for i := range pool {
		pool[i] = randomOutpoint(random)
	}

	// published is the committed set and its generation, as consensus publishes its virtual snapshot.
	type publishedSet struct {
		generation uint64
		utxos      map[externalapi.DomainOutpoint]externalapi.UTXOEntry
	}
	var publishedLock sync.Mutex
	published := publishedSet{generation: store.VirtualUTXOSetGeneration()}

	stop := make(chan struct{})
	var readers sync.WaitGroup
	for reader := range 4 {
		random := rand.New(rand.NewSource(int64(reader)))
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				publishedLock.Lock()
				set := published
				publishedLock.Unlock()
				outpoint := pool[random.Intn(len(pool))]
				entry, found, err := store.LookupUTXOByOutpointAtGeneration(dbManager, outpoint, set.generation)
				if store.VirtualUTXOSetGeneration() != set.generation {
					continue
				}
				if err != nil {
					t.Errorf("LookupUTXOByOutpointAtGeneration: %v", err)
					return
				}
				want, held := set.utxos[*outpoint]
				if found != held || found && !entry.Equal(want) {
					t.Errorf("generation %d: found=%t, the committed set holds it: %t", set.generation, found, held)
					return
				}
			}
		})
	}

	utxos := map[externalapi.DomainOutpoint]externalapi.UTXOEntry{}
	for step := range uint64(1000) {
		next := map[externalapi.DomainOutpoint]externalapi.UTXOEntry{}
		toAdd := map[externalapi.DomainOutpoint]externalapi.UTXOEntry{}
		toRemove := map[externalapi.DomainOutpoint]externalapi.UTXOEntry{}
		for _, outpoint := range pool {
			entry, held := utxos[*outpoint]
			change := random.Intn(4) == 0
			switch {
			case held && change:
				toRemove[*outpoint] = entry
			case held:
				next[*outpoint] = entry
			case change:
				toAdd[*outpoint] = testutils.UTXOEntry(step+1, step+1)
				next[*outpoint] = toAdd[*outpoint]
			}
		}
		stageAndCommitUTXOs(t, dbManager, store, toAdd, toRemove)
		utxos = next
		publishedLock.Lock()
		published = publishedSet{generation: store.VirtualUTXOSetGeneration(), utxos: next}
		publishedLock.Unlock()

		for _, outpoint := range pool {
			entry, found, err := store.LookupUTXOByOutpoint(dbManager, model.NewStagingArea(), outpoint)
			if err != nil {
				t.Fatalf("LookupUTXOByOutpoint: %v", err)
			}
			want, held := next[*outpoint]
			if found != held || found && !entry.Equal(want) {
				t.Fatalf("step %d: found=%t, the committed set holds it: %t", step, found, held)
			}
		}
	}
	close(stop)
	readers.Wait()
}
