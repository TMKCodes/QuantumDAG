package mempool

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/consensusreference"
	"github.com/QuantumDAG/QDAG/v2/util/staging"
)

// TestValidationBeforeLockingIsRepeatedAfterABlock pins that a transaction validated against virtual
// without the mempool lock is validated again when a block's transactions were applied to the mempool
// meanwhile. Here that block spends the transaction's input: it reaches virtual after the transaction
// was validated, and its transactions are applied before the transaction is inserted, so
// handleNewBlockTransactions has nothing to remove. Inserting on the strength of the first validation
// would leave a pool transaction spending a spent coin.
func TestValidationBeforeLockingIsRepeatedAfterABlock(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "TestValidationBeforeLockingIsRepeatedAfterABlock")
		if err != nil {
			t.Fatalf("Error setting up consensus: %+v", err)
		}
		defer teardown(false)

		tcAsConsensus := tc.(externalapi.Consensus)
		tcAsConsensusPointer := &tcAsConsensus
		mp := New(configWithoutInputMinAge(tc.DAGParams()), consensusreference.NewConsensusReference(&tcAsConsensusPointer)).(*mempool)

		scriptPublicKey, redeemScript := testutils.OpTrueScript()
		signatureScript, err := txscript.PayToScriptHashSignatureScript(redeemScript, nil)
		if err != nil {
			t.Fatalf("PayToScriptHashSignatureScript: %+v", err)
		}
		funding := testutils.CreateTransactionWithOutput(10_000_000)
		if err := testutils.StageTransactionOutputsToVirtual(tc, funding, 0); err != nil {
			t.Fatalf("StageTransactionOutputsToVirtual: %+v", err)
		}
		spend := func(value uint64) *externalapi.DomainTransaction {
			return &externalapi.DomainTransaction{
				Version: constants.MaxTransactionVersion,
				Inputs: []*externalapi.DomainTransactionInput{{
					PreviousOutpoint: externalapi.DomainOutpoint{TransactionID: *consensushashing.TransactionID(funding)},
					SignatureScript:  signatureScript,
					Sequence:         constants.MaxTxInSequenceNum,
				}},
				Outputs: []*externalapi.DomainTransactionOutput{{ScriptPublicKey: scriptPublicKey, Value: value}},
				Payload: []byte{},
			}
		}

		transaction := spend(9_000_000)
		validation, err := mp.validateBeforeLocking(transaction)
		if err != nil {
			t.Fatalf("validateBeforeLocking: %+v", err)
		}
		if len(validation.missingOutpoints) > 0 {
			t.Fatalf("validateBeforeLocking found %d missing outpoints, want none", len(validation.missingOutpoints))
		}

		// A block spending the same coin reaches virtual, and then the mempool.
		blockTransaction := spend(8_000_000)
		blockTransaction.Inputs[0].UTXOEntry = utxo.NewUTXOEntry(funding.Outputs[0].Value, scriptPublicKey, false, 0)
		stagingArea := model.NewStagingArea()
		virtualUTXODiff := utxo.NewMutableUTXODiff()
		if err := virtualUTXODiff.AddTransaction(blockTransaction, 1); err != nil {
			t.Fatalf("AddTransaction: %+v", err)
		}
		tc.ConsensusStateStore().StageVirtualUTXODiff(stagingArea, virtualUTXODiff.ToImmutable())
		if err := staging.CommitAllChanges(tc.DatabaseContext(), stagingArea); err != nil {
			t.Fatalf("CommitAllChanges: %+v", err)
		}
		coinbase := &externalapi.DomainTransaction{}
		if _, err := mp.HandleNewBlockTransactions([]*externalapi.DomainTransaction{coinbase, blockTransaction}); err != nil {
			t.Fatalf("HandleNewBlockTransactions: %+v", err)
		}

		mp.mtx.Lock()
		_, err = mp.validateAndInsertTransaction(transaction, false, false, false, validation)
		mp.mtx.Unlock()
		if code, found := extractRejectCode(err); !found || code != RejectBadOrphan {
			t.Fatalf("a transaction whose input a block spent during its validation was answered with %v, "+
				"want %s", err, RejectBadOrphan)
		}
		if count := mp.TransactionCount(true, true); count != 0 {
			t.Fatalf("the mempool holds %d transactions, want none", count)
		}
	})
}

// lockObservingConsensus records whether the mempool write lock is held when the mempool validates a
// transaction against virtual.
type lockObservingConsensus struct {
	externalapi.Consensus
	mp             *mempool
	calls          int
	callsUnderLock int
}

func (c *lockObservingConsensus) ValidateTransactionAndPopulateWithConsensusData(
	transaction *externalapi.DomainTransaction,
) error {
	c.calls++
	if c.mp.mtx.TryRLock() {
		c.mp.mtx.RUnlock()
	} else {
		c.callsUnderLock++
	}
	return c.Consensus.ValidateTransactionAndPopulateWithConsensusData(transaction)
}

// TestRevalidationAfterABlockDoesNotHoldTheMempoolLock pins that a transaction validated before a
// block was applied to the mempool is validated against virtual again without the mempool write lock.
// Validating under it made the lock wait for the consensus lock, which block insertion holds for tens
// of milliseconds under load, and every other admission and block waited behind it. The answer must
// stay what validating under the lock gave: the block spent the transaction's input.
func TestRevalidationAfterABlockDoesNotHoldTheMempoolLock(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "TestRevalidationAfterABlockDoesNotHoldTheMempoolLock")
		if err != nil {
			t.Fatalf("Error setting up consensus: %+v", err)
		}
		defer teardown(false)

		observer := &lockObservingConsensus{Consensus: tc.(externalapi.Consensus)}
		var observed externalapi.Consensus = observer
		observedPointer := &observed
		mp := New(configWithoutInputMinAge(tc.DAGParams()), consensusreference.NewConsensusReference(&observedPointer)).(*mempool)
		observer.mp = mp

		scriptPublicKey, redeemScript := testutils.OpTrueScript()
		signatureScript, err := txscript.PayToScriptHashSignatureScript(redeemScript, nil)
		if err != nil {
			t.Fatalf("PayToScriptHashSignatureScript: %+v", err)
		}
		funding := testutils.CreateTransactionWithOutput(10_000_000)
		if err := testutils.StageTransactionOutputsToVirtual(tc, funding, 0); err != nil {
			t.Fatalf("StageTransactionOutputsToVirtual: %+v", err)
		}
		spend := func(value uint64) *externalapi.DomainTransaction {
			return &externalapi.DomainTransaction{
				Version: constants.MaxTransactionVersion,
				Inputs: []*externalapi.DomainTransactionInput{{
					PreviousOutpoint: externalapi.DomainOutpoint{TransactionID: *consensushashing.TransactionID(funding)},
					SignatureScript:  signatureScript,
					Sequence:         constants.MaxTxInSequenceNum,
				}},
				Outputs: []*externalapi.DomainTransactionOutput{{ScriptPublicKey: scriptPublicKey, Value: value}},
				Payload: []byte{},
			}
		}

		transaction := spend(9_000_000)
		validation, err := mp.validateBeforeLocking(transaction)
		if err != nil {
			t.Fatalf("validateBeforeLocking: %+v", err)
		}

		// A block spending the same coin reaches virtual, and then the mempool.
		blockTransaction := spend(8_000_000)
		blockTransaction.Inputs[0].UTXOEntry = utxo.NewUTXOEntry(funding.Outputs[0].Value, scriptPublicKey, false, 0)
		stagingArea := model.NewStagingArea()
		virtualUTXODiff := utxo.NewMutableUTXODiff()
		if err := virtualUTXODiff.AddTransaction(blockTransaction, 1); err != nil {
			t.Fatalf("AddTransaction: %+v", err)
		}
		tc.ConsensusStateStore().StageVirtualUTXODiff(stagingArea, virtualUTXODiff.ToImmutable())
		if err := staging.CommitAllChanges(tc.DatabaseContext(), stagingArea); err != nil {
			t.Fatalf("CommitAllChanges: %+v", err)
		}
		coinbase := &externalapi.DomainTransaction{}
		if _, err := mp.HandleNewBlockTransactions([]*externalapi.DomainTransaction{coinbase, blockTransaction}); err != nil {
			t.Fatalf("HandleNewBlockTransactions: %+v", err)
		}

		callsBefore := observer.calls
		_, err = mp.insertValidatedTransaction(transaction, false, false, false, validation)
		if code, found := extractRejectCode(err); !found || code != RejectBadOrphan {
			t.Fatalf("a transaction whose input a block spent during its validation was answered with %v, "+
				"want %s", err, RejectBadOrphan)
		}
		if observer.calls == callsBefore {
			t.Fatalf("the transaction was not validated against virtual again after the block")
		}
		if observer.callsUnderLock != 0 {
			t.Fatalf("%d validations against virtual ran under the mempool write lock, want none",
				observer.callsUnderLock)
		}
		if count := mp.TransactionCount(true, true); count != 0 {
			t.Fatalf("the mempool holds %d transactions, want none", count)
		}
	})
}
