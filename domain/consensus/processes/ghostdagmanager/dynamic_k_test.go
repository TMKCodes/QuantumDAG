package ghostdagmanager_test

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
)

// TestVirtualKeepsColoringWithTheConfiguredK guards against the k=0 collapse seen on the old mainnet
// on 2026-09-04: virtual is recolored on every update, an earlier version read its K back from the
// DynamicK it had stored on the previous update, and a stored 0 let nothing but the selected parent be
// blue. Virtual's blue score then lagged the blocks built on the same parents, and bounded merge depth
// rejected the node's own blocks.
//
// Coloring now always uses the configured K; DynamicK records the DAGKnight rank that chose the chain
// parent, which is legitimately 0 when the parents do not conflict. This test recolors virtual many
// times over a wide DAG and checks it still colors more than its selected parent blue.
func TestVirtualKeepsColoringWithTheConfiguredK(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		factory := consensus.NewFactory()
		tc, teardown, err := factory.NewTestConsensus(consensusConfig, "TestVirtualKeepsColoringWithTheConfiguredK")
		if err != nil {
			t.Fatalf("NewTestConsensus: %+v", err)
		}
		defer teardown(false)

		// Build a small DAG with real width, so virtual is recolored repeatedly.
		tips := []*externalapi.DomainHash{consensusConfig.GenesisHash}
		for i := range 4 {
			var newTips []*externalapi.DomainHash
			for range 2 {
				blockHash, _, err := tc.AddBlock(tips, nil, nil)
				if err != nil {
					t.Fatalf("AddBlock at depth %d: %+v", i, err)
				}
				newTips = append(newTips, blockHash)
			}
			tips = newTips
		}

		// Virtual merging several parents must color more than just its selected parent blue. With a K
		// of 0 this is exactly 1.
		stagingArea := model.NewStagingArea()
		virtualGHOSTDAGData, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), stagingArea, model.VirtualBlockHash, false)
		if err != nil {
			t.Fatalf("GHOSTDAGDataStore.Get(virtual): %+v", err)
		}
		virtualParents, err := tc.DAGTopologyManager().Parents(stagingArea, model.VirtualBlockHash)
		if err != nil {
			t.Fatalf("Parents(virtual): %+v", err)
		}
		if len(virtualParents) > 1 && len(virtualGHOSTDAGData.MergeSetBlues()) == 1 {
			t.Fatalf("virtual has %d parents but only its selected parent is blue - this is the k=0 "+
				"collapse: blueScore advances by 1 per update however wide the DAG is, and bounded "+
				"merge depth loses every kosherizing block", len(virtualParents))
		}
	})
}
