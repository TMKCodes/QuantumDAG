package mempool

import (
	"fmt"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensusreference"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig/dagtest"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/blocktemplatebuilder"
)

// BenchmarkPoolGrowth measures what a node does for each block, or on a timer, against the number of
// transactions waiting in the mempool. The transactions are locally submitted, as a wallet's or a
// transaction generator's are, so all of them are high priority.
func BenchmarkPoolGrowth(b *testing.B) {
	const blockTransactions = 431
	for _, poolSize := range []int{1_000, 10_000, 40_000} {
		consensusConfig := &consensus.Config{Params: dagtest.MainnetParams()}
		consensusConfig.SkipProofOfWork = true
		tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "BenchmarkPoolGrowth")
		if err != nil {
			b.Fatal(err)
		}
		tcAsConsensus := tc.(externalapi.Consensus)
		tcAsConsensusPointer := &tcAsConsensus
		reference := consensusreference.NewConsensusReference(&tcAsConsensusPointer)
		mp := New(configWithoutInputMinAge(tc.DAGParams()), reference).(*mempool)
		transactions := signedAdmissionTransactions(b, func(tx *externalapi.DomainTransaction) error {
			return testutils.StageCreatedOutputsToVirtual(tc, tx, 0)
		}, schnorrAdmissionSigner(b, tc.DAGParams().Prefix), poolSize, 1)
		insert := func(transactions []*externalapi.DomainTransaction) {
			for _, tx := range transactions {
				if _, err := mp.ValidateAndInsertTransaction(tx, true, false, false); err != nil {
					b.Fatal(err)
				}
			}
		}
		insert(transactions)

		builder := blocktemplatebuilder.New(reference, mp, tc.DAGParams().MaxBlockMass,
			tc.DAGParams().CoinbasePayloadScriptPublicKeyMaxLength)
		coinbaseData := &externalapi.DomainCoinbaseData{
			ScriptPublicKey: &externalapi.ScriptPublicKey{Script: []byte{0x51}, Version: 0},
		}
		b.Run(fmt.Sprintf("template/pool%d", poolSize), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := builder.BuildBlockTemplate(coinbaseData); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("revalidate/pool%d", poolSize), func(b *testing.B) {
			for b.Loop() {
				valid, err := mp.RevalidateHighPriorityTransactions()
				if err != nil {
					b.Fatal(err)
				}
				if want := min(poolSize, maxRevalidatedTransactions); len(valid) != want {
					b.Fatalf("%d valid transactions, want %d", len(valid), want)
				}
			}
		})
		block := append([]*externalapi.DomainTransaction{nil}, transactions[:blockTransactions]...)
		b.Run(fmt.Sprintf("newblock/pool%d", poolSize), func(b *testing.B) {
			for b.Loop() {
				if _, err := mp.HandleNewBlockTransactions(block); err != nil {
					b.Fatal(err)
				}
				b.StopTimer()
				insert(transactions[:blockTransactions])
				b.StartTimer()
			}
		})
		teardown(false)
	}
}
