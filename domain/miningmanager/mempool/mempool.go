package mempool

import (
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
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
	mp.mtx.Lock()
	defer mp.mtx.Unlock()

	return mp.validateAndInsertTransaction(transaction, isHighPriority, allowOrphan, isLocalSubmission)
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

func (mp *mempool) GetTransactionsByAddresses(includeTransactionPool bool, includeOrphanPool bool) (
	sendingInTransactionPool map[string][]*externalapi.DomainTransaction,
	receivingInTransactionPool map[string][]*externalapi.DomainTransaction,
	sendingInOrphanPool map[string][]*externalapi.DomainTransaction,
	receivingInOrphanPool map[string][]*externalapi.DomainTransaction,
	err error,
) {
	mp.mtx.RLock()
	defer mp.mtx.RUnlock()

	if includeTransactionPool {
		sendingInTransactionPool, receivingInTransactionPool, err = mp.transactionsPool.getTransactionsByAddresses(true)
		if err != nil {
			return nil, nil, nil, nil, err
		}
	}

	if includeOrphanPool {
		sendingInOrphanPool, receivingInOrphanPool, err = mp.orphansPool.getOrphanTransactionsByAddresses(true)
		if err != nil {
			return nil, nil, nil, nil, err
		}
	}

	return sendingInTransactionPool, receivingInTransactionPool, sendingInOrphanPool, receivingInOrphanPool, nil
}

func (mp *mempool) GetTransactionsByAddressesNoClone(includeTransactionPool bool, includeOrphanPool bool) (
	sendingInTransactionPool map[string][]*externalapi.DomainTransaction,
	receivingInTransactionPool map[string][]*externalapi.DomainTransaction,
	sendingInOrphanPool map[string][]*externalapi.DomainTransaction,
	receivingInOrphanPool map[string][]*externalapi.DomainTransaction,
	err error,
) {
	mp.mtx.RLock()
	defer mp.mtx.RUnlock()

	if includeTransactionPool {
		sendingInTransactionPool, receivingInTransactionPool, err = mp.transactionsPool.getTransactionsByAddresses(false)
		if err != nil {
			return nil, nil, nil, nil, err
		}
	}

	if includeOrphanPool {
		sendingInOrphanPool, receivingInOrphanPool, err = mp.orphansPool.getOrphanTransactionsByAddresses(false)
		if err != nil {
			return nil, nil, nil, nil, err
		}
	}

	return sendingInTransactionPool, receivingInTransactionPool, sendingInOrphanPool, receivingInOrphanPool, nil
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
	mp.mtx.Lock()
	defer mp.mtx.Unlock()

	return mp.handleNewBlockTransactions(transactions)
}

func (mp *mempool) BlockCandidateTransactions() []*externalapi.DomainTransaction {
	mp.mtx.RLock()
	defer mp.mtx.RUnlock()

	// Every ready transaction is a candidate except one that creates unpaid extra outputs, which
	// admission already refuses: see isUnpaidExtraOutputSpam. This used to hold back far more. Any
	// transaction with three or more outputs that did not pay 1 QDAG per output beyond its input count
	// went into a "spam" lane that put at most one of them in each block template, oldest coin first -
	// so every miner offered the same one, and the network as a whole took one per merge. Admission
	// accepts up to maxFreeExtraOutputs extra outputs at the plain mass fee, so an ordinary split (one
	// coin into three) or a payment to two recipients with change entered every mempool and then waited
	// there, one per block: a rothschild run on testnet left 12,206 such splits in the pool, draining at
	// about one per block after the run stopped.
	readyTxs := mp.transactionsPool.allReadyTransactions()
	candidateTxs := make([]*externalapi.DomainTransaction, 0, len(readyTxs))
	for _, transaction := range readyTxs {
		if isUnpaidExtraOutputSpam(transaction) {
			log.Debugf("Filtered spam tx %s", consensushashing.TransactionID(transaction))
			continue
		}
		candidateTxs = append(candidateTxs, transaction)
	}

	return candidateTxs
}

func (mp *mempool) RevalidateHighPriorityTransactions() (validTransactions []*externalapi.DomainTransaction, err error) {
	mp.mtx.Lock()
	defer mp.mtx.Unlock()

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
