package ghostdagmanager_test

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
)

// TestVirtualColorsLikeABlockOnTheSameParents guards against the k=0 collapse seen on the old mainnet
// on 2026-09-04: virtual is recolored on every update, an earlier version read its k back from the
// DynamicK it had stored on the previous update, and virtual's blue score then lagged the blocks built
// on the same parents, so bounded merge depth rejected the node's own blocks.
//
// Every block, virtual included, is colored with the DAGKnight rank of its own parents' conflict,
// computed afresh. This test recolors virtual many times over a wide DAG and checks that after each
// update a block mined on virtual's parents gets virtual's selected parent, rank, blue score and blues.
func TestVirtualColorsLikeABlockOnTheSameParents(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		factory := consensus.NewFactory()
		tc, teardown, err := factory.NewTestConsensus(consensusConfig, "TestVirtualColorsLikeABlockOnTheSameParents")
		if err != nil {
			t.Fatalf("NewTestConsensus: %+v", err)
		}
		defer teardown(false)

		tips := []*externalapi.DomainHash{consensusConfig.GenesisHash}
		for i := range 5 {
			var newTips []*externalapi.DomainHash
			for range 3 {
				blockHash, _, err := tc.AddBlock(tips, nil, nil)
				if err != nil {
					t.Fatalf("AddBlock at depth %d: %+v", i, err)
				}
				newTips = append(newTips, blockHash)
			}
			tips = newTips

			stagingArea := model.NewStagingArea()
			virtualData, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), stagingArea, model.VirtualBlockHash, false)
			if err != nil {
				t.Fatalf("GHOSTDAGDataStore.Get(virtual): %+v", err)
			}
			virtualParents, err := tc.DAGTopologyManager().Parents(stagingArea, model.VirtualBlockHash)
			if err != nil {
				t.Fatalf("Parents(virtual): %+v", err)
			}
			probe, _, err := tc.AddBlock(virtualParents, nil, nil)
			if err != nil {
				t.Fatalf("AddBlock on virtual's parents at depth %d: %+v", i, err)
			}
			probeData, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), model.NewStagingArea(), probe, false)
			if err != nil {
				t.Fatalf("GHOSTDAGDataStore.Get(probe): %+v", err)
			}
			if !probeData.SelectedParent().Equal(virtualData.SelectedParent()) ||
				probeData.DynamicK() != virtualData.DynamicK() ||
				probeData.BlueScore() != virtualData.BlueScore() ||
				len(probeData.MergeSetBlues()) != len(virtualData.MergeSetBlues()) {
				t.Fatalf("depth %d: virtual (selected parent %s, rank %d, blue score %d, %d blues) and a block on "+
					"its %d parents (selected parent %s, rank %d, blue score %d, %d blues) differ", i,
					virtualData.SelectedParent(), virtualData.DynamicK(), virtualData.BlueScore(),
					len(virtualData.MergeSetBlues()), len(virtualParents), probeData.SelectedParent(),
					probeData.DynamicK(), probeData.BlueScore(), len(probeData.MergeSetBlues()))
			}
			// The probe stays a side tip: the next layer is built on tips, and virtual merges both.
		}
	})
}
