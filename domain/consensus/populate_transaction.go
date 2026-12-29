package consensus

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// virtualStateSnapshot is virtual's info, without its required difficulty, and the generation of the UTXO
// set committed with it.
type virtualStateSnapshot struct {
	info              *externalapi.VirtualInfo
	utxoSetGeneration uint64
}

// maxLockFreePopulationAttempts bounds how often a transaction's coins are looked up again because virtual
// moved meanwhile. Each retry waits for the consensus lock once, so past this it is cheaper to keep it.
const maxLockFreePopulationAttempts = 3

// newVirtualStateSnapshotNoLock computes the snapshot of the committed virtual. The caller holds the lock.
func (s *consensus) newVirtualStateSnapshotNoLock() (*virtualStateSnapshot, error) {
	info, err := s.virtualStateNoLock(model.NewStagingArea())
	if err != nil {
		return nil, err
	}
	return &virtualStateSnapshot{
		info:              info,
		utxoSetGeneration: s.consensusStateStore.VirtualUTXOSetGeneration(),
	}, nil
}

// currentVirtualStateSnapshot returns a snapshot whose UTXO set was the committed one a moment ago. It takes
// the consensus lock only when the published snapshot is behind: a commit is under way, or virtual changed
// on a path that publishes none.
func (s *consensus) currentVirtualStateSnapshot() (*virtualStateSnapshot, error) {
	isCurrent := func(snapshot *virtualStateSnapshot) bool {
		return snapshot != nil && snapshot.utxoSetGeneration == s.consensusStateStore.VirtualUTXOSetGeneration()
	}
	if snapshot := s.virtualStateSnapshot.Load(); isCurrent(snapshot) {
		return snapshot, nil
	}

	s.lock.Lock()
	defer s.lock.Unlock()
	if snapshot := s.virtualStateSnapshot.Load(); isCurrent(snapshot) {
		return snapshot, nil
	}
	snapshot, err := s.newVirtualStateSnapshotNoLock()
	if err != nil {
		return nil, err
	}
	s.virtualStateSnapshot.Store(snapshot)
	return snapshot, nil
}

// populateTransactionWithConsensusData fills the transaction's inputs with their UTXO entries from virtual
// and runs the validation steps that read consensus state. It returns the staging area and DAA score so the
// caller can finish validation.
//
// The coins are looked up without the consensus lock. They come from the database whenever the caches do not
// hold them, and with the lock held for that, a stream of transactions kept it about a third of the time while
// blocks waited. Everything read here still describes one committed virtual: the DAA score and past median
// time come from a snapshot, and the coins count only if virtual's UTXO set is at the snapshot's generation
// both before and after the lookups. If virtual moved, they are looked up again in the new one.
func (s *consensus) populateTransactionWithConsensusData(transaction *externalapi.DomainTransaction) (
	*model.StagingArea, uint64, error,
) {
	for range maxLockFreePopulationAttempts {
		snapshot, err := s.currentVirtualStateSnapshot()
		if err != nil {
			// The snapshot holds more than this needs, so the lookup under the lock may still succeed.
			break
		}
		daaScore := snapshot.info.DAAScore

		err = s.transactionValidator.ValidateTransactionInIsolation(transaction, daaScore)
		if err != nil {
			return nil, 0, err
		}

		isCurrent, err := s.consensusStateManager.PopulateTransactionWithUTXOEntriesAtGeneration(
			transaction, snapshot.utxoSetGeneration)
		if err != nil {
			return nil, 0, err
		}
		if !isCurrent {
			continue
		}

		stagingArea := model.NewStagingArea()
		err = s.transactionValidator.ValidateTransactionInContextIgnoringUTXO(
			stagingArea, transaction, model.VirtualBlockHash, snapshot.info.PastMedianTime, daaScore)
		if err != nil {
			return nil, 0, err
		}
		return stagingArea, daaScore, nil
	}
	return s.populateTransactionWithConsensusDataUnderLock(transaction)
}
