package consensusstatemanager_test

import (
	"math/rand"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
)

// TestVirtualSelectedParentIsDAGKnightsUTXOValidChoice checks, after every block of a DAG with competing forks, the
// invariant virtual resolution keeps with DAGKnight choosing chain parents: virtual's selected parent is UTXO-valid,
// and it is the block DAGKnight chooses among virtual's parents, which is what GHOSTDAG recolors virtual with.
func TestVirtualSelectedParentIsDAGKnightsUTXOValidChoice(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig,
			"TestVirtualSelectedParentIsDAGKnightsUTXOValidChoice")
		if err != nil {
			t.Fatalf("NewTestConsensus: %+v", err)
		}
		defer teardown(false)

		check := func(step int) {
			t.Helper()
			stagingArea := model.NewStagingArea()
			virtualGD, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), stagingArea, model.VirtualBlockHash, false)
			if err != nil {
				t.Fatalf("step %d: virtual GHOSTDAG data: %+v", step, err)
			}
			selectedParent := virtualGD.SelectedParent()
			status, err := tc.BlockStatusStore().Get(tc.DatabaseContext(), stagingArea, selectedParent)
			if err != nil {
				t.Fatalf("step %d: status of %s: %+v", step, selectedParent, err)
			}
			if status != externalapi.StatusUTXOValid {
				t.Fatalf("step %d: virtual's selected parent %s has status %s", step, selectedParent, status)
			}
			parents, err := tc.DAGTopologyManager().Parents(stagingArea, model.VirtualBlockHash)
			if err != nil {
				t.Fatalf("step %d: virtual parents: %+v", step, err)
			}
			chosen, err := tc.GHOSTDAGManager().ChooseSelectedParent(stagingArea, parents...)
			if err != nil {
				t.Fatalf("step %d: ChooseSelectedParent: %+v", step, err)
			}
			if !chosen.Equal(selectedParent) {
				t.Fatalf("step %d: virtual's selected parent is %s but DAGKnight chooses %s among its %d parents", step,
					selectedParent, chosen, len(parents))
			}
		}

		rng := rand.New(rand.NewSource(7))
		blocks := []*externalapi.DomainHash{consensusConfig.GenesisHash}
		for step := 0; step < 120; step++ {
			var parents []*externalapi.DomainHash
			switch {
			case step%15 == 14:
				tips, err := tc.Tips()
				if err != nil {
					t.Fatalf("Tips: %+v", err)
				}
				parents = tips
				if len(parents) > int(consensusConfig.MaxBlockParents) {
					parents = parents[:consensusConfig.MaxBlockParents]
				}
			default:
				// Extend a random recent block, which grows several competing forks.
				parents = []*externalapi.DomainHash{blocks[max(0, len(blocks)-1-rng.Intn(6))]}
			}
			block, _, err := tc.AddBlock(parents, nil, nil)
			if err != nil {
				t.Fatalf("step %d: AddBlock: %+v", step, err)
			}
			blocks = append(blocks, block)
			check(step)
		}
	})
}
