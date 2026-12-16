package consensusstatemanager

import (
	"math/big"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
	"github.com/pkg/errors"
)

var errInjectedDatabaseFailure = errors.New("injected database failure")

type failingUTXOLookupStore struct{ model.ConsensusStateStore }

func (failingUTXOLookupStore) LookupUTXOByOutpoint(model.DBReader, *model.StagingArea, *externalapi.DomainOutpoint) (
	externalapi.UTXOEntry, bool, error,
) {
	return nil, false, errInjectedDatabaseFailure
}

type concurrentUTXOLookupStore struct {
	model.ConsensusStateStore
	mutex      sync.Mutex
	active     int
	maxActive  int
	bothActive chan struct{}
}

func (store *concurrentUTXOLookupStore) LookupUTXOByOutpoint(model.DBReader, *model.StagingArea, *externalapi.DomainOutpoint) (
	externalapi.UTXOEntry, bool, error,
) {
	store.mutex.Lock()
	store.active++
	if store.active > store.maxActive {
		store.maxActive = store.active
		if store.maxActive == 2 {
			close(store.bothActive)
		}
	}
	store.mutex.Unlock()
	defer func() {
		store.mutex.Lock()
		store.active--
		store.mutex.Unlock()
	}()

	select {
	case <-store.bothActive:
	case <-time.After(time.Second):
	}
	return nil, false, errInjectedDatabaseFailure
}

type blockingUTXOLookupStore struct {
	model.ConsensusStateStore
	mutex     sync.Mutex
	active    int
	maxActive int
	entered   chan struct{}
	release   <-chan struct{}
}

func (store *blockingUTXOLookupStore) LookupUTXOByOutpoint(model.DBReader, *model.StagingArea, *externalapi.DomainOutpoint) (
	externalapi.UTXOEntry, bool, error,
) {
	store.mutex.Lock()
	store.active++
	if store.active > store.maxActive {
		store.maxActive = store.active
	}
	store.mutex.Unlock()

	store.entered <- struct{}{}
	<-store.release

	store.mutex.Lock()
	store.active--
	store.mutex.Unlock()
	return nil, false, errInjectedDatabaseFailure
}

type noPruningPointStore struct{ model.PruningStore }

func (noPruningPointStore) HasPruningPoint(model.DBReader, *model.StagingArea) (bool, error) {
	return false, nil
}

type missingGHOSTDAGDataStore struct{ model.GHOSTDAGDataStore }

func (missingGHOSTDAGDataStore) Get(model.DBReader, *model.StagingArea, *externalapi.DomainHash, bool) (*externalapi.BlockGHOSTDAGData, error) {
	return nil, errors.New("no GHOSTDAG data")
}

type fixedPastMedianTimeManager struct{ model.PastMedianTimeManager }

func (fixedPastMedianTimeManager) PastMedianTime(*model.StagingArea, *externalapi.DomainHash) (int64, error) {
	return 0, nil
}

// TestBlockTransactionValidationReportsInputLookupFailures pins that a failure to look up a transaction's inputs that is
// not a missing input - a database read error - fails the block's transaction validation. It used to be dropped: the
// transaction's inputs were never validated, the function returned nil, and the block was stored as UTXO-valid, so a
// transient local fault left a durable status that differs from every other node.
func TestBlockTransactionValidationReportsInputLookupFailures(t *testing.T) {
	csm := &consensusStateManager{
		consensusStateStore:   failingUTXOLookupStore{},
		pruningStore:          noPruningPointStore{},
		ghostdagDataStore:     missingGHOSTDAGDataStore{},
		pastMedianTimeManager: fixedPastMedianTimeManager{},
	}

	header := blockheader.NewImmutableBlockHeader(1, nil, &externalapi.DomainHash{}, &externalapi.DomainHash{},
		&externalapi.DomainHash{}, 0, 0, 0, 1, 0, big.NewInt(0), &externalapi.DomainHash{})
	coinbase := &externalapi.DomainTransaction{}
	spending := &externalapi.DomainTransaction{
		Inputs: []*externalapi.DomainTransactionInput{{
			PreviousOutpoint: externalapi.DomainOutpoint{TransactionID: externalapi.DomainTransactionID{}, Index: 0},
		}},
	}
	block := &externalapi.DomainBlock{Header: header, Transactions: []*externalapi.DomainTransaction{coinbase, spending}}

	err := csm.validateBlockTransactionsAgainstPastUTXO(model.NewStagingArea(), block, nil, nil, nil)
	if !errors.Is(err, errInjectedDatabaseFailure) {
		t.Fatalf("expected the input lookup failure to fail validation, got %v", err)
	}
}

func TestBlockTransactionInputLookupsRunConcurrently(t *testing.T) {
	store := &concurrentUTXOLookupStore{bothActive: make(chan struct{})}
	csm := &consensusStateManager{
		consensusStateStore:   store,
		pruningStore:          noPruningPointStore{},
		ghostdagDataStore:     missingGHOSTDAGDataStore{},
		pastMedianTimeManager: fixedPastMedianTimeManager{},
	}

	header := blockheader.NewImmutableBlockHeader(1, nil, &externalapi.DomainHash{}, &externalapi.DomainHash{},
		&externalapi.DomainHash{}, 0, 0, 0, 1, 0, big.NewInt(0), &externalapi.DomainHash{})
	coinbase := &externalapi.DomainTransaction{}
	spending := func(index uint32) *externalapi.DomainTransaction {
		return &externalapi.DomainTransaction{
			Inputs: []*externalapi.DomainTransactionInput{{
				PreviousOutpoint: externalapi.DomainOutpoint{
					TransactionID: externalapi.DomainTransactionID{},
					Index:         index,
				},
			}},
		}
	}
	block := &externalapi.DomainBlock{
		Header:       header,
		Transactions: []*externalapi.DomainTransaction{coinbase, spending(1), spending(2)},
	}

	err := csm.validateBlockTransactionsAgainstPastUTXO(model.NewStagingArea(), block, nil, nil, nil)
	if !errors.Is(err, errInjectedDatabaseFailure) {
		t.Fatalf("expected the input lookup failure to fail validation, got %v", err)
	}

	store.mutex.Lock()
	maxActive := store.maxActive
	store.mutex.Unlock()
	if maxActive != 2 {
		t.Fatalf("maximum concurrent input lookups = %d, want 2", maxActive)
	}
}

func TestBlockTransactionValidationBoundsConcurrentWorkers(t *testing.T) {
	oldProcs := runtime.GOMAXPROCS(2)
	defer runtime.GOMAXPROCS(oldProcs)

	release := make(chan struct{})
	store := &blockingUTXOLookupStore{
		entered: make(chan struct{}, 8),
		release: release,
	}
	csm := &consensusStateManager{
		consensusStateStore:   store,
		pruningStore:          noPruningPointStore{},
		ghostdagDataStore:     missingGHOSTDAGDataStore{},
		pastMedianTimeManager: fixedPastMedianTimeManager{},
	}

	header := blockheader.NewImmutableBlockHeader(1, nil, &externalapi.DomainHash{}, &externalapi.DomainHash{},
		&externalapi.DomainHash{}, 0, 0, 0, 1, 0, big.NewInt(0), &externalapi.DomainHash{})
	transactions := make([]*externalapi.DomainTransaction, 9)
	transactions[0] = &externalapi.DomainTransaction{}
	for i := 1; i < len(transactions); i++ {
		transactions[i] = &externalapi.DomainTransaction{
			Inputs: []*externalapi.DomainTransactionInput{{
				PreviousOutpoint: externalapi.DomainOutpoint{Index: uint32(i)},
			}},
		}
	}
	block := &externalapi.DomainBlock{Header: header, Transactions: transactions}

	done := make(chan error, 1)
	go func() {
		done <- csm.validateBlockTransactionsAgainstPastUTXO(model.NewStagingArea(), block, nil, nil, nil)
	}()

	for range 2 {
		select {
		case <-store.entered:
		case <-time.After(2 * time.Second):
			close(release)
			<-done
			t.Fatal("transaction validation did not start two concurrent workers")
		}
	}

	select {
	case <-store.entered:
		close(release)
		<-done
		t.Fatal("transaction validation exceeded the GOMAXPROCS worker limit")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)

	if err := <-done; !errors.Is(err, errInjectedDatabaseFailure) {
		t.Fatalf("expected the input lookup failure, got %v", err)
	}
	store.mutex.Lock()
	maxActive := store.maxActive
	store.mutex.Unlock()
	if maxActive != 2 {
		t.Fatalf("maximum concurrent transaction validations = %d, want 2", maxActive)
	}
}

func TestInputsWithinTransactionLookUpConcurrently(t *testing.T) {
	oldProcs := runtime.GOMAXPROCS(2)
	defer runtime.GOMAXPROCS(oldProcs)

	store := &concurrentUTXOLookupStore{bothActive: make(chan struct{})}
	csm := &consensusStateManager{consensusStateStore: store}
	transaction := &externalapi.DomainTransaction{
		Inputs: make([]*externalapi.DomainTransactionInput, 8),
	}
	for i := range transaction.Inputs {
		transaction.Inputs[i] = &externalapi.DomainTransactionInput{
			PreviousOutpoint: externalapi.DomainOutpoint{Index: uint32(i)},
		}
	}

	err := csm.populateTransactionWithUTXOEntriesFromVirtualOrDiff(
		model.NewStagingArea(), transaction, nil, nil)
	if !errors.Is(err, errInjectedDatabaseFailure) {
		t.Fatalf("expected the input lookup failure, got %v", err)
	}

	store.mutex.Lock()
	maxActive := store.maxActive
	store.mutex.Unlock()
	if maxActive != 2 {
		t.Fatalf("maximum concurrent input lookups = %d, want 2", maxActive)
	}
}
