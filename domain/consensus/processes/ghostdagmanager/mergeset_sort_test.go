package ghostdagmanager

import (
	"math/rand"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// bruteForceMergeSet is past(parents) minus selectedParent and its past, from ancestor queries alone.
func bruteForceMergeSet(d *dkTestDAG, selectedParent *externalapi.DomainHash,
	parents []*externalapi.DomainHash,
) []*externalapi.DomainHash {
	var mergeSet []*externalapi.DomainHash
	for _, block := range d.blocks {
		if d.isAncestorOf(block, selectedParent) {
			continue
		}
		for _, parent := range parents {
			if d.isAncestorOf(block, parent) {
				mergeSet = append(mergeSet, block)
				break
			}
		}
	}
	return mergeSet
}

// TestTopoSortMergeSetByHashMatchesReference checks that sorting a merge set by its parent edges gives
// exactly the order the reachability-based reference gives, for the merge set of every block and of a
// virtual over all tips, including merge sets past the 256 blocks the bitset sort handles.
func TestTopoSortMergeSetByHashMatchesReference(t *testing.T) {
	sawLarge := false
	for seed := int64(1); seed <= 24; seed++ {
		rng := rand.New(rand.NewSource(seed))
		shape := dkDAGShape{
			chainLen:     5 + rng.Intn(60),
			branches:     1 + rng.Intn(20),
			maxDepth:     1 + rng.Intn(30),
			window:       1 + rng.Intn(40),
			mergePercent: rng.Intn(50),
			nested:       rng.Float64(),
		}
		if seed%4 == 0 {
			shape.branches, shape.maxDepth, shape.window = 30+rng.Intn(20), 20+rng.Intn(20), 40
		}
		d := randomDKDAG(seed, shape)
		gm := d.manager()

		type mergeSetCase struct {
			selectedParent *externalapi.DomainHash
			parents        []*externalapi.DomainHash
		}
		cases := []mergeSetCase{}
		for _, block := range d.blocks {
			if parents := d.parents[*block]; len(parents) > 1 {
				cases = append(cases, mergeSetCase{d.gd[*block].SelectedParent(), parents})
			}
		}
		tips := d.tips()
		for i := 0; i < 3; i++ {
			cases = append(cases, mergeSetCase{tips[rng.Intn(len(tips))], tips})
		}

		for _, c := range cases {
			mergeSet := bruteForceMergeSet(d, c.selectedParent, c.parents)
			if len(mergeSet) > maxMemoizedSubDAGBlocks {
				sawLarge = true
			}
			want, err := gm.referenceTopoSortByHash(nil, mergeSet)
			if err != nil {
				t.Fatalf("seed %d: referenceTopoSortByHash: %+v", seed, err)
			}
			rng.Shuffle(len(mergeSet), func(i, j int) { mergeSet[i], mergeSet[j] = mergeSet[j], mergeSet[i] })
			got, err := gm.topoSortMergeSetByHash(nil, mergeSet)
			if err != nil {
				t.Fatalf("seed %d: topoSortMergeSetByHash: %+v", seed, err)
			}
			if !hashesEqual(got, want) {
				t.Fatalf("seed %d: merge set of %d blocks: parent-edge order %v != reference %v",
					seed, len(mergeSet), got, want)
			}
			// The production path, from the merge set search to the sort.
			fromSearch, err := gm.mergeSetWithoutSelectedParent(nil, c.selectedParent, c.parents, 18)
			if err != nil {
				t.Fatalf("seed %d: mergeSetWithoutSelectedParent: %+v", seed, err)
			}
			if !hashesEqual(fromSearch, want) {
				t.Fatalf("seed %d: mergeSetWithoutSelectedParent %v != reference %v", seed, fromSearch, want)
			}
		}
	}
	if !sawLarge {
		t.Fatalf("no merge set exceeded %d blocks; the test no longer covers the large case", maxMemoizedSubDAGBlocks)
	}
}
