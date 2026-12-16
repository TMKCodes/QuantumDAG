package mempool

import (
	"sync"
	"time"

	"github.com/pkg/errors"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/mempool/model"
	miningmanagermodel "github.com/QuantumDAG/QDAG/v2/domain/miningmanager/model"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
)

type transactionsPool struct {
	rwMutex                       sync.RWMutex
	mempool                       *mempool
	allTransactions               model.IDToTransactionMap
	highPriorityTransactions      model.IDToTransactionMap
	chainedTransactionsByParentID model.IDToTransactionsSliceMap
	transactionsOrderedByFeeRate  model.TransactionsOrderedByFeeRate
	lastExpireScanDAAScore        uint64
	lastExpireScanTime            time.Time
}

func newTransactionsPool(mp *mempool) *transactionsPool {
	return &transactionsPool{
		mempool:                       mp,
		allTransactions:               model.IDToTransactionMap{},
		highPriorityTransactions:      model.IDToTransactionMap{},
		chainedTransactionsByParentID: model.IDToTransactionsSliceMap{},
		transactionsOrderedByFeeRate:  model.TransactionsOrderedByFeeRate{},
		lastExpireScanDAAScore:        0,
		lastExpireScanTime:            time.Now(),
	}
}

func (tp *transactionsPool) addTransaction(transaction *externalapi.DomainTransaction,
	parentTransactionsInPool model.IDToTransactionMap, isHighPriority bool,
) (*model.MempoolTransaction, error) {
	virtualDAAScore, err := tp.mempool.consensusReference.Consensus().GetVirtualDAAScore()
	if err != nil {
		return nil, err
	}
	return tp.addTransactionAt(transaction, parentTransactionsInPool, isHighPriority, virtualDAAScore)
}

// addTransactionAt is addTransaction with the virtual DAA score the transaction is recorded as added at
// supplied by the caller.
func (tp *transactionsPool) addTransactionAt(transaction *externalapi.DomainTransaction,
	parentTransactionsInPool model.IDToTransactionMap, isHighPriority bool, virtualDAAScore uint64,
) (*model.MempoolTransaction, error) {
	mempoolTransaction := model.NewMempoolTransaction(
		transaction, parentTransactionsInPool, isHighPriority, virtualDAAScore)

	err := tp.addMempoolTransaction(mempoolTransaction)
	if err != nil {
		return nil, err
	}

	return mempoolTransaction, nil
}

func (tp *transactionsPool) addMempoolTransaction(transaction *model.MempoolTransaction) error {
	tp.rwMutex.Lock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.addMempoolTransaction.tp.rwMutex.Lock")
	defer _lockTiming1()
	defer tp.rwMutex.Unlock()

	tp.allTransactions[*transaction.TransactionID()] = transaction

	for _, parentTransactionInPool := range transaction.ParentTransactionsInPool() {
		parentTransactionID := *parentTransactionInPool.TransactionID()
		if tp.chainedTransactionsByParentID[parentTransactionID] == nil {
			tp.chainedTransactionsByParentID[parentTransactionID] = []*model.MempoolTransaction{}
		}
		tp.chainedTransactionsByParentID[parentTransactionID] = append(tp.chainedTransactionsByParentID[parentTransactionID], transaction)
	}

	tp.mempool.mempoolUTXOSet.addTransaction(transaction)

	err := tp.transactionsOrderedByFeeRate.Push(transaction)
	if err != nil {
		return err
	}

	if transaction.IsHighPriority() {
		tp.highPriorityTransactions[*transaction.TransactionID()] = transaction
	}

	return nil
}

func (tp *transactionsPool) hasTransaction(transactionID *externalapi.DomainTransactionID) bool {
	tp.rwMutex.RLock()
	_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.hasTransaction.tp.rwMutex.RLock")
	defer _lockTiming2()
	defer tp.rwMutex.RUnlock()

	_, ok := tp.allTransactions[*transactionID]
	return ok
}

func (tp *transactionsPool) blockCandidates() []miningmanagermodel.BlockCandidate {
	tp.rwMutex.RLock()
	_lockTiming3 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.blockCandidates.tp.rwMutex.RLock")
	defer _lockTiming3()
	defer tp.rwMutex.RUnlock()

	candidates := make([]miningmanagermodel.BlockCandidate, 0, len(tp.allTransactions))
	for _, mempoolTransaction := range tp.allTransactions {
		if len(mempoolTransaction.ParentTransactionsInPool()) > 0 {
			continue
		}
		transaction := mempoolTransaction.Transaction()
		if isUnpaidExtraOutputSpam(transaction) {
			log.Debugf("Filtered spam tx %s", mempoolTransaction.TransactionID())
			continue
		}
		candidates = append(candidates, miningmanagermodel.BlockCandidate{
			TransactionID: *mempoolTransaction.TransactionID(),
			Fee:           transaction.LoadFee(),
			Mass:          transaction.LoadMass(),
			SubnetworkID:  transaction.SubnetworkID,
			Gas:           transaction.Gas,
		})
	}
	return candidates
}

func (tp *transactionsPool) transactionsForBlockTemplate(transactionIDs []externalapi.DomainTransactionID) []*externalapi.DomainTransaction {
	tp.rwMutex.RLock()
	_lockTiming4 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.transactionsForBlockTemplate.tp.rwMutex.RLock")
	defer _lockTiming4()
	defer tp.rwMutex.RUnlock()

	transactions := make([]*externalapi.DomainTransaction, 0, len(transactionIDs))
	for i := range transactionIDs {
		mempoolTransaction, ok := tp.allTransactions[transactionIDs[i]]
		if !ok || len(mempoolTransaction.ParentTransactionsInPool()) > 0 {
			continue
		}
		// The clone leaves the mempool: consensus sets and restores its inputs' UTXO entries while
		// validating the template, and the template keeps it.
		transactions = append(transactions, mempoolTransaction.Transaction().Clone())
	}
	return transactions
}

// removeFromChainedList removes the child transaction from the parent's chainedTransactionsByParentID slice.
// It cleans up empty parent entries. Caller must hold tp.rwMutex.Lock().
func (tp *transactionsPool) removeFromChainedList(parentID externalapi.DomainTransactionID, child *model.MempoolTransaction) {
	children, ok := tp.chainedTransactionsByParentID[parentID]
	if !ok {
		return
	}

	for i, c := range children {
		if c == child {
			// Remove by swapping with last element + truncate (order doesn't matter for this map)
			lastIdx := len(children) - 1
			children[i] = children[lastIdx]
			tp.chainedTransactionsByParentID[parentID] = children[:lastIdx]

			if len(tp.chainedTransactionsByParentID[parentID]) == 0 {
				delete(tp.chainedTransactionsByParentID, parentID)
			}
			return
		}
	}
}

func (tp *transactionsPool) removeTransaction(transaction *model.MempoolTransaction) error {
	tp.rwMutex.Lock()
	_lockTiming5 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.removeTransaction.tp.rwMutex.Lock")
	defer _lockTiming5()
	defer tp.rwMutex.Unlock()

	// Clean up this transaction's pointer from all of its parents' chained lists.
	// This fixes the memory leak where removed children stayed referenced forever.
	for _, parent := range transaction.ParentTransactionsInPool() {
		parentID := *parent.TransactionID()
		tp.removeFromChainedList(parentID, transaction)
	}

	delete(tp.allTransactions, *transaction.TransactionID())

	err := tp.transactionsOrderedByFeeRate.Remove(transaction)
	if err != nil {
		if errors.Is(err, model.ErrTransactionNotFound) {
			log.Debugf("Transaction %s not found in tp.transactionsOrderedByFeeRate. This should never happen but sometime does",
				transaction.TransactionID())
		} else {
			return err
		}
	}

	delete(tp.highPriorityTransactions, *transaction.TransactionID())

	// This removes the entry for *this* transaction acting as a parent (its own children list).
	delete(tp.chainedTransactionsByParentID, *transaction.TransactionID())

	return nil
}

func (tp *transactionsPool) shouldRunExpireScan(virtualDAAScore uint64) bool {
	tp.rwMutex.RLock()
	_lockTiming6 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.shouldRunExpireScan.tp.rwMutex.RLock")
	defer _lockTiming6()
	defer tp.rwMutex.RUnlock()

	return virtualDAAScore-tp.lastExpireScanDAAScore >= tp.mempool.config.transactionExpireScanIntervalDAAScore() &&
		time.Since(tp.lastExpireScanTime).Seconds() >= float64(tp.mempool.config.TransactionExpireScanIntervalSeconds)
}

func (tp *transactionsPool) collectExpiredTransactions(virtualDAAScore uint64) []*model.MempoolTransaction {
	tp.rwMutex.RLock()
	_lockTiming7 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.collectExpiredTransactions.tp.rwMutex.RLock")
	defer _lockTiming7()
	defer tp.rwMutex.RUnlock()

	var expiredTransactions []*model.MempoolTransaction
	for _, mempoolTransaction := range tp.allTransactions {
		// Never expire high priority transactions
		if mempoolTransaction.IsHighPriority() {
			continue
		}

		// Remove all transactions whose addedAtDAAScore is older then TransactionExpireIntervalDAAScore
		daaScoreSinceAdded := virtualDAAScore - mempoolTransaction.AddedAtDAAScore()
		if daaScoreSinceAdded > tp.mempool.config.transactionExpireIntervalDAAScore() {
			log.Debugf("Removing transaction %s, because it expired. DAAScore moved by %d, expire interval: %d",
				mempoolTransaction.TransactionID(), daaScoreSinceAdded, tp.mempool.config.transactionExpireIntervalDAAScore())
			expiredTransactions = append(expiredTransactions, mempoolTransaction)
		}
	}
	return expiredTransactions
}

func (tp *transactionsPool) updateLastExpireScan(virtualDAAScore uint64) {
	tp.rwMutex.Lock()
	_lockTiming8 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.updateLastExpireScan.tp.rwMutex.Lock")
	defer _lockTiming8()
	defer tp.rwMutex.Unlock()

	tp.lastExpireScanDAAScore = virtualDAAScore
	tp.lastExpireScanTime = time.Now()
}

func (tp *transactionsPool) expireOldTransactions() error {
	virtualDAAScore, err := tp.mempool.consensusReference.Consensus().GetVirtualDAAScore()
	if err != nil {
		return err
	}

	if !tp.shouldRunExpireScan(virtualDAAScore) {
		return nil
	}

	expiredTransactions := tp.collectExpiredTransactions(virtualDAAScore)
	for _, mempoolTransaction := range expiredTransactions {
		err = tp.mempool.removeTransaction(mempoolTransaction.TransactionID(), true)
		if err != nil {
			return err
		}
	}

	// Reported per scan rather than per transaction, so the count stays readable when a stalled
	// network expires a whole mempool at once. A relayed transaction that expires was never mined,
	// and expiry takes its redeemers with it - so a chain of dependent transactions leaves together
	// and every node then answers not-found for all of them. That is worth one line at info.
	if len(expiredTransactions) > 0 {
		log.Infof("Expired %d transaction(s) from the mempool: they were not mined within %d DAA "+
			"score of being added. Dependent transactions were removed with them",
			len(expiredTransactions), tp.mempool.config.transactionExpireIntervalDAAScore())
	}

	tp.updateLastExpireScan(virtualDAAScore)
	return nil
}

func (tp *transactionsPool) getParentTransactionsInPool(
	transaction *externalapi.DomainTransaction,
) model.IDToTransactionMap {
	tp.rwMutex.RLock()
	_lockTiming9 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.getParentTransactionsInPool.tp.rwMutex.RLock")
	defer _lockTiming9()
	defer tp.rwMutex.RUnlock()

	parentsTransactionsInPool := model.IDToTransactionMap{}

	for _, input := range transaction.Inputs {
		if transaction, ok := tp.allTransactions[input.PreviousOutpoint.TransactionID]; ok {
			parentsTransactionsInPool[*transaction.TransactionID()] = transaction
		}
	}

	return parentsTransactionsInPool
}

// getRedeemers returns every in-pool descendant of transaction, each exactly once.
//
// A transaction spending outputs of two siblings is a child of both, so without the visited set it
// was reached once per path: each such diamond doubled the walk below it, making it exponential in
// chain length while holding the mempool lock, and callers removed the same transaction repeatedly.
func (tp *transactionsPool) getRedeemers(transaction *model.MempoolTransaction) []*model.MempoolTransaction {
	tp.rwMutex.RLock()
	_lockTiming10 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.getRedeemers.tp.rwMutex.RLock")
	defer _lockTiming10()
	defer tp.rwMutex.RUnlock()

	stack := []*model.MempoolTransaction{transaction}
	redeemers := []*model.MempoolTransaction{}
	visited := map[externalapi.DomainTransactionID]struct{}{*transaction.TransactionID(): {}}
	for len(stack) > 0 {
		var current *model.MempoolTransaction
		last := len(stack) - 1
		current, stack = stack[last], stack[:last]

		for _, redeemerTransaction := range tp.chainedTransactionsByParentID[*current.TransactionID()] {
			redeemerID := *redeemerTransaction.TransactionID()
			if _, ok := visited[redeemerID]; ok {
				continue
			}
			visited[redeemerID] = struct{}{}
			stack = append(stack, redeemerTransaction)
			redeemers = append(redeemers, redeemerTransaction)
		}
	}
	return redeemers
}

// getDirectRedeemers returns only children that directly depend on transaction.
func (tp *transactionsPool) getDirectRedeemers(transaction *model.MempoolTransaction) []*model.MempoolTransaction {
	tp.rwMutex.RLock()
	_lockTiming11 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.getDirectRedeemers.tp.rwMutex.RLock")
	defer _lockTiming11()
	defer tp.rwMutex.RUnlock()

	children := tp.chainedTransactionsByParentID[*transaction.TransactionID()]
	return append([]*model.MempoolTransaction(nil), children...)
}

func (tp *transactionsPool) nextEvictionCandidate(maximum uint64) (*model.MempoolTransaction, bool, int) {
	tp.rwMutex.RLock()
	_lockTiming12 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.nextEvictionCandidate.tp.rwMutex.RLock")
	defer _lockTiming12()
	defer tp.rwMutex.RUnlock()

	count := len(tp.allTransactions)
	if uint64(count) <= maximum {
		return nil, false, count
	}
	excess := uint64(count) - maximum
	candidates := tp.transactionsOrderedByFeeRate.LowestFeeRate(int(min(excess, uint64(count))),
		func(transaction *model.MempoolTransaction) bool { return !transaction.IsHighPriority() })

	for _, transactionToRemove := range candidates {
		if _, ok := tp.allTransactions[*transactionToRemove.TransactionID()]; ok {
			return transactionToRemove, true, count
		}
	}
	return nil, false, count
}

// limitTransactionCount evicts the lowest-fee-rate transactions that are not high priority, with their
// redeemers, until the pool holds at most MaximumTransactionCount transactions.
//
// The candidates are collected in one ascending pass: as many as there are transactions too many.
// That is always enough. Each candidate is gone once the loop has passed it - evicted itself, or
// earlier as the redeemer of another candidate - so at least that many transactions leave.
func (tp *transactionsPool) limitTransactionCount() error {
	maximum := tp.mempool.config.MaximumTransactionCount
	for {
		transactionToRemove, ok, count := tp.nextEvictionCandidate(maximum)
		if !ok {
			if uint64(count) > maximum {
				log.Warnf("Number of high-priority transactions in mempool (%d) is higher than maximum allowed (%d)",
					count, maximum)
			}
			return nil
		}

		log.Debugf("Removing transaction %s, because mempoolTransaction count (%d) exceeded the limit (%d)",
			transactionToRemove.TransactionID(), count, maximum)
		err := tp.mempool.removeTransaction(transactionToRemove.TransactionID(), true)
		if err != nil {
			return err
		}
	}
}

func (tp *transactionsPool) getTransaction(transactionID *externalapi.DomainTransactionID, clone bool) (*externalapi.DomainTransaction, bool) {
	tp.rwMutex.RLock()
	_lockTiming13 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.getTransaction.tp.rwMutex.RLock")
	defer _lockTiming13()
	defer tp.rwMutex.RUnlock()

	if mempoolTransaction, ok := tp.allTransactions[*transactionID]; ok {
		if clone {
			return mempoolTransaction.Transaction().Clone(), true // this pointer leaves the mempool, hence we clone.
		}
		return mempoolTransaction.Transaction(), true
	}
	return nil, false
}

func (tp *transactionsPool) getAllTransactions(clone bool) []*externalapi.DomainTransaction {
	tp.rwMutex.RLock()
	_lockTiming14 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.getAllTransactions.tp.rwMutex.RLock")
	defer _lockTiming14()
	defer tp.rwMutex.RUnlock()

	allTransactions := make([]*externalapi.DomainTransaction, len(tp.allTransactions))
	i := 0
	for _, mempoolTransaction := range tp.allTransactions {
		allTransactions[i] = mempoolTransaction.Transaction()
		if clone {
			allTransactions[i] = allTransactions[i].Clone() // this pointer leaves the mempool, hence we clone.
		}
		i++
	}
	return allTransactions
}

func (tp *transactionsPool) transactionCount() int {
	tp.rwMutex.RLock()
	_lockTiming15 := logger.LogAndMeasureExecutionTime(log, "transactions_pool.transactionCount.tp.rwMutex.RLock")
	defer _lockTiming15()
	defer tp.rwMutex.RUnlock()

	return len(tp.allTransactions)
}
