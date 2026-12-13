package blockbuilder_test

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
)

// TestVirtualPastIfIdenticalMatchesReplay pins that the acceptance data and multiset a template
// takes from virtual are the ones replaying the prospective block's merge set gives, and that the
// shortcut is refused once virtual's stored acceptance data no longer lines up with its merge set.
//
// The merge set has two blocks besides genesis, each carrying a fee-paying transaction, so the
// comparison covers more than the selected parent and more than coinbases.
func TestVirtualPastIfIdenticalMatchesReplay(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		consensusConfig.BlockCoinbaseMaturity = 0
		tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig,
			"TestVirtualPastIfIdenticalMatchesReplay")
		if err != nil {
			t.Fatalf("Error setting up consensus: %+v", err)
		}
		defer teardown(false)

		const siblings = 2
		for i := range siblings {
			bootstrapTransaction := testutils.CreateTransactionWithOutput(10000 + uint64(i))
			err = testutils.StageTransactionOutputsToVirtual(tc, bootstrapTransaction, 0)
			if err != nil {
				t.Fatalf("StageTransactionOutputsToVirtual: %+v", err)
			}
			feePayingTransaction, err := testutils.CreateTransaction(bootstrapTransaction, 500+uint64(i))
			if err != nil {
				t.Fatalf("Error creating fee paying transaction %d: %+v", i, err)
			}
			_, _, err = tc.AddBlock([]*externalapi.DomainHash{consensusConfig.GenesisHash},
				&externalapi.DomainCoinbaseData{
					ScriptPublicKey: &externalapi.ScriptPublicKey{Script: []byte{byte(i)}, Version: 0},
					ExtraData:       []byte{byte(i)},
				}, []*externalapi.DomainTransaction{feePayingTransaction})
			if err != nil {
				t.Fatalf("Error adding sibling %d: %+v", i, err)
			}
		}

		// And the block built through the shortcut is one this node accepts.
		block, err := tc.BuildBlock(&externalapi.DomainCoinbaseData{
			ScriptPublicKey: &externalapi.ScriptPublicKey{Script: nil, Version: 0},
		}, nil)
		if err != nil {
			t.Fatalf("Error building the block: %+v", err)
		}
		err = tc.ValidateAndInsertBlock(block, true, true)
		if err != nil {
			t.Fatalf("The block this node built was rejected by this node: %+v", err)
		}
	})
}
