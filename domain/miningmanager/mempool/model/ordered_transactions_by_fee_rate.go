package model

import (
	"cmp"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/RaduBerinde/btreemap"
	"github.com/pkg/errors"
)

// feeRateKey orders transactions by fee rate, ties broken by transaction ID, both ascending.
type feeRateKey struct {
	feeRate       float64
	transactionID externalapi.DomainTransactionID
}

func compareFeeRateKeys(a, b feeRateKey) int {
	if c := cmp.Compare(a.feeRate, b.feeRate); c != 0 {
		return c
	}
	if a.transactionID.Equal(&b.transactionID) {
		return 0
	}
	if a.transactionID.Less(&b.transactionID) {
		return -1
	}
	return 1
}

// feeRateTreeDegree is the B-tree's minimum degree: nodes hold up to 2*degree-1 entries.
const feeRateTreeDegree = 32

// TransactionsOrderedByFeeRate represents a set of MempoolTransactions ordered by their fee / mass rate.
//
// It used to be a sorted slice, so every insertion and removal shifted the half of the slice after the
// position, under the mempool lock: 2.5 us with 10,000 transactions pooled, 15 us with 100,000, and over
// a millisecond with 1,000,000 - the default pool limit - for every admission and every transaction a
// block took out of the pool. A B-tree keeps both logarithmic.
//
// Each transaction's key is remembered from when it was pushed, so removing it does not depend on its
// fee and mass still giving the same rate. The slice located a transaction for removal by recomputing
// its rate, and a transaction whose fee field was repopulated in between was not found.
type TransactionsOrderedByFeeRate struct {
	mu   sync.RWMutex
	tree *btreemap.BTreeMap[feeRateKey, *MempoolTransaction]
	keys map[externalapi.DomainTransactionID]feeRateKey
}

func (tobf *TransactionsOrderedByFeeRate) init() {
	if tobf.tree == nil {
		tobf.tree = btreemap.New[feeRateKey, *MempoolTransaction](feeRateTreeDegree, compareFeeRateKeys)
		tobf.keys = make(map[externalapi.DomainTransactionID]feeRateKey)
	}
}

// Len returns the number of transactions in the set.
func (tobf *TransactionsOrderedByFeeRate) Len() int {
	return len(tobf.keys)
}

// Push inserts a transaction into the set. The transaction must have its fee and mass populated.
func (tobf *TransactionsOrderedByFeeRate) Push(transaction *MempoolTransaction) error {
	fee := transaction.Transaction().LoadFee()
	mass := transaction.Transaction().LoadMass()
	if fee == 0 || mass == 0 {
		return errors.Errorf("TransactionsOrderedByFeeRate expects a transaction with " +
			"populated fee and mass")
	}
	tobf.mu.Lock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "ordered_transactions_by_fee_rate.Push.tobf.mu.Lock")
	defer _lockTiming1()
	defer tobf.mu.Unlock()
	tobf.init()

	transactionID := *transaction.TransactionID()
	if oldKey, ok := tobf.keys[transactionID]; ok {
		tobf.tree.Delete(oldKey)
	}
	key := feeRateKey{feeRate: float64(fee) / float64(mass), transactionID: transactionID}
	tobf.tree.ReplaceOrInsert(key, transaction)
	tobf.keys[transactionID] = key
	return nil
}

// ErrTransactionNotFound  is returned bt tobf.TransactionsOrderedByFeeRate
var ErrTransactionNotFound = errors.New("Couldn't find transaction in mp.orderedTransactionsByFeeRate")

// Remove removes the given transaction from the set.
// Returns an error if transaction does not exist in the set.
func (tobf *TransactionsOrderedByFeeRate) Remove(transaction *MempoolTransaction) error {
	tobf.mu.Lock()
	_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "ordered_transactions_by_fee_rate.Remove.tobf.mu.Lock")
	defer _lockTiming2()
	defer tobf.mu.Unlock()
	transactionID := *transaction.TransactionID()
	key, ok := tobf.keys[transactionID]
	if !ok {
		return errors.Wrapf(ErrTransactionNotFound,
			"Couldn't find %s in mp.orderedTransactionsByFeeRate", transaction.TransactionID())
	}
	tobf.tree.Delete(key)
	delete(tobf.keys, transactionID)
	return nil
}

// LowestFeeRate returns up to count transactions for which include returns true, lowest fee rate
// first.
func (tobf *TransactionsOrderedByFeeRate) LowestFeeRate(count int,
	include func(*MempoolTransaction) bool,
) []*MempoolTransaction {
	tobf.mu.RLock()
	_lockTiming3 := logger.LogAndMeasureExecutionTime(log, "ordered_transactions_by_fee_rate.LowestFeeRate.tobf.mu.RLock")
	defer _lockTiming3()
	defer tobf.mu.RUnlock()
	if count <= 0 || tobf.tree == nil {
		return nil
	}
	result := make([]*MempoolTransaction, 0, min(count, tobf.Len()))
	for _, transaction := range tobf.tree.Ascend(btreemap.Min[feeRateKey](), btreemap.Max[feeRateKey]()) {
		if !include(transaction) {
			continue
		}
		result = append(result, transaction)
		if len(result) == count {
			break
		}
	}
	return result
}
