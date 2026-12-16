package utxoindex

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database/binaryserialization"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	consensusutxo "github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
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

type countingDatabase struct {
	database.Database
	getCalls int
}

func (db *countingDatabase) Get(key *database.Key) ([]byte, error) {
	db.getCalls++
	return db.Database.Get(key)
}

// TestSyncedUpdateUsesDiffAmountsWithoutPointReads pins that a known-synced index accounts changes from the diff
// instead of reading every changed key back from Pebble.
func TestSyncedUpdateUsesDiffAmountsWithoutPointReads(t *testing.T) {
	index, load := newLoadedPebbleIndex(t, 10_000)
	oldDB := index.store.database
	spent := load.live[0]
	oldEntry := load.entry(spent)
	added := load.newOutpoint()
	newEntry := load.entry(added)
	diff, err := consensusutxo.NewUTXODiffFromCollections(
		consensusutxo.NewUTXOCollection(map[externalapi.DomainOutpoint]externalapi.UTXOEntry{
			added: newEntry,
		}),
		consensusutxo.NewUTXOCollection(map[externalapi.DomainOutpoint]externalapi.UTXOEntry{
			spent: oldEntry,
		}),
	)
	if err != nil {
		t.Fatalf("NewUTXODiffFromCollections: %s", err)
	}
	supplyBefore, err := index.store.getCirculatingSompiSupply()
	if err != nil {
		t.Fatalf("getCirculatingSompiSupply: %s", err)
	}
	countingDB := &countingDatabase{Database: oldDB}
	index.store.database = countingDB

	_, err = index.Update(&externalapi.VirtualChangeSet{
		VirtualUTXODiff: diff,
		VirtualParents:  []*externalapi.DomainHash{externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{1})},
	}, func() bool { return false })
	if err != nil {
		t.Fatalf("Update: %s", err)
	}
	if countingDB.getCalls != 0 {
		t.Fatalf("point Get calls = %d, want 0", countingDB.getCalls)
	}

	countBytes, err := oldDB.Get(index.store.utxoCountKeyForScriptPublicKey(load.script))
	if err != nil {
		t.Fatalf("get UTXO count: %s", err)
	}
	count, err := binaryserialization.DeserializeUint64(countBytes)
	if err != nil {
		t.Fatalf("deserialize UTXO count: %s", err)
	}
	if count != 10_000 {
		t.Fatalf("UTXO count = %d, want 10000", count)
	}
	supplyAfter, err := index.store.getCirculatingSompiSupply()
	if err != nil {
		t.Fatalf("getCirculatingSompiSupply after update: %s", err)
	}
	wantSupply := supplyBefore - oldEntry.Amount() + newEntry.Amount()
	if supplyAfter != wantSupply {
		t.Fatalf("circulating supply = %d, want %d", supplyAfter, wantSupply)
	}
}
