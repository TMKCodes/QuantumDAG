package mempool

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensusreference"
)

// TestGetTransactionsByAddressesListsEveryTransaction pins that every pending transaction of an address is
// reported, and that asking for orphans too does not replace the transaction pool's answer. The maps held
// one transaction per address, so all but one pending spend went unreported; and the orphan branch wrote its
// map into the transaction-pool slot, so with orphans included the pool's own spends disappeared - wallets
// that exclude pending spends through GetMempoolEntriesByAddresses then reused coins already being spent.
func TestGetTransactionsByAddressesListsEveryTransaction(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "TestGetTransactionsByAddressesListsEveryTransaction")
		if err != nil {
			t.Fatalf("Error setting up consensus: %+v", err)
		}
		defer teardown(false)

		tcAsConsensus := tc.(externalapi.Consensus)
		tcAsConsensusPointer := &tcAsConsensus
		mp := New(configWithoutInputMinAge(tc.DAGParams()), consensusreference.NewConsensusReference(&tcAsConsensusPointer)).(*mempool)

		var spends []*externalapi.DomainTransaction
		for i := range 2 {
			// Distinct values give the funding transactions distinct IDs; both pay the same script.
			funding := testutils.CreateTransactionWithOutput(100_000 + uint64(i))
			if err := testutils.StageTransactionOutputsToVirtual(tc, funding, 0); err != nil {
				t.Fatalf("StageTransactionOutputsToVirtual: %+v", err)
			}
			spend, err := testutils.CreateTransaction(funding, 1_000)
			if err != nil {
				t.Fatalf("CreateTransaction: %+v", err)
			}
			if _, err := mp.ValidateAndInsertTransaction(spend, false, false, true); err != nil {
				t.Fatalf("ValidateAndInsertTransaction: %+v", err)
			}
			spends = append(spends, spend)
		}
		script := spends[0].Inputs[0].UTXOEntry.ScriptPublicKey()
		otherScript := &externalapi.ScriptPublicKey{Script: []byte{0x51}, Version: 0}

		for _, includeOrphanPool := range []bool{false, true} {
			// The script is asked for twice, as a caller listing one address twice would; each
			// position gets the full answer.
			inPool, inOrphans, err := mp.GetTransactionsByScriptPublicKeys(
				[]*externalapi.ScriptPublicKey{script, otherScript, script}, true, includeOrphanPool)
			if err != nil {
				t.Fatalf("GetTransactionsByScriptPublicKeys: %+v", err)
			}
			if (inOrphans != nil) != includeOrphanPool {
				t.Fatalf("includeOrphanPool=%t: orphan pool result present: %t", includeOrphanPool, inOrphans != nil)
			}
			for _, position := range []int{0, 2} {
				for name, listed := range map[string][]*externalapi.DomainTransaction{
					"sending": inPool[position].Sending, "receiving": inPool[position].Receiving,
				} {
					if got := len(listed); got != len(spends) {
						t.Fatalf("includeOrphanPool=%t: %s lists %d transactions for the address at position %d, want %d",
							includeOrphanPool, name, got, position, len(spends))
					}
				}
				for _, spend := range spends {
					found := false
					for _, listed := range inPool[position].Sending {
						if consensushashing.TransactionID(listed).Equal(consensushashing.TransactionID(spend)) {
							found = true
						}
					}
					if !found {
						t.Fatalf("includeOrphanPool=%t: pending spend %s is not listed", includeOrphanPool, consensushashing.TransactionID(spend))
					}
				}
			}
			if len(inPool[1].Sending)+len(inPool[1].Receiving) != 0 {
				t.Fatalf("includeOrphanPool=%t: an unrelated script lists transactions", includeOrphanPool)
			}
			if inPool[0].Sending[0] == spends[0] || inPool[0].Sending[0] == spends[1] {
				t.Fatalf("a pool transaction was returned without being cloned")
			}
		}
	})
}
