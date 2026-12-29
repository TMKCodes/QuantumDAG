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

// TestBlockCandidateTransactionsIncludeEveryAdmittedSplit pins that block template building offers every
// transaction admission accepted with free extra outputs, not one per template. Splits of one coin into
// three paying only the mass fee were held to a single "spam" candidate per template, so on testnet a
// rothschild run left over 12,000 of them in the mempool, draining at about one per block. It also pins
// that a transaction with more extra outputs than are free, and less than 1 QDAG paid for each, is still
// refused.
func TestBlockCandidateTransactionsIncludeEveryAdmittedSplit(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "TestBlockCandidateTransactionsIncludeEveryAdmittedSplit")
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

		const fundingValue = 10_000_000
		const fee = 100_000 // Far above the mass fee, far below 1 QDAG per extra output.
		nextFunding := uint64(0)
		split := func(outputCount int) *externalapi.DomainTransaction {
			// Distinct values give the funding transactions distinct IDs. A native-subnetwork funding
			// transaction makes a non-coinbase output, so the coinbase exemption does not apply.
			funding := testutils.CreateTransactionWithOutput(fundingValue + nextFunding)
			nextFunding++
			if err := testutils.StageTransactionOutputsToVirtual(tc, funding, 0); err != nil {
				t.Fatalf("StageTransactionOutputsToVirtual: %+v", err)
			}
			outputs := make([]*externalapi.DomainTransactionOutput, outputCount)
			for i := range outputs {
				outputs[i] = &externalapi.DomainTransactionOutput{
					ScriptPublicKey: scriptPublicKey,
					Value:           (funding.Outputs[0].Value - fee) / uint64(outputCount),
				}
			}
			return &externalapi.DomainTransaction{
				Version: constants.MaxTransactionVersion,
				Inputs: []*externalapi.DomainTransactionInput{{
					PreviousOutpoint: externalapi.DomainOutpoint{TransactionID: *consensushashing.TransactionID(funding)},
					SignatureScript:  signatureScript,
					Sequence:         constants.MaxTxInSequenceNum,
				}},
				Outputs: outputs,
				Payload: []byte{},
			}
		}

		const splitCount = 5
		splitIDs := make(map[externalapi.DomainTransactionID]struct{}, splitCount)
		for range splitCount {
			transaction := split(1 + maxFreeExtraOutputs)
			if _, err := mp.ValidateAndInsertTransaction(transaction, false, false, false); err != nil {
				t.Fatalf("ValidateAndInsertTransaction of a split with %d free extra outputs: %+v",
					maxFreeExtraOutputs, err)
			}
			splitIDs[*consensushashing.TransactionID(transaction)] = struct{}{}
		}

		candidates, err := mp.BlockTransactions(consensusConfig.MaxBlockMass)
		if err != nil {
			t.Fatalf("BlockTransactions: %+v", err)
		}
		for _, candidate := range candidates {
			delete(splitIDs, *consensushashing.TransactionID(candidate))
		}
		if len(splitIDs) > 0 {
			t.Fatalf("%d of %d admitted splits are missing from the %d block candidates",
				len(splitIDs), splitCount, len(candidates))
		}

		_, err = mp.ValidateAndInsertTransaction(split(2+maxFreeExtraOutputs), false, false, false)
		if code, found := extractRejectCode(err); !found || code != RejectSpamTx {
			t.Fatalf("a split with %d unpaid extra outputs was answered with %v, want %s",
				1+maxFreeExtraOutputs, err, RejectSpamTx)
		}
	})
}
