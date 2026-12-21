package acceptancedatastore

import (
	"bytes"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database/serialization"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/blockstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// acceptanceFixture is a stored block with an ML-DSA-44 sized spend, and acceptance data that merges it.
type acceptanceFixture struct {
	dbManager       model.DBManager
	prefixBucket    model.DBBucket
	blockStore      model.BlockStore
	blockHash       *externalapi.DomainHash
	mergedBlockHash *externalapi.DomainHash
	signatureScript []byte
	acceptanceData  externalapi.AcceptanceData
}

func newAcceptanceFixture(t *testing.T) (*acceptanceFixture, func()) {
	dbManager, prefixBucket, teardown := testutils.NewTestDB(t)
	blockStore, err := blockstore.New(dbManager, prefixBucket, 10, 1<<20, false)
	if err != nil {
		t.Fatalf("blockstore.New: %+v", err)
	}
	f := &acceptanceFixture{
		dbManager: dbManager, prefixBucket: prefixBucket, blockStore: blockStore,
		blockHash: testutils.Hash(1), mergedBlockHash: testutils.Hash(2),
		signatureScript: bytes.Repeat([]byte{0xa7}, 3739),
	}

	entry := testutils.UTXOEntry(10, 3)
	newTransaction := func(inputs []*externalapi.DomainTransactionInput) *externalapi.DomainTransaction {
		return &externalapi.DomainTransaction{Inputs: inputs, Outputs: []*externalapi.DomainTransactionOutput{}, Payload: []byte{}}
	}
	spend := func(entry externalapi.UTXOEntry) *externalapi.DomainTransaction {
		return newTransaction([]*externalapi.DomainTransactionInput{{
			PreviousOutpoint: *testutils.Outpoint(5, 1), SignatureScript: f.signatureScript, SigOpCount: 1, UTXOEntry: entry}})
	}
	block := &externalapi.DomainBlock{
		Header:       dagconfig.MainnetParams.GenesisBlock.Header,
		Transactions: []*externalapi.DomainTransaction{newTransaction(nil), spend(nil), spend(nil)},
	}
	stagingArea := model.NewStagingArea()
	blockStore.Stage(stagingArea, f.mergedBlockHash, block)
	testutils.Commit(t, dbManager, stagingArea)

	// A rejected coinbase, an accepted spend and a rejected one: each keeps its own verdict.
	f.acceptanceData = externalapi.AcceptanceData{{
		BlockHash: f.mergedBlockHash,
		TransactionAcceptanceData: []*externalapi.TransactionAcceptanceData{
			{Transaction: newTransaction([]*externalapi.DomainTransactionInput{}), TransactionInputUTXOEntries: []externalapi.UTXOEntry{}},
			{Transaction: spend(entry), Fee: 7, IsAccepted: true, TransactionInputUTXOEntries: []externalapi.UTXOEntry{entry}},
			{Transaction: spend(nil), TransactionInputUTXOEntries: []externalapi.UTXOEntry{}},
		},
	}}
	return f, teardown
}

// newStore returns a store with an empty cache, which reads from the database first.
func (f *acceptanceFixture) newStore() *acceptanceDataStore {
	return New(f.prefixBucket, f.blockStore, 10, 1<<20, false).(*acceptanceDataStore)
}

func (f *acceptanceFixture) assertReads(t *testing.T, store *acceptanceDataStore, from string) {
	t.Helper()
	got, err := store.Get(f.dbManager, model.NewStagingArea(), f.blockHash)
	if err != nil {
		t.Fatalf("Get from the %s: %+v", from, err)
	}
	if !got.Equal(f.acceptanceData) {
		t.Fatalf("acceptance data from the %s differs from what was staged", from)
	}
	inputs := got[0].TransactionAcceptanceData[1].Transaction.Inputs
	if !bytes.Equal(inputs[0].SignatureScript, f.signatureScript) || inputs[0].UTXOEntry == nil {
		t.Fatalf("the accepted transaction from the %s lacks its signature script or UTXO entry", from)
	}
}

func TestAcceptanceDataStoreRoundTripAndDelete(t *testing.T) {
	f, teardown := newAcceptanceFixture(t)
	defer teardown()

	store := f.newStore()
	stagingArea := model.NewStagingArea()
	store.Stage(stagingArea, f.blockHash, f.acceptanceData)
	testutils.Commit(t, f.dbManager, stagingArea)
	f.assertReads(t, store, "cache")
	f.assertReads(t, f.newStore(), "database")

	stagingArea = model.NewStagingArea()
	store.Delete(stagingArea, f.blockHash)
	testutils.Commit(t, f.dbManager, stagingArea)
	_, err := store.Get(f.dbManager, model.NewStagingArea(), f.blockHash)
	if !database.IsNotFoundError(err) {
		t.Fatalf("expected not-found after delete, got %v", err)
	}
}

// TestAcceptanceDataIsStoredWithoutTransactions pins that acceptance data does not store the merged
// transactions a second time.
func TestAcceptanceDataIsStoredWithoutTransactions(t *testing.T) {
	f, teardown := newAcceptanceFixture(t)
	defer teardown()

	store := f.newStore()
	stagingArea := model.NewStagingArea()
	store.Stage(stagingArea, f.blockHash, f.acceptanceData)
	testutils.Commit(t, f.dbManager, stagingArea)

	stored, err := f.dbManager.Get(store.hashAsKey(f.blockHash))
	if err != nil {
		t.Fatalf("Get: %+v", err)
	}
	if len(stored) > 200 {
		t.Fatalf("acceptance data of two %d-byte spends takes %d bytes", len(f.signatureScript), len(stored))
	}
}

// TestAcceptanceDataWithEmbeddedTransactionsIsRead pins that acceptance data written before the
// transactions were left out is still read, and from its own copy.
func TestAcceptanceDataWithEmbeddedTransactionsIsRead(t *testing.T) {
	f, teardown := newAcceptanceFixture(t)
	defer teardown()

	dbAcceptanceData := serialization.DomainAcceptanceDataToDbAcceptanceData(f.acceptanceData)
	for i, entry := range dbAcceptanceData.BlockAcceptanceData[0].TransactionAcceptanceData {
		entry.Transaction = serialization.DomainTransactionToDbTransaction(
			f.acceptanceData[0].TransactionAcceptanceData[i].Transaction)
	}
	stored, err := dbAcceptanceData.MarshalVT()
	if err != nil {
		t.Fatalf("MarshalVT: %+v", err)
	}
	store := f.newStore()
	if err := f.dbManager.Put(store.hashAsKey(f.blockHash), stored); err != nil {
		t.Fatalf("Put: %+v", err)
	}
	stagingArea := model.NewStagingArea()
	f.blockStore.Delete(stagingArea, f.mergedBlockHash)
	testutils.Commit(t, f.dbManager, stagingArea)
	f.assertReads(t, store, "database")
	f.assertReads(t, store, "cache")
}

// TestAcceptanceDataOfAPrunedMergedBlockIsNotFound pins that a merged block without a body reads as
// missing data, which callers handle, and not as a fault or as data without its transactions.
func TestAcceptanceDataOfAPrunedMergedBlockIsNotFound(t *testing.T) {
	f, teardown := newAcceptanceFixture(t)
	defer teardown()

	store := f.newStore()
	stagingArea := model.NewStagingArea()
	store.Stage(stagingArea, f.blockHash, f.acceptanceData)
	f.blockStore.Delete(stagingArea, f.mergedBlockHash)
	testutils.Commit(t, f.dbManager, stagingArea)
	for _, from := range []string{"cache", "database"} {
		_, err := store.Get(f.dbManager, model.NewStagingArea(), f.blockHash)
		if !database.IsNotFoundError(err) {
			t.Fatalf("expected not-found from the %s, got %v", from, err)
		}
		store = f.newStore()
	}
}
