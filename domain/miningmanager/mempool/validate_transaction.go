package mempool

import (
	"fmt"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
)

func (mp *mempool) validateTransactionPreUTXOEntry(transaction *externalapi.DomainTransaction) error {
	err := mp.validateTransactionInIsolation(transaction)
	if err != nil {
		return err
	}

	if err := mp.mempoolUTXOSet.checkDoubleSpends(transaction); err != nil {
		return err
	}
	return nil
}

func (mp *mempool) validateTransactionInIsolation(transaction *externalapi.DomainTransaction) error {
	transactionID := consensushashing.TransactionID(transaction)
	if _, ok := mp.transactionsPool.allTransactions[*transactionID]; ok {
		return transactionRuleError(RejectDuplicate,
			fmt.Sprintf("transaction %s is already in the mempool", transactionID))
	}

	if !mp.config.AcceptNonStandard {
		if err := mp.checkTransactionStandardInIsolation(transaction); err != nil {
			// Attempt to extract a reject code from the error so
			// it can be retained. When not possible, fall back to
			// a non standard error.
			rejectCode, found := extractRejectCode(err)
			if !found {
				rejectCode = RejectNonstandard
			}
			str := fmt.Sprintf("transaction %s is not standard: %s", transactionID, err)
			return transactionRuleError(rejectCode, str)
		}
	}

	return nil
}

func (mp *mempool) validateTransactionInContext(transaction *externalapi.DomainTransaction,
	isLocalSubmission bool,
) error {
	virtualDAAScore, err := mp.consensusReference.Consensus().GetVirtualDAAScore()
	if err != nil {
		return err
	}
	return mp.validateTransactionInContextAt(transaction, isLocalSubmission, virtualDAAScore)
}

// validateTransactionInContextAt is validateTransactionInContext against a virtual DAA score the caller
// already read, so that admission does not wait for the consensus lock while it holds the mempool lock.
func (mp *mempool) validateTransactionInContextAt(transaction *externalapi.DomainTransaction,
	isLocalSubmission bool, virtualDAAScore uint64,
) error {
	// Check wallet freezing
	if isFrozen, frozenAddresses := mp.walletFreezingManager.isWalletFrozen(transaction); isFrozen {
		txID := consensushashing.TransactionID(transaction)
		log.Debugf("Rejected transaction %s from frozen wallet(s) (addresses: %v, outputs: %d)",
			txID, frozenAddresses, len(transaction.Outputs))
		return transactionRuleError(RejectFreezedWallet,
			fmt.Sprintf("Transaction rejected from frozen wallet addresses: %v", frozenAddresses))
	}

	// Check compound transaction rate limiting.
	//
	// Only for transactions submitted through this node's own RPC. This is node-local anti-spam
	// policy, not a consensus or relay rule: the counters are wall-clock based, per-node, and ordered
	// by local arrival. Applying them to relayed transactions meant every node measured the whole
	// network's compound traffic against its own per-address budget, and each node dropped a
	// different subset - silently, since RejectRateLimit is not RejectInvalid, so the relay flow just
	// skips the transaction without rebroadcasting it. Propagation died at the first node whose
	// window happened to be full.
	if isLocalSubmission {
		if isRateLimited, rateLimitedAddresses := mp.compoundTxRateLimiter.isRateLimited(transaction); isRateLimited {
			txID := consensushashing.TransactionID(transaction)
			log.Debugf("Rejected locally-submitted compound transaction %s due to rate limiting (addresses: %v, inputs: %d)",
				txID, rateLimitedAddresses, len(transaction.Inputs))
			return transactionRuleError(RejectRateLimit,
				fmt.Sprintf("Compound transaction rate limit exceeded for addresses: %v", rateLimitedAddresses))
		}
	}

	// Mempool policy, applied to local and relayed transactions alike: see checkInputMinAge.
	if err := mp.checkInputMinAgeAt(transaction, virtualDAAScore); err != nil {
		return err
	}

	if isUnpaidExtraOutputSpam(transaction) {
		log.Warnf("Rejected spam tx %s from mempool (%d outputs)", consensushashing.TransactionID(transaction), len(transaction.Outputs))
		return transactionRuleError(RejectSpamTx, fmt.Sprintf("Rejected spam tx %s from mempool", consensushashing.TransactionID(transaction)))
	}

	if !mp.config.AcceptNonStandard {
		err := mp.checkTransactionStandardInContext(transaction)
		if err != nil {
			// Attempt to extract a reject code from the error so
			// it can be retained. When not possible, fall back to
			// a non standard error.
			rejectCode, found := extractRejectCode(err)
			if !found {
				rejectCode = RejectNonstandard
			}
			str := fmt.Sprintf("transaction inputs %s are not standard: %s",
				consensushashing.TransactionID(transaction), err)
			return transactionRuleError(rejectCode, str)
		}
	}

	return nil
}

// maxFreeExtraOutputs is how many more outputs than inputs a transaction may create while paying only
// the mass fee.
const maxFreeExtraOutputs = 2

// isUnpaidExtraOutputSpam reports whether transaction creates more than maxFreeExtraOutputs outputs
// beyond its input count without paying 1 QDAG for each output beyond its input count. Such a
// transaction grows the UTXO set cheaply, which is what the rule (from kaspad's anti-dust patch) is
// for. A transaction spending a coinbase output is exempt, so a miner can split its rewards.
//
// Admission refuses such a transaction, and block template building leaves it out. Both use this one
// function so that they cannot disagree again: when they did, the template held back transactions
// admission had accepted, and they piled up in the mempool.
//
// The inputs must be populated with their UTXO entries.
func isUnpaidExtraOutputSpam(transaction *externalapi.DomainTransaction) bool {
	numExtraOuts := len(transaction.Outputs) - len(transaction.Inputs)
	if numExtraOuts <= maxFreeExtraOutputs {
		return false
	}
	for _, input := range transaction.Inputs {
		if input.UTXOEntry.IsCoinbase() {
			return false
		}
	}
	return transaction.LoadFee() < uint64(numExtraOuts)*constants.SompiPerQuantumDAG
}
