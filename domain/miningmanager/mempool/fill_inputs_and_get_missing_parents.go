package mempool

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/mempool/model"
	"github.com/pkg/errors"
)

func (mp *mempool) fillInputsAndGetMissingParents(transaction *externalapi.DomainTransaction) (
	parents model.IDToTransactionMap, missingOutpoints []*externalapi.DomainOutpoint, err error,
) {
	parentsInPool := mp.transactionsPool.getParentTransactionsInPool(transaction)
	missingOutpoints, err = mp.populateFromConsensus(transaction)
	if err != nil {
		return nil, nil, err
	}
	return parentsInPool, missingOutpoints, nil
}

// populateFromConsensus fills the transaction's inputs from virtual's UTXO set and has consensus
// validate it against them, signatures included. It returns the outpoints virtual does not hold. It
// reads no mempool state, so admission runs it without the mempool lock.
func (mp *mempool) populateFromConsensus(transaction *externalapi.DomainTransaction) (
	missingOutpoints []*externalapi.DomainOutpoint, err error,
) {
	// Do not attach outputs of a mempool parent. Those outputs are not UTXOs of a UTXO-valid block.
	// Consensus resolves each input from virtual, and a miss leaves the transaction an orphan until
	// a UTXO-valid block has accepted the output.
	err = mp.consensusReference.Consensus().ValidateTransactionAndPopulateWithConsensusData(transaction)
	if err != nil {
		errMissingOutpoints := ruleerrors.ErrMissingTxOut{}
		if errors.As(err, &errMissingOutpoints) {
			return errMissingOutpoints.MissingOutpoints, nil
		}
		if errors.Is(err, ruleerrors.ErrImmatureSpend) {
			return nil, transactionRuleError(
				RejectImmatureSpend, "one of the transaction inputs spends an immature UTXO")
		}
		if errors.As(err, &ruleerrors.RuleError{}) {
			return nil, newRuleError(err)
		}
		return nil, err
	}

	return nil, nil
}
