package miningmanager

import (
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensusreference"
	miningmanagermodel "github.com/QuantumDAG/QDAG/v2/domain/miningmanager/model"
)

// MiningManager creates block templates for mining as well as maintaining
// known transactions that have no yet been added to any block
type MiningManager interface {
	GetBlockTemplate(coinbaseData *externalapi.DomainCoinbaseData) (block *externalapi.DomainBlock, isNearlySynced bool, err error)
	ClearBlockTemplate()
	GetBlockTemplateBuilder() miningmanagermodel.BlockTemplateBuilder
	GetTransaction(transactionID *externalapi.DomainTransactionID, includeTransactionPool bool, includeOrphanPool bool) (
		transactionPoolTransaction *externalapi.DomainTransaction,
		isOrphan bool,
		found bool)
	GetTransactionNoClone(transactionID *externalapi.DomainTransactionID, includeTransactionPool bool, includeOrphanPool bool) (
		transactionPoolTransaction *externalapi.DomainTransaction,
		isOrphan bool,
		found bool)
	GetTransactionsByScriptPublicKeys(scriptPublicKeys []*externalapi.ScriptPublicKey,
		includeTransactionPool bool, includeOrphanPool bool) (
		inTransactionPool []miningmanagermodel.TransactionsByScriptPublicKey,
		inOrphanPool []miningmanagermodel.TransactionsByScriptPublicKey,
		err error)
	AllTransactions(includeTransactionPool bool, includeOrphanPool bool) (
		transactionPoolTransactions []*externalapi.DomainTransaction,
		orphanPoolTransactions []*externalapi.DomainTransaction)
	AllTransactionsNoClone(includeTransactionPool bool, includeOrphanPool bool) (
		transactionPoolTransactions []*externalapi.DomainTransaction,
		orphanPoolTransactions []*externalapi.DomainTransaction)
	TransactionCount(includeTransactionPool bool, includeOrphanPool bool) int
	HandleNewBlockTransactions(txs []*externalapi.DomainTransaction) ([]*externalapi.DomainTransaction, error)
	ValidateAndInsertTransaction(transaction *externalapi.DomainTransaction, isHighPriority bool, allowOrphan bool,
		isLocalSubmission bool) (
		acceptedTransactions []*externalapi.DomainTransaction, err error)
	ValidateAndInsertTransactionReplacement(transaction *externalapi.DomainTransaction, isHighPriority bool) (
		acceptedTransactions []*externalapi.DomainTransaction, replacedTransaction *externalapi.DomainTransaction, err error)
	RevalidateHighPriorityTransactions() (validTransactions []*externalapi.DomainTransaction, err error)
	NoteDisqualifiedBlock(blockHash *externalapi.DomainHash)
	RestoreTransactionsOfDisqualifiedBlocks() ([]*externalapi.DomainTransaction, error)
}

type miningManager struct {
	consensusReference   consensusreference.ConsensusReference
	mempool              miningmanagermodel.Mempool
	blockTemplateBuilder miningmanagermodel.BlockTemplateBuilder
	cachedBlockTemplate  *externalapi.DomainBlockTemplate
	cachingTime          time.Time
	// cacheLock guards cachedBlockTemplate, cachingTime and cacheGeneration, and is only ever held for
	// those few reads and writes - never across a build.
	cacheLock *sync.Mutex
	// cacheGeneration counts ClearBlockTemplate calls. A build only caches its template if no clear
	// happened while it ran, so a template built over the previous virtual is never cached after the
	// clear that announced the new one.
	cacheGeneration uint64
	// buildLock serializes template builds, so concurrent polls that miss the cache wait for one build
	// instead of each taking the consensus lock to build their own.
	buildLock          sync.Mutex
	disqualifiedBlocks *disqualifiedBlockQueue
}

// blockTemplateCacheMaxAge is how long a built template is reused for identical coinbase data.
// Miners poll GetBlockTemplate many times a second; each build takes the consensus lock. Reusing
// the template for 100ms, and rebuilding whenever a new block clears the cache, keeps that lock
// off the polling path. A new block still invalidates the cache immediately through ClearBlockTemplate.
const blockTemplateCacheMaxAge = 100 * time.Millisecond

// GetBlockTemplate obtains a block template for a miner to consume
func (mm *miningManager) GetBlockTemplate(coinbaseData *externalapi.DomainCoinbaseData) (block *externalapi.DomainBlock, isNearlySynced bool, err error) {
	if cached, _ := mm.cachedTemplate(); cached != nil {
		return mm.templateForCoinbase(cached, coinbaseData)
	}

	// Build under buildLock, not cacheLock. ClearBlockTemplate takes cacheLock, and block relay calls it
	// after every block it adds: when the build held cacheLock - for the whole build, including the wait
	// for the consensus lock - every relayed block waited out a template build before the relay flow
	// could ask for the next one, which capped a mining node's relay rate at one block per template build.
	mm.buildLock.Lock()
	defer mm.buildLock.Unlock()

	// Another poll may have built and cached a template while this one waited for buildLock.
	cached, generation := mm.cachedTemplate()
	if cached != nil {
		return mm.templateForCoinbase(cached, coinbaseData)
	}

	blockTemplate, err := mm.blockTemplateBuilder.BuildBlockTemplate(coinbaseData)
	if err != nil {
		return nil, false, err
	}

	mm.cacheLock.Lock()
	if mm.cacheGeneration == generation {
		mm.setImmutableCachedTemplate(blockTemplate)
	}
	mm.cacheLock.Unlock()
	// A template built while a clear happened is still returned: it was valid when its build took the
	// consensus lock, like any template a miner holds when the next block arrives, and the clear's
	// new-template notification makes the miner ask again.
	return blockTemplate.Block, blockTemplate.IsNearlySynced, nil
}

// cachedTemplate returns the cached template, if it is still fresh, and the cache generation it was read at.
func (mm *miningManager) cachedTemplate() (*externalapi.DomainBlockTemplate, uint64) {
	mm.cacheLock.Lock()
	defer mm.cacheLock.Unlock()
	return mm.getImmutableCachedTemplate(), mm.cacheGeneration
}

// templateForCoinbase returns the cached template's block for coinbaseData: the block itself for the same
// coinbase data, otherwise a copy with the coinbase rewritten.
func (mm *miningManager) templateForCoinbase(immutableCachedTemplate *externalapi.DomainBlockTemplate,
	coinbaseData *externalapi.DomainCoinbaseData,
) (*externalapi.DomainBlock, bool, error) {
	if immutableCachedTemplate.CoinbaseData.Equal(coinbaseData) {
		return immutableCachedTemplate.Block, immutableCachedTemplate.IsNearlySynced, nil
	}
	// Coinbase data is new -- make the minimum changes required
	// Note we first clone the block template since it is modified by the call
	modifiedBlockTemplate, err := mm.blockTemplateBuilder.ModifyBlockTemplate(coinbaseData, immutableCachedTemplate.Clone())
	if err != nil {
		return nil, false, err
	}

	// No point in updating cache since we have no reason to believe this coinbase will be used more
	// than the previous one, and we want to maintain the original template caching time
	return modifiedBlockTemplate.Block, modifiedBlockTemplate.IsNearlySynced, nil
}

// getImmutableCachedTemplate returns the cached template while it is younger than
// blockTemplateCacheMaxAge. The caller must hold cacheLock.
func (mm *miningManager) getImmutableCachedTemplate() *externalapi.DomainBlockTemplate {
	if mm.cachedBlockTemplate == nil || time.Since(mm.cachingTime) > blockTemplateCacheMaxAge {
		return nil
	}
	return mm.cachedBlockTemplate
}

// setImmutableCachedTemplate stores the template built for the current virtual. The caller must
// hold cacheLock.
func (mm *miningManager) setImmutableCachedTemplate(blockTemplate *externalapi.DomainBlockTemplate) {
	mm.cachingTime = time.Now()
	mm.cachedBlockTemplate = blockTemplate
}

// ClearBlockTemplate drops the cached template. It never waits for a template build: see GetBlockTemplate.
func (mm *miningManager) ClearBlockTemplate() {
	mm.cacheLock.Lock()
	mm.cacheGeneration++
	mm.cachingTime = time.Time{}
	mm.cachedBlockTemplate = nil
	mm.cacheLock.Unlock()
}

func (mm *miningManager) GetBlockTemplateBuilder() miningmanagermodel.BlockTemplateBuilder {
	return mm.blockTemplateBuilder
}

// HandleNewBlockTransactions handles the transactions for a new block that was just added to the DAG
func (mm *miningManager) HandleNewBlockTransactions(txs []*externalapi.DomainTransaction) ([]*externalapi.DomainTransaction, error) {
	return mm.mempool.HandleNewBlockTransactions(txs)
}

// ValidateAndInsertTransaction validates the given transaction, and
// adds it to the set of known transactions that have not yet been
// added to any block
func (mm *miningManager) ValidateAndInsertTransaction(transaction *externalapi.DomainTransaction,
	isHighPriority bool, allowOrphan bool, isLocalSubmission bool,
) (acceptedTransactions []*externalapi.DomainTransaction, err error) {
	return mm.mempool.ValidateAndInsertTransaction(transaction, isHighPriority, allowOrphan, isLocalSubmission)
}

// ValidateAndInsertTransactionReplacement validates the given transaction and attempts to insert it as a replacement (RBF)
// for one or more transactions that it conflicts with in the mempool.
func (mm *miningManager) ValidateAndInsertTransactionReplacement(transaction *externalapi.DomainTransaction,
	isHighPriority bool,
) (acceptedTransactions []*externalapi.DomainTransaction, replacedTransaction *externalapi.DomainTransaction, err error) {
	return mm.mempool.ValidateAndInsertTransactionReplacement(transaction, isHighPriority)
}

func (mm *miningManager) GetTransaction(
	transactionID *externalapi.DomainTransactionID,
	includeTransactionPool bool,
	includeOrphanPool bool) (
	transactionPoolTransaction *externalapi.DomainTransaction,
	isOrphan bool,
	found bool,
) {
	return mm.mempool.GetTransaction(transactionID, includeTransactionPool, includeOrphanPool)
}

func (mm *miningManager) GetTransactionNoClone(
	transactionID *externalapi.DomainTransactionID,
	includeTransactionPool bool,
	includeOrphanPool bool) (
	transactionPoolTransaction *externalapi.DomainTransaction,
	isOrphan bool,
	found bool,
) {
	return mm.mempool.GetTransactionNoClone(transactionID, includeTransactionPool, includeOrphanPool)
}

func (mm *miningManager) AllTransactions(includeTransactionPool bool, includeOrphanPool bool) (
	transactionPoolTransactions []*externalapi.DomainTransaction,
	orphanPoolTransactions []*externalapi.DomainTransaction,
) {
	return mm.mempool.AllTransactions(includeTransactionPool, includeOrphanPool)
}

func (mm *miningManager) AllTransactionsNoClone(includeTransactionPool bool, includeOrphanPool bool) (
	transactionPoolTransactions []*externalapi.DomainTransaction,
	orphanPoolTransactions []*externalapi.DomainTransaction,
) {
	return mm.mempool.AllTransactionsNoClone(includeTransactionPool, includeOrphanPool)
}

// GetTransactionsByScriptPublicKeys returns clones of the pending transactions that spend from and pay
// to each of scriptPublicKeys.
func (mm *miningManager) GetTransactionsByScriptPublicKeys(scriptPublicKeys []*externalapi.ScriptPublicKey,
	includeTransactionPool bool, includeOrphanPool bool) (
	inTransactionPool []miningmanagermodel.TransactionsByScriptPublicKey,
	inOrphanPool []miningmanagermodel.TransactionsByScriptPublicKey,
	err error,
) {
	return mm.mempool.GetTransactionsByScriptPublicKeys(scriptPublicKeys, includeTransactionPool, includeOrphanPool)
}

func (mm *miningManager) TransactionCount(includeTransactionPool bool, includeOrphanPool bool) int {
	return mm.mempool.TransactionCount(includeTransactionPool, includeOrphanPool)
}

func (mm *miningManager) RevalidateHighPriorityTransactions() (
	validTransactions []*externalapi.DomainTransaction, err error,
) {
	return mm.mempool.RevalidateHighPriorityTransactions()
}
