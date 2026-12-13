package model

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
)

// Mempool maintains a set of known transactions that
// are intended to be mined into new blocks
type Mempool interface {
	HandleNewBlockTransactions(txs []*externalapi.DomainTransaction) ([]*externalapi.DomainTransaction, error)
	BlockCandidates() []BlockCandidate
	TransactionsForBlockTemplate(transactionIDs []externalapi.DomainTransactionID) []*externalapi.DomainTransaction
	ValidateAndInsertTransaction(transaction *externalapi.DomainTransaction, isHighPriority bool, allowOrphan bool,
		isLocalSubmission bool) (
		acceptedTransactions []*externalapi.DomainTransaction, err error)
	ValidateAndInsertTransactionReplacement(transaction *externalapi.DomainTransaction, isHighPriority bool) (
		acceptedTransactions []*externalapi.DomainTransaction, replacedTransaction *externalapi.DomainTransaction, err error)
	RemoveInvalidTransactions(err *ruleerrors.ErrInvalidTransactionsInNewBlock) error
	GetTransaction(
		transactionID *externalapi.DomainTransactionID,
		includeTransactionPool bool,
		includeOrphanPool bool,
	) (
		transactionPoolTransaction *externalapi.DomainTransaction,
		isOrphan bool,
		found bool)
	GetTransactionNoClone(
		transactionID *externalapi.DomainTransactionID,
		includeTransactionPool bool,
		includeOrphanPool bool,
	) (
		transactionPoolTransaction *externalapi.DomainTransaction,
		isOrphan bool,
		found bool)
	GetTransactionsByScriptPublicKeys(scriptPublicKeys []*externalapi.ScriptPublicKey,
		includeTransactionPool bool, includeOrphanPool bool) (
		inTransactionPool []TransactionsByScriptPublicKey,
		inOrphanPool []TransactionsByScriptPublicKey,
		err error)
	AllTransactions(
		includeTransactionPool bool,
		includeOrphanPool bool,
	) (
		transactionPoolTransactions []*externalapi.DomainTransaction,
		orphanPoolTransactions []*externalapi.DomainTransaction)
	AllTransactionsNoClone(
		includeTransactionPool bool,
		includeOrphanPool bool,
	) (
		transactionPoolTransactions []*externalapi.DomainTransaction,
		orphanPoolTransactions []*externalapi.DomainTransaction)
	TransactionCount(
		includeTransactionPool bool,
		includeOrphanPool bool) int
	RevalidateHighPriorityTransactions() (validTransactions []*externalapi.DomainTransaction, err error)
	IsTransactionOutputDust(output *externalapi.DomainTransactionOutput) bool

	// Wallet freezing methods
	FreezeWallet(address string) error
	UnfreezeWallet(address string) error
	IsFrozen(address string) bool
	GetFrozenWallets() []string
}
