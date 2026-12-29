package mempool

import (
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionhelper"
	"github.com/pkg/errors"

	"github.com/QuantumDAG/QDAG/v2/domain/consensusreference"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	miningmanagermodel "github.com/QuantumDAG/QDAG/v2/domain/miningmanager/model"
)

type mempool struct {
	mtx sync.RWMutex

	config             *Config
	consensusReference consensusreference.ConsensusReference

	mempoolUTXOSet        *mempoolUTXOSet
	transactionsPool      *transactionsPool
	orphansPool           *orphansPool
	compoundTxRateLimiter *compoundTxRateLimiter
	walletFreezingManager *walletFreezingManager

	// newBlockGeneration counts handleNewBlockTransactions calls. It is written under the write lock
	// and read under either lock.
	newBlockGeneration uint64
}

// New constructs a new mempool
func New(config *Config, consensusReference consensusreference.ConsensusReference) miningmanagermodel.Mempool {
	mp := &mempool{
		config:             config,
		consensusReference: consensusReference,
	}

	mp.mempoolUTXOSet = newMempoolUTXOSet(mp)
	mp.transactionsPool = newTransactionsPool(mp)
	mp.orphansPool = newOrphansPool(mp)
	mp.compoundTxRateLimiter = newCompoundTxRateLimiter(config)
	mp.walletFreezingManager = newWalletFreezingManager(config)

	return mp
}

func (mp *mempool) ValidateAndInsertTransaction(transaction *externalapi.DomainTransaction, isHighPriority bool,
	allowOrphan bool, isLocalSubmission bool,
) (acceptedTransactions []*externalapi.DomainTransaction, err error) {
	// The expensive part of admission - consensus validation, signatures above all - runs before the
	// write lock is taken, so transactions from many peers and RPC clients are verified in parallel.
	consensusValidation, err := mp.validateBeforeLocking(transaction)
	if err != nil {
		return nil, err
	}

	return mp.insertValidatedTransaction(transaction, isHighPriority, allowOrphan, isLocalSubmission, consensusValidation)
}

func (mp *mempool) ValidateAndInsertTransactionReplacement(transaction *externalapi.DomainTransaction, isHighPriority bool) (
	acceptedTransactions []*externalapi.DomainTransaction, replacedTransaction *externalapi.DomainTransaction, err error,
) {
	mp.mtx.Lock()
	defer mp.mtx.Unlock()

	return mp.validateAndInsertTransactionReplacement(transaction, isHighPriority)
}

func (mp *mempool) GetTransaction(transactionID *externalapi.DomainTransactionID,
	includeTransactionPool bool,
	includeOrphanPool bool) (
	transaction *externalapi.DomainTransaction,
	isOrphan bool,
	found bool,
) {
	mp.mtx.RLock()
	defer mp.mtx.RUnlock()

	var transactionfound bool
	isOrphan = false

	if includeTransactionPool {
		transaction, transactionfound = mp.transactionsPool.getTransaction(transactionID, true)
		isOrphan = false
	}
	if !transactionfound && includeOrphanPool {
		transaction, transactionfound = mp.orphansPool.getOrphanTransaction(transactionID, true)
		isOrphan = true
	}

	return transaction, isOrphan, transactionfound
}

func (mp *mempool) GetTransactionNoClone(transactionID *externalapi.DomainTransactionID,
	includeTransactionPool bool,
	includeOrphanPool bool) (
	transaction *externalapi.DomainTransaction,
	isOrphan bool,
	found bool,
) {
	mp.mtx.RLock()
	defer mp.mtx.RUnlock()

	var transactionfound bool
	isOrphan = false

	if includeTransactionPool {
		transaction, transactionfound = mp.transactionsPool.getTransaction(transactionID, false)
		isOrphan = false
	}
	if !transactionfound && includeOrphanPool {
		transaction, transactionfound = mp.orphansPool.getOrphanTransaction(transactionID, false)
		isOrphan = true
	}

	return transaction, isOrphan, transactionfound
}

func (mp *mempool) AllTransactions(includeTransactionPool bool, includeOrphanPool bool) (
	transactionPoolTransactions []*externalapi.DomainTransaction,
	orphanPoolTransactions []*externalapi.DomainTransaction,
) {
	mp.mtx.RLock()
	defer mp.mtx.RUnlock()

	if includeTransactionPool {
		transactionPoolTransactions = mp.transactionsPool.getAllTransactions(true)
	}

	if includeOrphanPool {
		orphanPoolTransactions = mp.orphansPool.getAllOrphanTransactions(true)
	}

	return transactionPoolTransactions, orphanPoolTransactions
}

func (mp *mempool) AllTransactionsNoClone(includeTransactionPool bool, includeOrphanPool bool) (
	transactionPoolTransactions []*externalapi.DomainTransaction,
	orphanPoolTransactions []*externalapi.DomainTransaction,
) {
	mp.mtx.RLock()
	defer mp.mtx.RUnlock()

	if includeTransactionPool {
		transactionPoolTransactions = mp.transactionsPool.getAllTransactions(false)
	}

	if includeOrphanPool {
		orphanPoolTransactions = mp.orphansPool.getAllOrphanTransactions(false)
	}

	return transactionPoolTransactions, orphanPoolTransactions
}

func (mp *mempool) TransactionCount(includeTransactionPool bool, includeOrphanPool bool) int {
	mp.mtx.RLock()
	defer mp.mtx.RUnlock()

	transactionCount := 0

	if includeOrphanPool {
		transactionCount += mp.orphansPool.orphanTransactionCount()
	}
	if includeTransactionPool {
		transactionCount += mp.transactionsPool.transactionCount()
	}

	return transactionCount
}

func (mp *mempool) HandleNewBlockTransactions(transactions []*externalapi.DomainTransaction) (
	acceptedOrphans []*externalapi.DomainTransaction, err error,
) {
	// Hash the transaction IDs, which each transaction then caches, before taking the lock. Under it they
	// were about a third of this update, and block templates and transaction admission wait for the lock.
	// The coinbase is skipped, as handleNewBlockTransactions skips it.
	for i := transactionhelper.CoinbaseTransactionIndex + 1; i < len(transactions); i++ {
		consensushashing.TransactionID(transactions[i])
	}

	mp.mtx.Lock()
	defer mp.mtx.Unlock()

	return mp.handleNewBlockTransactions(transactions)
}

// BlockTransactions returns clones of transactions for a block template of at most maxMass. They are drawn at
// random from the ready transactions - those with no parent in the pool - preferring high fee rates, except
// that one creating unpaid extra outputs is left out, which admission already refuses (see
// isUnpaidExtraOutputSpam). Only the drawn transactions are cloned, and the rest of the pool is not visited
// (see blockCandidates).
func (mp *mempool) BlockTransactions(maxMass uint64) ([]*externalapi.DomainTransaction, error) {
	mp.mtx.RLock()
	defer mp.mtx.RUnlock()

	return mp.transactionsPool.blockTransactions(maxMass)
}

func (mp *mempool) RevalidateHighPriorityTransactions() (validTransactions []*externalapi.DomainTransaction, err error) {
	return mp.revalidateHighPriorityTransactions()
}

func (mp *mempool) RemoveInvalidTransactions(err *ruleerrors.ErrInvalidTransactionsInNewBlock) error {
	mp.mtx.Lock()
	defer mp.mtx.Unlock()

	for _, tx := range err.InvalidTransactions {
		removeRedeemers := !errors.As(tx.Error, &ruleerrors.ErrMissingTxOut{})
		err := mp.removeTransaction(consensushashing.TransactionID(tx.Transaction), removeRedeemers)
		if err != nil {
			return err
		}
	}

	return nil
}

func (mp *mempool) RemoveTransaction(transactionID *externalapi.DomainTransactionID, removeRedeemers bool) error {
	mp.mtx.Lock()
	defer mp.mtx.Unlock()

	return mp.removeTransaction(transactionID, removeRedeemers)
}

// FreezeWallet adds an address to the frozen wallets list
func (mp *mempool) FreezeWallet(address string) error {
	mp.mtx.Lock()
	defer mp.mtx.Unlock()

	mp.walletFreezingManager.freezeWallet(address)
	log.Infof("Wallet address %s has been frozen", address)
	return nil
}

// UnfreezeWallet removes an address from the frozen wallets list
func (mp *mempool) UnfreezeWallet(address string) error {
	mp.mtx.Lock()
	defer mp.mtx.Unlock()

	mp.walletFreezingManager.unfreezeWallet(address)
	log.Infof("Wallet address %s has been unfrozen", address)
	return nil
}

// IsFrozen checks if a specific address is frozen
func (mp *mempool) IsFrozen(address string) bool {
	mp.mtx.RLock()
	defer mp.mtx.RUnlock()

	return mp.walletFreezingManager.isFrozen(address)
}

// GetFrozenWallets returns a list of all frozen wallet addresses
func (mp *mempool) GetFrozenWallets() []string {
	mp.mtx.RLock()
	defer mp.mtx.RUnlock()

	return mp.walletFreezingManager.getFrozenWallets()
}
