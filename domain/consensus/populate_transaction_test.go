package consensus

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/util/staging"
	"github.com/pkg/errors"
)

func newPopulationTestConsensus(tb testing.TB) (*testConsensus, func()) {
	tb.Helper()
	config := &Config{Params: dagconfig.SimnetParams}
	config.SkipProofOfWork = true
	tc, teardown, err := NewFactory().NewTestConsensus(config, "TransactionPopulation")
	if err != nil {
		tb.Fatalf("NewTestConsensus: %+v", err)
	}
	return tc.(*testConsensus), func() { teardown(false) }
}

func populationTestOutpoint(id byte) externalapi.DomainOutpoint {
	return externalapi.DomainOutpoint{
		TransactionID: *externalapi.NewDomainTransactionIDFromByteArray(&[externalapi.DomainHashSize]byte{id}),
	}
}

// anyoneCanSpendEntry is a coin locked by a bare OP_TRUE.
func anyoneCanSpendEntry() externalapi.UTXOEntry {
	return utxo.NewUTXOEntry(constants.SompiPerQuantumDAG,
		&externalapi.ScriptPublicKey{Script: []byte{0x51}, Version: 0}, false, 0)
}

func spendingTransaction(outpoints ...externalapi.DomainOutpoint) *externalapi.DomainTransaction {
	transaction := &externalapi.DomainTransaction{
		Version:      constants.MaxTransactionVersion,
		SubnetworkID: subnetworks.SubnetworkIDNative,
		Payload:      []byte{},
		Outputs: []*externalapi.DomainTransactionOutput{{
			Value:           constants.SompiPerQuantumDAG / 2,
			ScriptPublicKey: &externalapi.ScriptPublicKey{Script: []byte{0x51}, Version: 0},
		}},
	}
	for _, outpoint := range outpoints {
		transaction.Inputs = append(transaction.Inputs, &externalapi.DomainTransactionInput{
			PreviousOutpoint: outpoint, Sequence: constants.MaxTxInSequenceNum,
		})
	}
	return transaction
}

// moveVirtualUTXOSetNoLock commits a change of virtual's UTXO set. The caller holds the consensus lock.
func moveVirtualUTXOSetNoLock(tb testing.TB, tc *testConsensus, create, spend []externalapi.DomainOutpoint) {
	collection := func(outpoints []externalapi.DomainOutpoint) externalapi.UTXOCollection {
		entries := make(map[externalapi.DomainOutpoint]externalapi.UTXOEntry, len(outpoints))
		for _, outpoint := range outpoints {
			entries[outpoint] = anyoneCanSpendEntry()
		}
		return utxo.NewUTXOCollection(entries)
	}
	diff, err := utxo.NewUTXODiffFromCollections(collection(create), collection(spend))
	if err != nil {
		tb.Errorf("NewUTXODiffFromCollections: %+v", err)
		return
	}
	stagingArea := model.NewStagingArea()
	tc.consensusStateStore.StageVirtualUTXODiff(stagingArea, diff)
	if err := staging.CommitAllChanges(tc.databaseContext, stagingArea); err != nil {
		tb.Errorf("CommitAllChanges: %+v", err)
	}
}

func missingOutpointCount(err error) int {
	var missing ruleerrors.ErrMissingTxOut
	if !errors.As(err, &missing) {
		return 0
	}
	return len(missing.MissingOutpoints)
}

// TestTransactionValidationDoesNotWaitForTheConsensusLock pins that a transaction is validated while another
// caller holds the consensus lock, as block validation does for tens of milliseconds, whether its coins
// exist or not.
func TestTransactionValidationDoesNotWaitForTheConsensusLock(t *testing.T) {
	tc, teardown := newPopulationTestConsensus(t)
	defer teardown()
	held, absent := populationTestOutpoint(1), populationTestOutpoint(2)

	tc.lock.Lock()
	moveVirtualUTXOSetNoLock(t, tc, []externalapi.DomainOutpoint{held}, nil)
	tc.publishVirtualSnapshotNoLock()
	type result struct{ spendsHeld, spendsAbsent error }
	done := make(chan result, 1)
	go func() {
		done <- result{
			tc.ValidateTransactionAndPopulateWithConsensusData(spendingTransaction(held)),
			tc.ValidateTransactionAndPopulateWithConsensusData(spendingTransaction(held, absent)),
		}
	}()
	select {
	case got := <-done:
		tc.lock.Unlock()
		if got.spendsHeld != nil {
			t.Fatalf("a transaction spending an existing coin: %+v", got.spendsHeld)
		}
		if missingOutpointCount(got.spendsAbsent) != 1 {
			t.Fatalf("a transaction with one coin missing: %v", got.spendsAbsent)
		}
	case <-time.After(30 * time.Second):
		tc.lock.Unlock()
		t.Fatal("transaction validation waited for the consensus lock")
	}
}

// movingConsensusStateManager moves virtual's UTXO set right before a lock-free population.
type movingConsensusStateManager struct {
	model.ConsensusStateManager
	move         func()
	attempts     int
	locked       int
	movesPending int
}

func (m *movingConsensusStateManager) PopulateTransactionWithUTXOEntriesAtGeneration(
	transaction *externalapi.DomainTransaction, generation uint64,
) (bool, error) {
	m.attempts++
	if m.movesPending > 0 {
		m.movesPending--
		m.move()
	}
	return m.ConsensusStateManager.PopulateTransactionWithUTXOEntriesAtGeneration(transaction, generation)
}

func (m *movingConsensusStateManager) PopulateTransactionWithUTXOEntries(
	stagingArea *model.StagingArea, transaction *externalapi.DomainTransaction,
) error {
	m.locked++
	return m.ConsensusStateManager.PopulateTransactionWithUTXOEntries(stagingArea, transaction)
}

// TestTransactionPopulationRetriesWhenVirtualMoves pins that a transaction is validated against the new
// virtual when virtual moves under the lookup, and that it is validated under the lock when virtual keeps
// moving.
func TestTransactionPopulationRetriesWhenVirtualMoves(t *testing.T) {
	tc, teardown := newPopulationTestConsensus(t)
	defer teardown()
	outpoint := populationTestOutpoint(1)
	inner := tc.consensus.consensusStateManager
	defer func() { tc.consensus.consensusStateManager = inner }()

	for _, test := range []struct {
		name                     string
		moves                    int
		wantAttempts, wantLocked int
	}{
		{"virtual stays", 0, 1, 0},
		{"virtual moves once", 1, 2, 0},
		{"virtual keeps moving", 100, maxLockFreePopulationAttempts, 1},
	} {
		exists := false
		moving := &movingConsensusStateManager{ConsensusStateManager: inner, movesPending: test.moves}
		moving.move = func() {
			tc.lock.Lock()
			defer tc.lock.Unlock()
			if exists {
				moveVirtualUTXOSetNoLock(t, tc, nil, []externalapi.DomainOutpoint{outpoint})
			} else {
				moveVirtualUTXOSetNoLock(t, tc, []externalapi.DomainOutpoint{outpoint}, nil)
			}
			exists = !exists
		}
		tc.consensus.consensusStateManager = moving
		transaction := spendingTransaction(outpoint)
		err := tc.ValidateTransactionAndPopulateWithConsensusData(transaction)
		if exists && err != nil {
			t.Fatalf("%s: the coin exists: %+v", test.name, err)
		}
		if !exists && missingOutpointCount(err) != 1 {
			t.Fatalf("%s: the coin does not exist: %v", test.name, err)
		}
		if (transaction.Inputs[0].UTXOEntry != nil) != exists {
			t.Fatalf("%s: the input is populated: %t, the coin exists: %t",
				test.name, transaction.Inputs[0].UTXOEntry != nil, exists)
		}
		if moving.attempts != test.wantAttempts || moving.locked != test.wantLocked {
			t.Fatalf("%s: %d attempts without the lock and %d under it, want %d and %d",
				test.name, moving.attempts, moving.locked, test.wantAttempts, test.wantLocked)
		}
		if exists {
			moving.move()
		}
	}
}

// TestTransactionPopulationSeesOneVirtual swaps coins while transactions spending all of them are validated:
// each commit spends half of them and creates the other half back, so in every committed set exactly half
// exist. A validation that mixed two sets would find another number missing.
func TestTransactionPopulationSeesOneVirtual(t *testing.T) {
	tc, teardown := newPopulationTestConsensus(t)
	defer teardown()

	for _, inputs := range []int{2, 16} { // looked up one by one, and in parallel
		var first, second, all []externalapi.DomainOutpoint
		for i := range inputs {
			outpoint := populationTestOutpoint(byte(inputs + i + 1))
			all = append(all, outpoint)
			if i%2 == 0 {
				first = append(first, outpoint)
			} else {
				second = append(second, outpoint)
			}
		}
		tc.lock.Lock()
		moveVirtualUTXOSetNoLock(t, tc, first, nil)
		tc.publishVirtualSnapshotNoLock()
		tc.lock.Unlock()

		var stop atomic.Bool
		var validators sync.WaitGroup
		var validated atomic.Int64
		for range 4 {
			validators.Go(func() {
				for !stop.Load() {
					err := tc.ValidateTransactionAndPopulateWithConsensusData(spendingTransaction(all...))
					if missing := missingOutpointCount(err); missing != inputs/2 {
						t.Errorf("%d of %d inputs missing, want half: %v", missing, inputs, err)
						return
					}
					validated.Add(1)
				}
			})
		}
		held, spent := first, second
		for range 500 {
			tc.lock.Lock()
			moveVirtualUTXOSetNoLock(t, tc, spent, held)
			tc.publishVirtualSnapshotNoLock()
			tc.lock.Unlock()
			held, spent = spent, held
			time.Sleep(100 * time.Microsecond)
		}
		stop.Store(true)
		validators.Wait()
		if validated.Load() == 0 && !t.Failed() {
			t.Fatal("no transaction was validated while virtual moved")
		}
		tc.lock.Lock()
		moveVirtualUTXOSetNoLock(t, tc, nil, held)
		tc.lock.Unlock()
	}
}
