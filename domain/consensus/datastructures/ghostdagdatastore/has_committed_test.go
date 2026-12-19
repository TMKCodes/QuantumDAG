package ghostdagdatastore

import (
	"math/big"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// TestHasCommittedIgnoresStagedData pins what DAGKnight's persistent LCA cache relies on: HasCommitted
// is false for data that is only staged, and true for committed data whether or not it is cached,
// keeping trusted and untrusted data apart.
func TestHasCommittedIgnoresStagedData(t *testing.T) {
	dbManager, prefixBucket, teardown := testutils.NewTestDB(t)
	defer teardown()

	store := New(prefixBucket, 10, false).(*ghostdagDataStore)
	blockHash := testutils.Hash(1)
	data := externalapi.NewBlockGHOSTDAGData(7, big.NewInt(123), testutils.Hash(2),
		[]*externalapi.DomainHash{testutils.Hash(3)}, []*externalapi.DomainHash{},
		map[externalapi.DomainHash]externalapi.KType{*testutils.Hash(3): 1}, externalapi.KType(1))

	hasCommitted := func(isTrustedData bool) bool {
		t.Helper()
		has, err := store.HasCommitted(dbManager, blockHash, isTrustedData)
		if err != nil {
			t.Fatalf("HasCommitted: %v", err)
		}
		return has
	}

	stagingArea := model.NewStagingArea()
	store.Stage(stagingArea, blockHash, data, false)
	if hasCommitted(false) {
		t.Errorf("HasCommitted is true for data that is only staged")
	}

	testutils.Commit(t, dbManager, stagingArea)
	if !hasCommitted(false) {
		t.Errorf("HasCommitted is false for committed, cached data")
	}
	store.cache.Clear()
	if !hasCommitted(false) {
		t.Errorf("HasCommitted is false for committed data that is not cached")
	}
	if store.cache.Len() != 0 {
		t.Errorf("HasCommitted left %d entries in the cache, want 0", store.cache.Len())
	}
	if hasCommitted(true) {
		t.Errorf("HasCommitted is true for trusted data that was never stored")
	}
}
