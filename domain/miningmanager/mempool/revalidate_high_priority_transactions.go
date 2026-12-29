package mempool

import (
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/mempool/model"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/pkg/errors"
)

// revalidationBatchSize is how many transactions are revalidated each time the mempool lock is taken. At a
// few microseconds each, a batch holds the lock for less than a millisecond.
const revalidationBatchSize = 100

// maxRevalidatedTransactions is about how many transactions one pass revalidates. Without a limit, a pass over a
// long queue competes for the mempool lock for seconds and announces the whole queue to every peer again.
const maxRevalidatedTransactions = 10_000

// revalidateHighPriorityTransactions validates high-priority transactions against virtual again, removes the ones
// that are no longer valid, and returns clones of the others. When more than maxRevalidatedTransactions are
// waiting, it takes some of them; which ones varies between passes.
//
// Every transaction submitted to this node is high priority, so there can be tens of thousands. All of them
// used to be validated in one go under the mempool write lock, which stopped transaction admission, block
// templates and the mempool update of every new block for the whole pass. The lock is released between
// batches instead. A transaction that left the pool meanwhile is skipped, and one that was added meanwhile
// has just been validated.
func (mp *mempool) revalidateHighPriorityTransactions() ([]*externalapi.DomainTransaction, error) {
	onEnd := logger.LogAndMeasureExecutionTime(log, "revalidateHighPriorityTransactions")
	defer onEnd()

	mp.mtx.RLock()
	transactions := mp.highPriorityTransactionsParentsFirst(maxRevalidatedTransactions)
	mp.mtx.RUnlock()

	validTransactions := make([]*externalapi.DomainTransaction, 0, len(transactions))
	for batch := range slices.Chunk(transactions, revalidationBatchSize) {
		validInBatch, err := mp.revalidateBatch(batch)
		if err != nil {
			return nil, err
		}
		validTransactions = append(validTransactions, validInBatch...)
	}
	return validTransactions, nil
}

func (mp *mempool) revalidateBatch(batch []*model.MempoolTransaction) ([]*externalapi.DomainTransaction, error) {
	mp.mtx.Lock()
	defer mp.mtx.Unlock()

	validTransactions := make([]*externalapi.DomainTransaction, 0, len(batch))
	for _, transaction := range batch {
		if mp.transactionsPool.highPriorityTransactions[*transaction.TransactionID()] != transaction {
			continue
		}
		isValid, err := mp.revalidateTransaction(transaction)
		if err != nil {
			return nil, err
		}
		if isValid {
			validTransactions = append(validTransactions, transaction.Transaction().Clone())
		}
	}
	return validTransactions, nil
}

// highPriorityTransactionsParentsFirst returns the high-priority transactions, each after the high-priority
// transactions it spends from. It takes no further transaction once it has limit of them, so it returns more only
// by the parents of the last one. Iterating over the map starts at a random place, which varies the choice. The
// caller must hold the mempool lock.
func (mp *mempool) highPriorityTransactionsParentsFirst(limit int) []*model.MempoolTransaction {
	highPriorityTransactions := mp.transactionsPool.highPriorityTransactions
	size := min(limit, len(highPriorityTransactions))
	ordered := make([]*model.MempoolTransaction, 0, size)
	expanded := make(map[externalapi.DomainTransactionID]struct{}, size)
	added := make(map[externalapi.DomainTransactionID]struct{}, size)

	var stack []*model.MempoolTransaction
	for _, transaction := range highPriorityTransactions {
		if len(ordered) >= limit {
			break
		}
		stack = append(stack, transaction)
		for len(stack) > 0 {
			current := stack[len(stack)-1]
			currentID := *current.TransactionID()
			if _, ok := expanded[currentID]; !ok {
				// Come back to it once its parents, now on top of it, are done.
				expanded[currentID] = struct{}{}
				for _, input := range current.Transaction().Inputs {
					parent, ok := highPriorityTransactions[input.PreviousOutpoint.TransactionID]
					if !ok {
						continue
					}
					if _, ok := expanded[input.PreviousOutpoint.TransactionID]; !ok {
						stack = append(stack, parent)
					}
				}
				continue
			}
			stack = stack[:len(stack)-1]
			if _, ok := added[currentID]; !ok {
				added[currentID] = struct{}{}
				ordered = append(ordered, current)
			}
		}
	}
	return ordered
}

func (mp *mempool) revalidateTransaction(transaction *model.MempoolTransaction) (isValid bool, err error) {
	clearInputs(transaction)

	_, missingParents, err := mp.fillInputsAndGetMissingParents(transaction.Transaction())
	if err != nil {
		if !errors.As(err, &RuleError{}) {
			return false, err
		}
		// Consensus now rejects a transaction it accepted earlier - its lock time or sequence lock no
		// longer holds, or a reorg made a spent coinbase immature. That is a verdict on this one
		// transaction, not a failure of revalidation. Returning it used to abort the whole pass and
		// leave the transaction in the pool with the inputs clearInputs had just emptied, where block
		// template building dereferences them; and the error failed the new-block handling that
		// triggered revalidation, again every rebroadcast interval.
		log.Warnf("Removing locally submitted transaction %s from the mempool: it is no longer valid "+
			"against this node's UTXO set: %s", transaction.TransactionID(), err)
		err := mp.removeTransaction(transaction.TransactionID(), false)
		if err != nil {
			return false, err
		}
		return false, nil
	}
	if len(missingParents) > 0 {
		// Warn, not debug. These are high-priority transactions, which on this node means locally
		// submitted ones - somebody's wallet sent this and got an id back. Dropping it here makes it
		// vanish from every RPC answer, including on the node that accepted it seconds earlier, and
		// the submitter is never told. Days were spent treating that disappearance as a propagation
		// failure, because at the default log level there was nothing to read.
		//
		// The missing outpoints are named because they are the whole diagnosis: a transaction whose
		// inputs cannot be found is not a bad transaction, it is a node that does not hold coins the
		// transaction's author could see. Volume is not a concern - these are local submissions.
		log.Warnf("Removing locally submitted transaction %s from the mempool: %d of its inputs "+
			"cannot be found in this node's UTXO set (%s). The transaction was accepted earlier and "+
			"will now report as not-found",
			transaction.TransactionID(), len(missingParents), formatOutpoints(missingParents))
		err := mp.removeTransaction(transaction.TransactionID(), false)
		if err != nil {
			return false, err
		}
		return false, nil
	}

	return true, nil
}

func clearInputs(transaction *model.MempoolTransaction) {
	for _, input := range transaction.Transaction().Inputs {
		input.UTXOEntry = nil
	}
}

// formatOutpoints renders at most a handful of outpoints for a log line, so a transaction with a
// hundred inputs - a compounding transaction, say - names enough of them to be traced without
// filling the log with one line's worth of hashes.
func formatOutpoints(outpoints []*externalapi.DomainOutpoint) string {
	const maxListed = 4

	listed := outpoints
	suffix := ""
	if len(listed) > maxListed {
		listed = listed[:maxListed]
		suffix = fmt.Sprintf(" and %d more", len(outpoints)-maxListed)
	}

	parts := make([]string, 0, len(listed))
	for _, outpoint := range listed {
		parts = append(parts, fmt.Sprintf("%s:%d", outpoint.TransactionID, outpoint.Index))
	}
	return strings.Join(parts, ", ") + suffix
}
