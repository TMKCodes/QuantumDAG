package consensusstatestore

import (
	"math/rand"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
)

// TestAbsentUTXOCacheAnswersAsTheDatabase pins that a lookup answered by absentVirtualUTXOCache
// gives the database's answer. It runs random commits over a small pool of coins: each one spends
// some coins, recreates some spent ones and creates some new ones. Now and then a pruning-point
// import replaces the whole set, and now and then virtualUTXOSetCache is dropped. After every step,
// every coin in the pool is looked up, populating the caches and not, and each answer must match a
// direct read of the database. A coin a commit spent must then be answered without a database read.
func TestAbsentUTXOCacheAnswersAsTheDatabase(t *testing.T) {
	dbManager, prefixBucket, teardown := testutils.NewTestDB(t)
	defer teardown()
	store := New(prefixBucket, 8, false).(*consensusStateStore)

	random := rand.New(rand.NewSource(11))
	pool := make([]*externalapi.DomainOutpoint, 40)
	for i := range pool {
		pool[i] = randomOutpoint(random)
	}
	// inSet is what the database's virtual UTXO set holds.
	inSet := map[externalapi.DomainOutpoint]externalapi.UTXOEntry{}
	version := uint64(0)
	newEntry := func() externalapi.UTXOEntry {
		version++
		return testutils.UTXOEntry(version, version)
	}

	for step := 0; step < 300; step++ {
		var justSpent []*externalapi.DomainOutpoint
		switch {
		case step%50 == 49:
			imported := map[externalapi.DomainOutpoint]externalapi.UTXOEntry{}
			for _, outpoint := range pool {
				if random.Intn(2) == 0 {
					imported[*outpoint] = newEntry()
				}
			}
			importUTXOSet(t, dbManager, store, imported)
			inSet = imported
		default:
			toAdd := map[externalapi.DomainOutpoint]externalapi.UTXOEntry{}
			toRemove := map[externalapi.DomainOutpoint]externalapi.UTXOEntry{}
			for _, outpoint := range pool {
				entry, held := inSet[*outpoint]
				switch {
				case held && random.Intn(4) == 0:
					toRemove[*outpoint] = entry
					justSpent = append(justSpent, outpoint)
				case !held && random.Intn(4) == 0:
					toAdd[*outpoint] = newEntry()
				}
			}
			stageAndCommitUTXOs(t, dbManager, store, toAdd, toRemove)
			for outpoint := range toRemove {
				delete(inSet, outpoint)
			}
			for outpoint, entry := range toAdd {
				inSet[outpoint] = entry
			}
		}
		if random.Intn(5) == 0 {
			store.virtualUTXOSetCache.Clear()
		}

		for _, outpoint := range justSpent {
			db := &readCountingDB{DBReader: dbManager}
			if _, found, err := store.LookupUTXOByOutpoint(db, model.NewStagingArea(), outpoint); err != nil || found {
				t.Fatalf("step %d: a coin the last commit spent: found=%t err=%v", step, found, err)
			}
			if db.reads != 0 {
				t.Fatalf("step %d: a coin the last commit spent took %d database reads, want 0", step, db.reads)
			}
		}

		for _, outpoint := range pool {
			key, err := store.utxoKey(outpoint)
			if err != nil {
				t.Fatalf("utxoKey: %v", err)
			}
			inDatabase, err := dbManager.Has(key)
			if err != nil {
				t.Fatalf("Has: %v", err)
			}
			want, inCopy := inSet[*outpoint]
			if inDatabase != inCopy {
				t.Fatalf("step %d: the database holds %s: %t, the test's copy says %t", step, outpoint, inDatabase, inCopy)
			}
			for _, lookup := range []func(model.DBReader, *model.StagingArea, *externalapi.DomainOutpoint) (externalapi.UTXOEntry, bool, error){
				store.LookupUTXOByOutpointWithoutPopulatingCache, store.LookupUTXOByOutpoint,
			} {
				entry, found, err := lookup(dbManager, model.NewStagingArea(), outpoint)
				if err != nil {
					t.Fatalf("step %d: lookup: %v", step, err)
				}
				if found != inDatabase {
					t.Fatalf("step %d: lookup of %s found=%t, the database holds it: %t", step, outpoint, found, inDatabase)
				}
				if found && !entry.Equal(want) {
					t.Fatalf("step %d: lookup of %s returned %v, the database holds %v", step, outpoint, entry, want)
				}
			}
		}
	}
}

func importUTXOSet(t *testing.T, dbManager model.DBManager, store *consensusStateStore,
	utxos map[externalapi.DomainOutpoint]externalapi.UTXOEntry,
) {
	t.Helper()
	if err := store.StartImportingPruningPointUTXOSet(dbManager); err != nil {
		t.Fatalf("StartImportingPruningPointUTXOSet: %v", err)
	}
	if err := store.ImportPruningPointUTXOSetIntoVirtualUTXOSet(dbManager, utxo.NewUTXOCollection(utxos).Iterator()); err != nil {
		t.Fatalf("ImportPruningPointUTXOSetIntoVirtualUTXOSet: %v", err)
	}
	if err := store.FinishImportingPruningPointUTXOSet(dbManager); err != nil {
		t.Fatalf("FinishImportingPruningPointUTXOSet: %v", err)
	}
}
