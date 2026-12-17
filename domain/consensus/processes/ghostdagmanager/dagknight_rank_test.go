package ghostdagmanager

import (
	"fmt"
	"math"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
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
