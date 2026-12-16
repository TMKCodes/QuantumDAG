package mempool

import (
	"fmt"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
)

// consensusValidation is the outcome of validating a transaction against virtual: its inputs are
// populated from virtual's UTXO set, and consensus accepted it except for missingOutpoints.
type consensusValidation struct {
	// newBlockGeneration is the mempool's newBlockGeneration read before validation began. If it has
	// moved on, a block's transactions were applied to the mempool since, and the validation may
	// predate that block.
	newBlockGeneration uint64
	// virtualDAAScore was read before validation began.
	virtualDAAScore  uint64
	missingOutpoints []*externalapi.DomainOutpoint
	// originalUTXOEntries are the transaction's input entries as the caller supplied them. Consensus
	// skips an input that already has one, so validating again starts from these.
	originalUTXOEntries []externalapi.UTXOEntry
}

// validateBeforeLocking runs the part of admission that does not need the mempool write lock: the
// checks that only read the mempool, under the read lock, then consensus validation with no mempool
// lock at all.
//
// Consensus validation verifies every input's signature, which is nearly all of admission's cost,
// most of all with ML-DSA-44. It used to run under the write lock, so every relay flow and RPC
// submission waited for each other's signature checks and admission used one core however many
// peers were sending. It reads only the transaction and virtual's UTXO set, and the mempool lock never
// protected virtual: blocks change it without taking that lock. What the lock does protect - the
// pool, its spends and its orphans - is checked again under it in validateAndInsertTransaction.
//
// The mempool-only checks run first, as they did, so a transaction already in the pool or
// double-spending one is answered without paying for its signatures.
func (mp *mempool) validateBeforeLocking(transaction *externalapi.DomainTransaction) (*consensusValidation, error) {
	// Populate mass in the beginning, it will be used in multiple places throughout the validation and insertion.
	mp.consensusReference.Consensus().PopulateMass(transaction)

	mp.mtx.RLock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "validate_and_insert_transaction.validateBeforeLocking.mp.mtx.RLock")
	err := mp.validateTransactionPreUTXOEntry(transaction)
	newBlockGeneration := mp.newBlockGeneration
	mp.mtx.RUnlock()
	_lockTiming1()
	if err != nil {
		return nil, err
	}

	return mp.validateAgainstConsensus(transaction, newBlockGeneration)
}

// validateAgainstConsensus populates the transaction from virtual and validates it there.
// newBlockGeneration must have been read before it is called.
func (mp *mempool) validateAgainstConsensus(transaction *externalapi.DomainTransaction, newBlockGeneration uint64) (
	*consensusValidation, error,
) {
	originalUTXOEntries := make([]externalapi.UTXOEntry, len(transaction.Inputs))
	for i, input := range transaction.Inputs {
		originalUTXOEntries[i] = input.UTXOEntry
	}

	virtualDAAScore, err := mp.consensusReference.Consensus().GetVirtualDAAScore()
	if err != nil {
		return nil, err
	}

	missingOutpoints, err := mp.populateFromConsensus(transaction)
	if err != nil {
		return nil, err
	}

	return &consensusValidation{
		newBlockGeneration:  newBlockGeneration,
		virtualDAAScore:     virtualDAAScore,
		missingOutpoints:    missingOutpoints,
		originalUTXOEntries: originalUTXOEntries,
	}, nil
}

// maxUnlockedRevalidations is how many times insertValidatedTransaction validates a transaction against
// virtual again without the mempool lock, because blocks kept being applied meanwhile, before it
// settles for validating under the lock. A validation takes a fraction of a millisecond and blocks
// are applied about ten times a second, so a second pass rarely misses and a third almost never.
const maxUnlockedRevalidations = 3

// insertValidatedTransaction finishes admission of a transaction validated by validateBeforeLocking.
//
// When a block's transactions were applied to the mempool since that validation began, the
// transaction must be validated against virtual again (see validateAndInsertTransaction). Doing that
// under the mempool write lock made the lock wait for the consensus lock, which block insertion and
// template building hold for tens of milliseconds and more under load: every admission and every
// block applied to the mempool queued behind one transaction's wait. Under 2,500 transactions per
// second that held the write lock 62% of the time and admission took 129 ms on average. So the
// validation is repeated here without the mempool lock, from a generation read under it, exactly as
// validateBeforeLocking did the first time, and the lock is taken again to insert. Only when blocks
// keep arriving through maxUnlockedRevalidations passes does validateAndInsertTransaction validate
// under the lock, as before.
func (mp *mempool) insertValidatedTransaction(transaction *externalapi.DomainTransaction, isHighPriority bool,
	allowOrphan bool, isLocalSubmission bool, validation *consensusValidation,
) (acceptedTransactions []*externalapi.DomainTransaction, err error) {
	for attempt := 0; ; attempt++ {
		if validation.newBlockGeneration != mp.newBlockGeneration && attempt < maxUnlockedRevalidations {
			validation, err = mp.revalidateAgainstConsensus(transaction, validation, mp.newBlockGeneration)
			if err != nil {
				return nil, err
			}
			continue
		}

		mp.mtx.Lock()
		_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "validate_and_insert_transaction.insertValidatedTransaction.mp.mtx.Lock")
		acceptedTransactions, err = mp.validateAndInsertTransaction(
			transaction, isHighPriority, allowOrphan, isLocalSubmission, validation)
		mp.mtx.Unlock()
		_lockTiming2()
		return acceptedTransactions, err
	}
}

// revalidateAgainstConsensus validates transaction against virtual again, from the UTXO entries it
// came with. newBlockGeneration must have been read before it is called.
func (mp *mempool) revalidateAgainstConsensus(transaction *externalapi.DomainTransaction,
	validation *consensusValidation, newBlockGeneration uint64,
) (*consensusValidation, error) {
	for i, input := range transaction.Inputs {
		input.UTXOEntry = validation.originalUTXOEntries[i]
	}
	return mp.validateAgainstConsensus(transaction, newBlockGeneration)
}

// validateAndInsertTransaction finishes admission under the mempool write lock, given the transaction's
// validation against virtual.
//
// That validation may be stale in one way that matters. A block spending one of the transaction's
// inputs can reach virtual before the validation reads it and have its transactions applied here
// after: handleNewBlockTransactions then found nothing of this transaction to remove, and inserting
// it would leave a pool transaction spending a spent coin. While the write lock was held across
// validation that could not happen, since applying a block waits for the lock. So if any block was
// applied since validation began, validate again now, under the lock. insertValidatedTransaction
// normally does that without the lock before calling this; this is the fallback for when blocks kept
// arriving. That repeats the signature checks only nominally: the signature caches hold every
// signature the first pass verified.
func (mp *mempool) validateAndInsertTransaction(transaction *externalapi.DomainTransaction, isHighPriority bool,
	allowOrphan bool, isLocalSubmission bool, validation *consensusValidation,
) (acceptedTransactions []*externalapi.DomainTransaction, err error) {
	if log.Level() <= logger.LevelTrace {
		onEnd := logger.LogAndMeasureExecutionTime(log,
			fmt.Sprintf("validateAndInsertTransaction %s", consensushashing.TransactionID(transaction)))
		defer onEnd()
	}

	// Mass is known from here on, so the compound shape can be judged. This must also precede the
	// orphan branch below, so that a compound transaction arriving before its parents is protected
	// while it waits in the orphan pool.
	isHighPriority = mp.raisePriorityIfCompound(transaction, isHighPriority)

	// The pool may have changed since validateBeforeLocking looked at it.
	err = mp.validateTransactionPreUTXOEntry(transaction)
	if err != nil {
		return nil, err
	}

	if validation.newBlockGeneration != mp.newBlockGeneration {
		validation, err = mp.revalidateAgainstConsensus(transaction, validation, mp.newBlockGeneration)
		if err != nil {
			return nil, err
		}
	}

	parentsInPool := mp.transactionsPool.getParentTransactionsInPool(transaction)
	missingOutpoints := validation.missingOutpoints

	if len(missingOutpoints) > 0 {
		// Inputs spending unconfirmed or unknown outputs are younger than any minimum input age.
		if mp.config.InputMinAgeDAAScore > 0 {
			return nil, mp.inputsWithoutUTXOEntryError(transaction, missingOutpoints)
		}
		if !allowOrphan {
			str := fmt.Sprintf("Transaction %s is an orphan, where allowOrphan = false",
				consensushashing.TransactionID(transaction))
			return nil, transactionRuleError(RejectBadOrphan, str)
		}

		return nil, mp.orphansPool.maybeAddOrphan(transaction, isHighPriority, isLocalSubmission)
	}

	err = mp.validateTransactionInContextAt(transaction, isLocalSubmission, validation.virtualDAAScore)
	if err != nil {
		return nil, err
	}

	mempoolTransaction, err := mp.transactionsPool.addTransactionAt(
		transaction, parentsInPool, isHighPriority, validation.virtualDAAScore)
	if err != nil {
		return nil, err
	}

	// Record the transaction against the compound rate limit - only when this node's own RPC
	// submitted it. Counting relayed traffic here is what let one busy address exhaust every node's
	// budget at once; see validateTransactionInContext.
	if isLocalSubmission {
		txID := consensushashing.TransactionID(transaction)
		mp.compoundTxRateLimiter.recordTransaction(transaction, txID.String())
	}

	acceptedOrphans, err := mp.orphansPool.processOrphansAfterAcceptedTransaction(mempoolTransaction.Transaction())
	if err != nil {
		return nil, err
	}

	// Accepted orphans are recorded at their original arrival time inside the orphan pool

	acceptedTransactions = append([]*externalapi.DomainTransaction{transaction.Clone()}, acceptedOrphans...) // these pointer leave the mempool, hence we clone.

	err = mp.transactionsPool.limitTransactionCount()
	if err != nil {
		return nil, err
	}

	return acceptedTransactions, nil
}

// raisePriorityIfCompound treats a compound transaction as high priority.
//
// High priority means two things in this mempool: expireOldTransactions leaves the transaction alone,
// and limitTransactionCount will not evict it to make room. A compound transaction needs both. It folds
// many coins into one, so it is large and slow to be selected into a block, and its inputs are exactly
// the coins the sender needs freed before anything else can be spent - if it expires unmined, the
// sender is back where it started and its dependants leave the pool with it.
//
// The node that receives the transaction over RPC already gives it priority; relay does not. So the
// same transaction was kept on the submitter's node and expired on every other node in the network -
// including the ones that had to mine it. That asymmetry is what this removes.
//
// Note what this does not do: it does not exempt the transaction from the compound rate limiter. A
// sender flooding compound transactions is still throttled at the door, which is the right place for
// it; this only decides how long a transaction that was already admitted is kept.
func (mp *mempool) raisePriorityIfCompound(transaction *externalapi.DomainTransaction, isHighPriority bool) bool {
	if isHighPriority || !mp.compoundTxRateLimiter.looksLikeCompoundTransaction(transaction) {
		return isHighPriority
	}

	// A zero CompoundTxMinInputsThreshold satisfies "inputs >= threshold" for every transaction. To the
	// rate limiter that is a coherent setting - throttle everything - and it keeps that meaning. Here it
	// would mean every transaction is high priority, and therefore that nothing in this mempool ever
	// expires or is evicted, which is not a throttle but the removal of the pool's only bound. So when
	// the degenerate input rule is the only thing that matched, fall back to the ordinary lifetime; a
	// genuinely large transaction still qualifies on mass.
	if mp.config.CompoundTxMinInputsThreshold == 0 && transaction.LoadMass() <= MaximumStandardTransactionMass/2 {
		return isHighPriority
	}

	log.Debugf("Transaction %s is a compound transaction (%d inputs, mass %d), raising it to high "+
		"priority so that the mempool does not expire it", consensushashing.TransactionID(transaction),
		len(transaction.Inputs), transaction.LoadMass())
	return true
}
