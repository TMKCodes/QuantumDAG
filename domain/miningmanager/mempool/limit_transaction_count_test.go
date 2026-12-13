package mempool

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/consensusreference"
)

// TestLimitTransactionCountEvictsLowestFeeRate pins that a full pool evicts its lowest-fee-rate
// transaction that is not high priority, and keeps a high-priority one even when it pays least.
func TestLimitTransactionCountEvictsLowestFeeRate(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "TestLimitTransactionCountEvictsLowestFeeRate")
		if err != nil {
			t.Fatalf("Error setting up consensus: %+v", err)
		}
		defer teardown(false)

		tcAsConsensus := tc.(externalapi.Consensus)
		tcAsConsensusPointer := &tcAsConsensus
		config := configWithoutInputMinAge(tc.DAGParams())
		config.MaximumTransactionCount = 3
		mp := New(config, consensusreference.NewConsensusReference(&tcAsConsensusPointer)).(*mempool)

		scriptPublicKey, redeemScript := testutils.OpTrueScript()
		signatureScript, err := txscript.PayToScriptHashSignatureScript(redeemScript, nil)
		if err != nil {
			t.Fatalf("PayToScriptHashSignatureScript: %+v", err)
		}
		const fundingValue = 10_000_000
		nextFunding := uint64(0)
		insert := func(fee uint64, isHighPriority bool) *externalapi.DomainTransactionID {
			// Distinct values give the funding transactions distinct IDs.
			funding := testutils.CreateTransactionWithOutput(fundingValue + nextFunding)
			nextFunding++
			if err := testutils.StageTransactionOutputsToVirtual(tc, funding, 0); err != nil {
				t.Fatalf("StageTransactionOutputsToVirtual: %+v", err)
			}
			transaction := &externalapi.DomainTransaction{
				Version: constants.MaxTransactionVersion,
				Inputs: []*externalapi.DomainTransactionInput{{
					PreviousOutpoint: externalapi.DomainOutpoint{TransactionID: *consensushashing.TransactionID(funding)},
					SignatureScript:  signatureScript,
					Sequence:         constants.MaxTxInSequenceNum,
				}},
				Outputs: []*externalapi.DomainTransactionOutput{{
					ScriptPublicKey: scriptPublicKey, Value: funding.Outputs[0].Value - fee,
				}},
				Payload: []byte{},
			}
			if _, err := mp.ValidateAndInsertTransaction(transaction, isHighPriority, false, false); err != nil {
				t.Fatalf("ValidateAndInsertTransaction with fee %d: %+v", fee, err)
			}
			return consensushashing.TransactionID(transaction)
		}
		assertPool := func(stage string, want ...*externalapi.DomainTransactionID) {
			t.Helper()
			if count := mp.TransactionCount(true, false); count != len(want) {
				t.Fatalf("%s: the pool holds %d transactions, want %d", stage, count, len(want))
			}
			for _, id := range want {
				if _, _, found := mp.GetTransaction(id, true, false); !found {
					t.Fatalf("%s: transaction %s was evicted", stage, id)
				}
			}
		}

		cheapestHighPriority := insert(10_000, true)
		second := insert(20_000, false)
		third := insert(30_000, false)
		assertPool("at the limit", cheapestHighPriority, second, third)

		fourth := insert(40_000, false)
		assertPool("one over the limit", cheapestHighPriority, third, fourth)

		fifth := insert(50_000, false)
		assertPool("one more over the limit", cheapestHighPriority, fourth, fifth)
	})
}
