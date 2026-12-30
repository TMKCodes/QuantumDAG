package mempool

import (
	"fmt"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensusreference"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig/dagtest"
)

// BenchmarkBuildBlockTemplate measures one consensus template build over a set of mempool transactions,
// which consensus validates against virtual under its lock. The transactions are admitted to the mempool
// first, so their signatures are in the signature caches as they are on a node.
func BenchmarkBuildBlockTemplate(b *testing.B) {
	for _, transactionCount := range []int{250, 1000} {
		b.Run(fmt.Sprintf("schnorr-1in-%d", transactionCount), func(b *testing.B) {
			consensusConfig := &consensus.Config{Params: dagtest.MainnetParams()}
			consensusConfig.SkipProofOfWork = true
			tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "BenchmarkBuildBlockTemplate")
			if err != nil {
				b.Fatal(err)
			}
			defer teardown(false)
			tcAsConsensus := tc.(externalapi.Consensus)
			tcAsConsensusPointer := &tcAsConsensus
			config := configWithoutInputMinAge(tc.DAGParams())
			config.MaximumTransactionCount = uint64(transactionCount) + 1
			mp := New(config, consensusreference.NewConsensusReference(&tcAsConsensusPointer)).(*mempool)

			transactions := signedAdmissionTransactions(b, func(tx *externalapi.DomainTransaction) error {
				return testutils.StageCreatedOutputsToVirtual(tc, tx, 0)
			}, schnorrAdmissionSigner(b, tc.DAGParams().Prefix), transactionCount, 1)
			for _, tx := range transactions {
				if _, err := mp.ValidateAndInsertTransaction(tx, false, false, false); err != nil {
					b.Fatal(err)
				}
			}

			coinbaseData := &externalapi.DomainCoinbaseData{
				ScriptPublicKey: &externalapi.ScriptPublicKey{Script: []byte{0x51}, Version: 0},
				ExtraData:       []byte{},
			}
			b.ResetTimer()
			for b.Loop() {
				template, err := tc.BuildBlockTemplate(coinbaseData, transactions)
				if err != nil {
					b.Fatal(err)
				}
				if len(template.Block.Transactions) != transactionCount+1 {
					b.Fatalf("template holds %d transactions, want %d and the coinbase",
						len(template.Block.Transactions), transactionCount)
				}
			}
		})
	}
}
