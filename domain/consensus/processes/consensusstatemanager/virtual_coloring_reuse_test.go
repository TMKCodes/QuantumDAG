package consensusstatemanager_test

import (
	"reflect"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
)

// TestVirtualColoringMatchesItsParents pins that virtual's stored GHOSTDAG data is what coloring its stored parents
// from scratch gives. updateVirtual takes the coloring over from the bounded merge check when no parent was dropped
// after it, so data left from another parent set would show here. The blocks are two branches mined apart, which give
// virtual large merge sets and move its selected parent from one branch to the other.
func TestVirtualColoringMatchesItsParents(t *testing.T) {
	setup, carriers := mineInsertThroughputBlocks(t, 2, 10, 3)
	local := mineParallelBranch(t, "local", 1, setup, carriers, 30)
	synced := mineParallelBranch(t, "synced", 2, setup, carriers, 60)
	node, teardown := newInsertThroughputConsensus(t, "node")
	defer teardown(false)

	largestMergeSet := 0
	for _, blocks := range [][]*externalapi.DomainBlock{setup, local, synced} {
		for i, block := range blocks {
			if err := node.ValidateAndInsertBlock(block.Clone(), true, true); err != nil {
				t.Fatalf("block %d: %+v", i, err)
			}
			stored, err := node.GHOSTDAGDataStore().Get(node.DatabaseContext(), model.NewStagingArea(), model.VirtualBlockHash, false)
			if err != nil {
				t.Fatalf("virtual's GHOSTDAG data: %+v", err)
			}
			stagingArea := model.NewStagingArea()
			if err := node.GHOSTDAGManager().GHOSTDAG(stagingArea, model.VirtualBlockHash); err != nil {
				t.Fatalf("GHOSTDAG: %+v", err)
			}
			fresh, err := node.GHOSTDAGDataStore().Get(node.DatabaseContext(), stagingArea, model.VirtualBlockHash, false)
			if err != nil {
				t.Fatalf("virtual's fresh GHOSTDAG data: %+v", err)
			}
			if stored.BlueScore() != fresh.BlueScore() || stored.CompareBlueWork(fresh) != 0 ||
				stored.DynamicK() != fresh.DynamicK() || !stored.SelectedParent().Equal(fresh.SelectedParent()) ||
				!externalapi.HashesEqual(stored.MergeSetBlues(), fresh.MergeSetBlues()) ||
				!externalapi.HashesEqual(stored.MergeSetReds(), fresh.MergeSetReds()) ||
				!reflect.DeepEqual(stored.BluesAnticoneSizes(), fresh.BluesAnticoneSizes()) {
				t.Fatalf("after block %s virtual's stored coloring differs from coloring its parents again",
					consensushashing.BlockHash(block))
			}
			largestMergeSet = max(largestMergeSet, len(stored.MergeSetBlues())+len(stored.MergeSetReds()))
		}
	}
	if largestMergeSet < 25 {
		t.Fatalf("setup: virtual's largest merge set had %d blocks, so the branches never competed", largestMergeSet)
	}
}
