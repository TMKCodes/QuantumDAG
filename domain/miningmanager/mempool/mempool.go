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

	mp.mtx.Lock()
	defer mp.mtx.Unlock()

	return mp.validateAndInsertTransaction(transaction, isHighPriority, allowOrphan, isLocalSubmission, consensusValidation)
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

// BlockCandidates describes every transaction that may go into a block template: each ready
// transaction - one with no parent in the pool - except one that creates unpaid extra outputs, which
// admission already refuses (see isUnpaidExtraOutputSpam).
//
// It returns descriptions rather than the transactions. Template building used to receive a deep
// clone of every ready transaction, signature scripts and all, built under the mempool lock on every
// template build: with 10,000 one-input ML-DSA-44 transactions pooled, 45 MB and 22 ms each time, at
// several builds a second, while a block holds a few hundred of them. Selection needs only these
// fields; TransactionsForBlockTemplate clones the ones it picks.
//
// The extra-output rule used to be far stricter here than at admission. Any transaction with three or
// more outputs that did not pay 1 QDAG per output beyond its input count went into a "spam" lane that
// put at most one of them in each template, oldest coin first - so every miner offered the same one,
// and the network took one per merge. Admission accepts up to maxFreeExtraOutputs extra outputs at the
// plain mass fee, so a rothschild run on testnet left 12,206 coin splits in the pool, draining at about
// one per block after the run stopped.
func (mp *mempool) BlockCandidates() []miningmanagermodel.BlockCandidate {
	mp.mtx.RLock()
	defer mp.mtx.RUnlock()

	candidates := make([]miningmanagermodel.BlockCandidate, 0, len(mp.transactionsPool.allTransactions))
	for _, mempoolTransaction := range mp.transactionsPool.allTransactions {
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

// TransactionsForBlockTemplate returns clones of the given transactions, in the given order, for a
// block template. A transaction that has left the pool since BlockCandidates described it, or that
// has gained a parent in the pool, is left out.
func (mp *mempool) TransactionsForBlockTemplate(transactionIDs []externalapi.DomainTransactionID) []*externalapi.DomainTransaction {
	mp.mtx.RLock()
	defer mp.mtx.RUnlock()

	transactions := make([]*externalapi.DomainTransaction, 0, len(transactionIDs))
	for i := range transactionIDs {
		mempoolTransaction, ok := mp.transactionsPool.allTransactions[transactionIDs[i]]
		if !ok || len(mempoolTransaction.ParentTransactionsInPool()) > 0 {
			continue
		}
		// The clone leaves the mempool: consensus sets and restores its inputs' UTXO entries while
		// validating the template, and the template keeps it.
		transactions = append(transactions, mempoolTransaction.Transaction().Clone())
	}
	return transactions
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
