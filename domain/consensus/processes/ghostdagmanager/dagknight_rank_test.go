package ghostdagmanager

import (
	"fmt"
	"math"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
)

// gdTestHardBits is a difficulty about 2^31 times gdTestBits: a block mined at it carries that much
// more work, and so that much more blue work, than one mined at gdTestBits.
const gdTestHardBits = 0x1d00ffff

// TestLowerRankWinsOverMoreBlueWork pins that the selected parent is DAGKnight's lowest-rank choice and
// never the blue-work choice. Two chains leave genesis: three easy blocks and two blocks billions of times
// harder. The hard chain has by far the most blue work - GHOSTDAG's rule, deepConflictChainParent, picks it -
// but DAGKnight counts blocks (the paper leaves block weight to the DAA, section 5.2), so the longer chain
// wins the UMC vote at a lower rank. A block on both tips must take the easy chain's tip as its selected
// parent, store the deciding rank as DynamicK, and be colored with that rank.
func TestLowerRankWinsOverMoreBlueWork(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		d := newGDTestDAG(seed, 18)
		easy := d.genesis
		for range 3 {
			easy = d.addBlock(t, easy)
		}
		d.bits = gdTestHardBits
		hard := d.genesis
		for range 2 {
			hard = d.addBlock(t, hard)
		}
		d.bits = 0

		if d.gd[*hard].BlueWork().Cmp(d.gd[*easy].BlueWork()) <= 0 {
			t.Fatalf("seed %d: the hard chain's tip has blue work %s, not above the easy chain's %s - the test "+
				"no longer separates the two rules", seed, d.gd[*hard].BlueWork(), d.gd[*easy].BlueWork())
		}
		byBlueWork, err := d.gm.deepConflictChainParent(nil, []*externalapi.DomainHash{easy, hard})
		if err != nil {
			t.Fatalf("seed %d: deepConflictChainParent: %+v", seed, err)
		}
		if !byBlueWork.Equal(hard) {
			t.Fatalf("seed %d: the blue-work rule chose %s, not the hard chain's tip %s", seed, byBlueWork, hard)
		}

		chosen, rank, err := d.gm.dagKnightChainParent(nil, []*externalapi.DomainHash{hard, easy})
		if err != nil {
			t.Fatalf("seed %d: dagKnightChainParent: %+v", seed, err)
		}
		if !chosen.Equal(easy) {
			t.Fatalf("seed %d: DAGKnight chose %s over the longer chain's tip %s: the selected parent followed "+
				"blue work, not rank", seed, chosen, easy)
		}
		if rank >= math.MaxUint8 {
			t.Fatalf("seed %d: a five-block conflict reported the saturated rank %d - it was not decided by "+
				"DAGKnight", seed, rank)
		}

		merge := d.addBlock(t, easy, hard)
		data := d.gd[*merge]
		if !data.SelectedParent().Equal(easy) {
			t.Fatalf("seed %d: GHOSTDAG selected %s, want DAGKnight's choice %s", seed, data.SelectedParent(), easy)
		}
		if int(data.DynamicK()) != rank {
			t.Fatalf("seed %d: DynamicK is %d, but the rank that decided the selected parent is %d", seed,
				data.DynamicK(), rank)
		}
		if len(data.MergeSetBlues()) > rank+1 {
			t.Fatalf("seed %d: %d merge set blues, but the block is colored with its rank %d, which allows "+
				"at most %d", seed, len(data.MergeSetBlues()), rank, rank+1)
		}
		wantBlues, wantReds := d.referenceColoring(t, merge)
		if !hashesEqual(data.MergeSetBlues(), wantBlues) || !hashesEqual(data.MergeSetReds(), wantReds) {
			t.Fatalf("seed %d: colored blues %v reds %v, the rank-%d reference gives blues %v reds %v", seed,
				hashSetString(data.MergeSetBlues()), hashSetString(data.MergeSetReds()), rank,
				hashSetString(wantBlues), hashSetString(wantReds))
		}
	}
}

// TestDynamicKIsTheDecidingRankOnRandomDAGs checks, for every block of honest networks with growing delay,
// that DynamicK is exactly the rank dagKnightChainParent returns for the block's parents, that the selected
// parent is that call's choice, and that no merge set has more blues than that rank allows.
func TestDynamicKIsTheDecidingRankOnRandomDAGs(t *testing.T) {
	for seed := int64(1); seed <= 12; seed++ {
		d := newGDTestDAG(seed, 18)
		d.simulateHonestNetwork(t, 60, 1+int(seed%6), gdTestMaxParents)
		for _, block := range d.blocks[1:] {
			data := d.gd[*block]
			chosen, rank, err := d.gm.dagKnightChainParent(nil, d.parents[*block])
			if err != nil {
				t.Fatalf("seed %d: dagKnightChainParent: %+v", seed, err)
			}
			if !data.SelectedParent().Equal(chosen) {
				t.Fatalf("seed %d block %s: selected parent %s, DAGKnight chooses %s", seed, block,
					data.SelectedParent(), chosen)
			}
			if int(data.DynamicK()) != min(rank, math.MaxUint8) {
				t.Fatalf("seed %d block %s: DynamicK %d, deciding rank %d", seed, block, data.DynamicK(), rank)
			}
			if rank < math.MaxUint8 && len(data.MergeSetBlues()) > rank+1 {
				t.Fatalf("seed %d block %s: %d merge set blues under rank %d", seed, block,
					len(data.MergeSetBlues()), rank)
			}
		}
	}
}

// BenchmarkCalculateRank measures the cost of Algorithm 3 (CalculateRank) over synthetic wide
// partitions: `size` blocks all mined directly on genesis (an antichain), so every block votes against
// every other and the k-loop runs to the saturated range. |G| = size+1 (genesis plus the tips).
// Reports ns/op, B/op and allocs/op for a cold (fresh memo) calculateRank call.
func BenchmarkCalculateRank(b *testing.B) {
	for _, size := range []int{25, 50, 100} {
		b.Run(fmt.Sprintf("G=%d", size+1), func(b *testing.B) {
			d := newGDTestDAG(42, 18)
			tips := make([]*externalapi.DomainHash, 0, size)
			for i := 0; i < size; i++ {
				tips = append(tips, d.addBlock(b, d.genesis))
			}
			G := append([]*externalapi.DomainHash{d.genesis}, tips...)
			g := d.genesis
			gm := d.gm
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				P := append([]*externalapi.DomainHash(nil), tips...)
				memo := newDAGKnightMemoForG(G)
				if _, err := gm.calculateRank(nil, P, G, g, memo); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkCalculateRankIncremental measures calculateRank with the incremental k-evaluation path
// (binary search + saturated precomputation) over the same synthetic wide partitions as
// BenchmarkCalculateRank.
func BenchmarkCalculateRankIncremental(b *testing.B) {
	for _, size := range []int{25, 50, 100} {
		b.Run(fmt.Sprintf("G=%d", size+1), func(b *testing.B) {
			d := newGDTestDAG(42, 18)
			tips := make([]*externalapi.DomainHash, 0, size)
			for i := 0; i < size; i++ {
				tips = append(tips, d.addBlock(b, d.genesis))
			}
			G := append([]*externalapi.DomainHash{d.genesis}, tips...)
			g := d.genesis
			gm := d.gm
			gm.useIncrementalCalculateRank = true
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				P := append([]*externalapi.DomainHash(nil), tips...)
				memo := newDAGKnightMemoForG(G)
				if _, err := gm.calculateRank(nil, P, G, g, memo); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// TestCalculateRankIncrementalMatchesLinear compares the incremental k-evaluation path against the
// original linear per-k path across random DAGs, adversarial forks, and |G| up to MaxKColouringSize.
// Every seed must produce identical ranks; a single discrepancy fails the test.
func TestCalculateRankIncrementalMatchesLinear(t *testing.T) {
	for seed := int64(1); seed <= 30; seed++ {
		d := newGDTestDAG(seed, externalapi.KType(6+seed%8))
		for i := 0; i < 8; i++ {
			var parents []*externalapi.DomainHash
			switch d.rng.Intn(4) {
			case 0:
				// wide antichain off genesis
				parents = []*externalapi.DomainHash{d.genesis}
			case 1:
				// chain extension
				parents = []*externalapi.DomainHash{d.blocks[len(d.blocks)-1]}
			case 2:
				// fork off a random earlier block
				parents = []*externalapi.DomainHash{d.blocks[d.rng.Intn(len(d.blocks))]}
			default:
				// two parents (merge) - ensure they are not ancestors of each other
				p1 := d.blocks[d.rng.Intn(len(d.blocks))]
				p2 := d.blocks[d.rng.Intn(len(d.blocks))]
				if p1.Equal(p2) || d.isAncestorOf(p1, p2) || d.isAncestorOf(p2, p1) {
					continue
				}
				parents = []*externalapi.DomainHash{p1, p2}
			}
			d.addBlock(t, parents...)
		}
		var tips []*externalapi.DomainHash
		for _, b := range d.blocks {
			if len(d.children[*b]) == 0 {
				tips = append(tips, b)
			}
		}
		if len(tips) < 2 || len(tips) > constants.MaxKColouringSize {
			continue
		}
		memo := newDAGKnightMemo()
		g, err := d.gm.latestCommonChainAncestor(nil, tips, memo)
		if err != nil {
			t.Fatalf("seed %d: LCA: %+v", seed, err)
		}
		G, _, err := d.gm.dagKnightRankWindow(nil, tips, newDAGKnightMemo())
		if err != nil {
			t.Fatalf("seed %d: window: %+v", seed, err)
		}
		if len(G) == 0 || len(G) > constants.MaxKColouringSize {
			continue
		}

		for _, tip := range tips {
			P := []*externalapi.DomainHash{tip}

			// Linear path
			d.gm.useIncrementalCalculateRank = false
			gotLinear, err := d.gm.calculateRank(nil, P, G, g, newDAGKnightMemoForG(G))
			if err != nil {
				t.Fatalf("seed %d tip %s: linear calculateRank: %+v", seed, tip, err)
			}

			// Incremental path
			d.gm.useIncrementalCalculateRank = true
			gotIncremental, err := d.gm.calculateRank(nil, P, G, g, newDAGKnightMemoForG(G))
			if err != nil {
				t.Fatalf("seed %d tip %s: incremental calculateRank: %+v", seed, tip, err)
			}

			if gotLinear != gotIncremental {
				t.Fatalf("seed %d tip %s (|G|=%d): linear rank=%d, incremental rank=%d - MISMATCH",
					seed, tip, len(G), gotLinear, gotIncremental)
			}
		}
	}
}

// TestCalculateRankIncrementalForks specifically exercises forked DAGs where multiple representatives
// compete and ranks fall in the middle of the k range (not at the extremes), where binary search and
// saturated precomputation matter most.
func TestCalculateRankIncrementalForks(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		d := newGDTestDAG(seed, externalapi.KType(12))
		// Build two competing chains off genesis
		chain1 := d.genesis
		for range 5 + int(seed%10) {
			chain1 = d.addBlock(t, chain1)
		}
		chain2 := d.genesis
		for range 3 + int(seed%7) {
			chain2 = d.addBlock(t, chain2)
		}
		// Merge them to create a fork resolution point
		merge := d.addBlock(t, chain1, chain2)
		// Extend both chains past the merge
		ext1 := merge
		for range 3 {
			ext1 = d.addBlock(t, ext1)
		}
		ext2 := merge
		for range 2 {
			ext2 = d.addBlock(t, ext2)
		}
		tips := []*externalapi.DomainHash{ext1, ext2}
		if len(tips) < 2 {
			continue
		}
		memo := newDAGKnightMemo()
		g, err := d.gm.latestCommonChainAncestor(nil, tips, memo)
		if err != nil {
			t.Fatalf("seed %d: LCA: %+v", seed, err)
		}
		G, _, err := d.gm.dagKnightRankWindow(nil, tips, newDAGKnightMemo())
		if err != nil {
			t.Fatalf("seed %d: window: %+v", seed, err)
		}
		if len(G) == 0 || len(G) > constants.MaxKColouringSize {
			continue
		}
		for _, tip := range tips {
			P := []*externalapi.DomainHash{tip}

			d.gm.useIncrementalCalculateRank = false
			gotLinear, err := d.gm.calculateRank(nil, P, G, g, newDAGKnightMemoForG(G))
			if err != nil {
				t.Fatalf("seed %d tip %s: linear: %+v", seed, tip, err)
			}

			d.gm.useIncrementalCalculateRank = true
			gotIncremental, err := d.gm.calculateRank(nil, P, G, g, newDAGKnightMemoForG(G))
			if err != nil {
				t.Fatalf("seed %d tip %s: incremental: %+v", seed, tip, err)
			}

			if gotLinear != gotIncremental {
				t.Fatalf("seed %d tip %s (|G|=%d): linear=%d incremental=%d - MISMATCH",
					seed, tip, len(G), gotLinear, gotIncremental)
			}
		}
	}
}
