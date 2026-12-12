package ghostdagmanager

import (
	"math/rand"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// compareWindowIndex requires dagKnightChainParent to return the same chain parent, rank and error
// whether it answers the rank window's topology from a windowTopology or from the stores.
func compareWindowIndex(t *testing.T, gm *ghostdagManager, label string, candidates []*externalapi.DomainHash) {
	t.Helper()
	withIndex, withIndexRank, withIndexErr := gm.dagKnightChainParentWithWindowIndex(nil, candidates, true)
	fromStores, fromStoresRank, fromStoresErr := gm.dagKnightChainParentWithWindowIndex(nil, candidates, false)
	if !errorsMatch(withIndexErr, fromStoresErr) {
		t.Fatalf("%s: with the window index the error is %v, from the stores %v", label, withIndexErr, fromStoresErr)
	}
	if withIndexErr != nil {
		return
	}
	if !withIndex.Equal(fromStores) || withIndexRank != fromStoresRank {
		t.Fatalf("%s: with the window index DAGKnight chose %s at rank %d, from the stores %s at rank %d",
			label, withIndex, withIndexRank, fromStores, fromStoresRank)
	}
}

// TestWindowIndexMatchesStoresOnHonestNetworks compares the two on every block's parents and on random
// sets of tips of honest networks with growing delay, whose GHOSTDAG data - selected parents and the
// ranks stored as DynamicK - is what production GHOSTDAG computed.
func TestWindowIndexMatchesStoresOnHonestNetworks(t *testing.T) {
	for seed := int64(1); seed <= 8; seed++ {
		for _, delay := range []int{2, 6, 12, 24} {
			d := newGDTestDAG(seed, 18)
			d.simulateHonestNetwork(t, 120, delay, gdTestMaxParents)
			for _, block := range d.blocks[1:] {
				compareWindowIndex(t, d.gm, "block parents", d.parents[*block])
			}
			rng := rand.New(rand.NewSource(seed*1000 + int64(delay)))
			recent := d.blocks[max(1, len(d.blocks)-40):]
			for range 30 {
				compareWindowIndex(t, d.gm, "random candidates", randomSubset(rng, recent, 2+rng.Intn(6)))
			}
		}
	}
}

// TestWindowIndexMatchesStoresOnRandomForks compares the two on random fork shapes with merges, where
// the stored ranks (DynamicK) are random too, so Algorithm 5's line 9 branch is taken both ways.
func TestWindowIndexMatchesStoresOnRandomForks(t *testing.T) {
	shapes := []dkDAGShape{
		{chainLen: 30, branches: 6, maxDepth: 12, window: 8, mergePercent: 30, nested: 0.5},
		{chainLen: 20, branches: 12, maxDepth: 8, window: 12, mergePercent: 60, nested: 0.7},
		{chainLen: 10, branches: 20, maxDepth: 5, window: 20, mergePercent: 80, nested: 0.9},
	}
	for seed := int64(1); seed <= 10; seed++ {
		for _, shape := range shapes {
			d := randomDKDAG(seed, shape)
			rng := rand.New(rand.NewSource(seed))
			for _, block := range d.blocks {
				old := d.gd[*block]
				d.gd[*block] = externalapi.NewBlockGHOSTDAGData(old.BlueScore(), old.BlueWork(), old.SelectedParent(),
					old.MergeSetBlues(), old.MergeSetReds(), old.BluesAnticoneSizes(), externalapi.KType(rng.Intn(40)))
			}
			gm := d.manager()
			tips := d.tips()
			compareWindowIndex(t, gm, "all tips", tips)
			for range 20 {
				compareWindowIndex(t, gm, "random tips", randomSubset(rng, tips, 2+rng.Intn(5)))
			}
		}
	}
}

// TestWindowTopologyAncestryMatchesStores checks the index itself: for every pair of blocks of complete
// rank windows, its ancestry is the stores' (reflexive) ancestry.
func TestWindowTopologyAncestryMatchesStores(t *testing.T) {
	for seed := int64(1); seed <= 6; seed++ {
		d := newGDTestDAG(seed, 18)
		d.simulateHonestNetwork(t, 150, 16, gdTestMaxParents)
		checked := 0
		for _, block := range d.blocks[1:] {
			tips, err := d.gm.maximalBlocks(nil, d.parents[*block])
			if err != nil {
				t.Fatal(err)
			}
			if len(tips) < 2 {
				continue
			}
			window, complete, err := d.gm.dagKnightRankWindow(nil, tips, newDAGKnightMemo())
			if err != nil {
				t.Fatal(err)
			}
			if !complete {
				continue
			}
			memo := newDAGKnightMemoForG(window)
			g, err := d.gm.latestCommonChainAncestor(nil, tips, memo)
			if err != nil {
				t.Fatal(err)
			}
			memo.topology, err = d.gm.newWindowTopology(nil, memo, g)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range window {
				for _, b := range window {
					got, err := d.gm.isAncestorOfInWindow((*model.StagingArea)(nil), a, b, memo)
					if err != nil {
						t.Fatal(err)
					}
					if want := d.isAncestorOf(a, b); got != want {
						t.Fatalf("seed %d: window index says %s ancestor of %s is %t, the stores %t", seed, a, b, got, want)
					}
				}
			}
			checked++
		}
		if checked == 0 {
			t.Fatalf("seed %d: no complete window with a conflict was checked", seed)
		}
	}
}

// countingTopology counts the topology store reads DAGKnight makes.
type countingTopology struct {
	model.DAGTopologyManager
	reads int
}

func (c *countingTopology) Parents(s *model.StagingArea, h *externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	c.reads++
	return c.DAGTopologyManager.Parents(s, h)
}

func (c *countingTopology) Children(s *model.StagingArea, h *externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	c.reads++
	return c.DAGTopologyManager.Children(s, h)
}

func (c *countingTopology) IsAncestorOf(s *model.StagingArea, a, b *externalapi.DomainHash) (bool, error) {
	c.reads++
	return c.DAGTopologyManager.IsAncestorOf(s, a, b)
}

// BenchmarkDAGKnightChainParentWideConflict times dagKnightChainParent over every block of an honest
// network with a long delay, where conflicts are wide and ranks reach the hundreds - the regime in which
// a node falls behind a 10 BPS network - and reports the topology store reads per call. On a node each
// read goes through the reachability or relations store; the in-memory DAG here makes them almost free,
// so the reads are the number to watch.
func BenchmarkDAGKnightChainParentWideConflict(b *testing.B) {
	for _, useWindowIndex := range []bool{true, false} {
		name := "window-index"
		if !useWindowIndex {
			name = "stores"
		}
		b.Run(name, func(b *testing.B) {
			d := newGDTestDAG(7, 18)
			d.simulateHonestNetwork(b, 300, 64, gdTestMaxParents)
			counter := &countingTopology{DAGTopologyManager: d}
			d.gm.dagTopologyManager = counter
			b.ResetTimer()
			calls := 0
			for b.Loop() {
				for _, block := range d.blocks[1:] {
					if _, _, err := d.gm.dagKnightChainParentWithWindowIndex(nil, d.parents[*block], useWindowIndex); err != nil {
						b.Fatal(err)
					}
					calls++
				}
			}
			b.ReportMetric(float64(counter.reads)/float64(calls), "store-reads/call")
		})
	}
}
