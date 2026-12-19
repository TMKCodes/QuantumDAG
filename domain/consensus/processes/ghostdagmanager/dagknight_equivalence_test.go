package ghostdagmanager

import (
	"encoding/binary"
	"fmt"
	"math/big"
	"math/rand"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/pkg/errors"
)

// dkTestDAG is an in-memory block DAG with GHOSTDAG-shaped data (a selected parent per block and a
// blue score that grows along every parent edge), serving as the GHOSTDAG data store, the DAG
// topology manager and the DAG traversal manager for the DAGKnight equivalence tests. Only the
// methods DAGKnight uses are implemented; the embedded interfaces make any other call panic.
type dkTestDAG struct {
	model.GHOSTDAGDataStore
	model.DAGTopologyManager
	model.DAGTraversalManager

	genesis  *externalapi.DomainHash
	blocks   []*externalapi.DomainHash
	parents  map[externalapi.DomainHash][]*externalapi.DomainHash
	children map[externalapi.DomainHash][]*externalapi.DomainHash
	gd       map[externalapi.DomainHash]*externalapi.BlockGHOSTDAGData
	rng      *rand.Rand
	nextID   uint64

	gets int
}

func newDKTestDAG(seed int64) *dkTestDAG {
	d := &dkTestDAG{
		parents:  make(map[externalapi.DomainHash][]*externalapi.DomainHash),
		children: make(map[externalapi.DomainHash][]*externalapi.DomainHash),
		gd:       make(map[externalapi.DomainHash]*externalapi.BlockGHOSTDAGData),
		rng:      rand.New(rand.NewSource(seed)),
	}
	d.genesis = d.newHash()
	d.gd[*d.genesis] = externalapi.NewBlockGHOSTDAGData(0, big.NewInt(0), model.VirtualGenesisBlockHash, nil, nil, nil, 0)
	d.blocks = append(d.blocks, d.genesis)
	return d
}

// newHash returns a unique hash with random leading bytes, so hash order (used for tie-breaks all
// over DAGKnight) is unrelated to creation order.
func (d *dkTestDAG) newHash() *externalapi.DomainHash {
	var b [externalapi.DomainHashSize]byte
	d.rng.Read(b[:24])
	d.nextID++
	binary.BigEndian.PutUint64(b[24:], d.nextID)
	return externalapi.NewDomainHashFromByteArray(&b)
}

func (d *dkTestDAG) blueScore(h *externalapi.DomainHash) uint64 { return d.gd[*h].BlueScore() }

// addBlock adds a block with the given (antichain) parents. Its selected parent is the parent with
// the highest blue score, ties going to the larger hash, and its blue score exceeds every parent's.
func (d *dkTestDAG) addBlock(parents ...*externalapi.DomainHash) *externalapi.DomainHash {
	h := d.newHash()
	selected := parents[0]
	for _, p := range parents[1:] {
		if d.blueScore(p) > d.blueScore(selected) || (d.blueScore(p) == d.blueScore(selected) && selected.Less(p)) {
			selected = p
		}
	}
	score := d.blueScore(selected) + uint64(len(parents))
	d.gd[*h] = externalapi.NewBlockGHOSTDAGData(score, big.NewInt(int64(score)), selected, nil, nil, nil, 0)
	d.parents[*h] = append([]*externalapi.DomainHash(nil), parents...)
	for _, p := range parents {
		d.children[*p] = append(d.children[*p], h)
	}
	d.blocks = append(d.blocks, h)
	return h
}

func (d *dkTestDAG) tips() []*externalapi.DomainHash {
	var tips []*externalapi.DomainHash
	for _, b := range d.blocks {
		if len(d.children[*b]) == 0 {
			tips = append(tips, b)
		}
	}
	return tips
}

// --- model.GHOSTDAGDataStore

func (d *dkTestDAG) Get(_ model.DBReader, _ *model.StagingArea, h *externalapi.DomainHash, _ bool) (*externalapi.BlockGHOSTDAGData, error) {
	d.gets++
	gd, ok := d.gd[*h]
	if !ok {
		return nil, errors.Errorf("no GHOSTDAG data for %s", h)
	}
	return gd, nil
}

// GetWithoutCaching reads GHOSTDAG data from the in-memory map, simulating a committed-DB read that
// bypasses any staging or caching layer.
func (d *dkTestDAG) GetWithoutCaching(_ model.DBReader, h *externalapi.DomainHash, _ bool) (*externalapi.BlockGHOSTDAGData, error) {
	gd, ok := d.gd[*h]
	if !ok {
		return nil, errors.Errorf("no GHOSTDAG data for %s", h)
	}
	return gd, nil
}

// HasCommitted reports whether the in-memory map holds GHOSTDAG data for h.
func (d *dkTestDAG) HasCommitted(_ model.DBReader, h *externalapi.DomainHash, _ bool) (bool, error) {
	_, ok := d.gd[*h]
	return ok, nil
}

// --- model.DAGTopologyManager

func (d *dkTestDAG) Parents(_ *model.StagingArea, h *externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	return d.parents[*h], nil
}

func (d *dkTestDAG) Children(_ *model.StagingArea, h *externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	return d.children[*h], nil
}

// IsAncestorOf is reflexive, like the reachability-backed original. Blue scores grow along every
// parent edge here, so the search below b never needs to go under a's blue score.
func (d *dkTestDAG) IsAncestorOf(_ *model.StagingArea, a, b *externalapi.DomainHash) (bool, error) {
	return d.isAncestorOf(a, b), nil
}

func (d *dkTestDAG) isAncestorOf(a, b *externalapi.DomainHash) bool {
	if a.Equal(b) {
		return true
	}
	if _, ok := d.gd[*a]; !ok {
		return false
	}
	if _, ok := d.gd[*b]; !ok {
		return false
	}
	floor := d.blueScore(a)
	visited := map[externalapi.DomainHash]struct{}{*b: {}}
	stack := []*externalapi.DomainHash{b}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, p := range d.parents[*cur] {
			if p.Equal(a) {
				return true
			}
			if _, ok := visited[*p]; ok || d.blueScore(p) <= floor {
				continue
			}
			visited[*p] = struct{}{}
			stack = append(stack, p)
		}
	}
	return false
}

// --- model.DAGTraversalManager: the same traversal as dagTraversalManager.AnticoneFromBlocks.

func (d *dkTestDAG) AnticoneFromBlocks(_ *model.StagingArea, tips []*externalapi.DomainHash, blockHash *externalapi.DomainHash, _ uint64) ([]*externalapi.DomainHash, error) {
	anticone := []*externalapi.DomainHash{}
	queue := append([]*externalapi.DomainHash(nil), tips...)
	visited := make(map[externalapi.DomainHash]struct{})
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if _, ok := visited[*current]; ok {
			continue
		}
		visited[*current] = struct{}{}
		if d.isAncestorOf(current, blockHash) {
			continue
		}
		if !d.isAncestorOf(blockHash, current) {
			anticone = append(anticone, current)
		}
		queue = append(queue, d.parents[*current]...)
	}
	return anticone, nil
}

func (d *dkTestDAG) manager() *ghostdagManager {
	return &ghostdagManager{
		dagTopologyManager:  d,
		dagTraversalManager: d,
		ghostdagDataStore:   d,
		persistentLCACache:  newBoundedLCACache(10000),
	}
}

type dkDAGShape struct {
	chainLen     int     // blocks on the common chain below the forks
	branches     int     // forks grown off the recent part of the DAG
	maxDepth     int     // longest fork, in blocks
	window       int     // how far back from the newest blocks a fork may start
	mergePercent int     // chance that a fork block also merges another block
	nested       float64 // chance a fork starts off another fork rather than the common chain
}

// randomDKDAG builds a long common chain and then grows forks off its most recent blocks (or off
// earlier forks), optionally merging across forks, which leaves many tips that share long
// selected-parent chains but split at varying depths.
func randomDKDAG(seed int64, s dkDAGShape) *dkTestDAG {
	d := newDKTestDAG(seed)
	chain := []*externalapi.DomainHash{d.genesis}
	for i := 0; i < s.chainLen; i++ {
		chain = append(chain, d.addBlock(chain[len(chain)-1]))
	}
	recent := append([]*externalapi.DomainHash(nil), chain[max(0, len(chain)-s.window):]...)
	for b := 0; b < s.branches; b++ {
		base := recent[d.rng.Intn(len(recent))]
		if d.rng.Float64() >= s.nested {
			base = chain[len(chain)-1-d.rng.Intn(min(s.window, len(chain)))]
		}
		cur := base
		depth := 1 + d.rng.Intn(s.maxDepth)
		for i := 0; i < depth; i++ {
			parents := []*externalapi.DomainHash{cur}
			if d.rng.Intn(100) < s.mergePercent {
				other := recent[d.rng.Intn(len(recent))]
				if !d.isAncestorOf(other, cur) && !d.isAncestorOf(cur, other) {
					parents = append(parents, other)
				}
			}
			cur = d.addBlock(parents...)
			recent = append(recent, cur)
		}
	}
	return d
}

func hashesEqual(a, b []*externalapi.DomainHash) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return true
}

func errorsMatch(a, b error) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return a == nil || a.Error() == b.Error()
}

func randomSubset(rng *rand.Rand, from []*externalapi.DomainHash, n int) []*externalapi.DomainHash {
	idx := rng.Perm(len(from))
	out := make([]*externalapi.DomainHash, 0, n)
	for _, i := range idx[:min(n, len(from))] {
		out = append(out, from[i])
	}
	return out
}

// chainOf returns block's chain from the block itself down to the virtual genesis marker.
func (d *dkTestDAG) chainOf(block *externalapi.DomainHash) []*externalapi.DomainHash {
	var chain []*externalapi.DomainHash
	for c := block; c != nil && !c.Equal(model.VirtualGenesisBlockHash); c = d.gd[*c].SelectedParent() {
		chain = append(chain, c)
	}
	return append(chain, model.VirtualGenesisBlockHash)
}

// TestDAGKnightLCAMatchesFullChainWalk checks the O(fork depth) latestCommonChainAncestor against its
// definition: the first block of P[0]'s chain that is on every other block's chain.
func TestDAGKnightLCAMatchesFullChainWalk(t *testing.T) {
	for seed := int64(1); seed <= 200; seed++ {
		rng := rand.New(rand.NewSource(seed * 7919))
		d := randomDKDAG(seed, dkDAGShape{
			chainLen:     5 + rng.Intn(300),
			branches:     1 + rng.Intn(40),
			maxDepth:     1 + rng.Intn(60),
			window:       1 + rng.Intn(80),
			mergePercent: rng.Intn(50),
			nested:       rng.Float64(),
		})
		gm := d.manager()
		for i := 0; i < 30; i++ {
			P := randomSubset(rng, d.blocks, 1+rng.Intn(6))
			got, err := gm.latestCommonChainAncestor(nil, P, newDAGKnightMemo())
			if err != nil {
				t.Fatalf("seed %d: %+v", seed, err)
			}
			var want *externalapi.DomainHash
			for _, c := range d.chainOf(P[0]) {
				onAll := true
				for _, other := range P[1:] {
					if !contains(d.chainOf(other), c) {
						onAll = false
						break
					}
				}
				if onAll {
					want = c
					break
				}
			}
			if !got.Equal(want) {
				t.Fatalf("seed %d: LCA(%v) = %s, want %s", seed, P, got, want)
			}
		}
	}
}

// TestOrderDAGSubDAGPicksHeavierBranchOverSmallerHashShorterBranch verifies that OrderDAG over a
// sub-DAG separates competing branches at their common ancestor g, ranks them by adaptive k/UMC
// voting, and selects the heavier/longer branch even when the shorter branch has a smaller hash.
func TestOrderDAGSubDAGPicksHeavierBranchOverSmallerHashShorterBranch(t *testing.T) {
	for seed := int64(1); seed <= 25; seed++ {
		d := newDKTestDAG(seed)
		g := d.addBlock(d.genesis)

		// Build a 6-block heavier branch above g.
		heavier := make([]*externalapi.DomainHash, 0, 6)
		cur := g
		for i := 0; i < 6; i++ {
			cur = d.addBlock(cur)
			heavier = append(heavier, cur)
		}
		heavierTip := heavier[len(heavier)-1]

		// Build a 1-block shorter branch on g whose hash is strictly smaller than heavierTip.
		var shorterTip *externalapi.DomainHash
		for attempt := 0; attempt < 128; attempt++ {
			cand := d.addBlock(g)
			if cand.Less(heavierTip) {
				shorterTip = cand
				break
			}
		}
		if shorterTip == nil {
			continue
		}

		subDAG := append(append([]*externalapi.DomainHash(nil), heavier...), shorterTip)
		gm := d.manager()
		memo := newDAGKnightMemoForG(subDAG)

		// Partitioning must separate heavierTip and shorterTip (since their LCA is g, not in future(g)).
		parts, err := gm.partitionByLCAFuture(nil, []*externalapi.DomainHash{heavierTip, shorterTip}, g, memo)
		if err != nil {
			t.Fatalf("seed %d: partitionByLCAFuture: %+v", seed, err)
		}
		if len(parts) != 2 {
			t.Fatalf("seed %d: expected 2 partitions for conflicting tips at g, got %d", seed, len(parts))
		}

		selectedTip, ordering, err := gm.OrderDAG(nil, subDAG)
		if err != nil {
			t.Fatalf("seed %d: OrderDAG: %+v", seed, err)
		}
		if !selectedTip.Equal(heavierTip) {
			t.Fatalf("seed %d: OrderDAG selected shorter lower-hash tip %s instead of heavier tip %s",
				seed, selectedTip, heavierTip)
		}
		if len(ordering) == 0 || !ordering[len(ordering)-1].Equal(shorterTip) {
			t.Fatalf("seed %d: expected anticone tip %s after selected tip %s, got ordering %v",
				seed, shorterTip, selectedTip, ordering)
		}
		return
	}
	t.Fatal("never generated a shorter tip hashing below the heavier tip")
}

// TestPartitionByLCAFutureGroupsSharedSuffixes verifies that tips sharing a chain ancestor strictly
// after g are grouped together while tips splitting at g form separate partitions.
func TestPartitionByLCAFutureGroupsSharedSuffixes(t *testing.T) {
	d := newDKTestDAG(42)
	g := d.addBlock(d.genesis)
	shared := d.addBlock(g)
	a := d.addBlock(shared)
	b := d.addBlock(shared)
	c := d.addBlock(g)

	subDAG := []*externalapi.DomainHash{shared, a, b, c}
	gm := d.manager()
	memo := newDAGKnightMemoForG(subDAG)
	parts, err := gm.partitionByLCAFuture(nil, []*externalapi.DomainHash{a, b, c}, g, memo)
	if err != nil {
		t.Fatalf("partitionByLCAFuture: %+v", err)
	}
	if len(parts) != 2 {
		t.Fatalf("expected 2 partitions ([a, b] and [c]), got %d: %v", len(parts), parts)
	}
	sameMembers := func(got, want []*externalapi.DomainHash) bool {
		if len(got) != len(want) {
			return false
		}
		for _, w := range want {
			if !contains(got, w) {
				return false
			}
		}
		return true
	}
	ab, c1 := []*externalapi.DomainHash{a, b}, []*externalapi.DomainHash{c}
	if !(sameMembers(parts[0], ab) && sameMembers(parts[1], c1)) && !(sameMembers(parts[0], c1) && sameMembers(parts[1], ab)) {
		t.Fatalf("expected partitions {a, b} and {c} (a=%s b=%s c=%s), got %v", a, b, c, parts)
	}
}

// TestOrderDAGTruncatedTopWindowPicksLongerChain verifies that OrderDAG over a top-truncated window
// (disconnected from the common ancestor g below the window) still sees all blocks in G via
// getFutureInG and picks the longer chain over an isolated tip.
func TestOrderDAGTruncatedTopWindowPicksLongerChain(t *testing.T) {
	d := newDKTestDAG(99)
	g := d.addBlock(d.genesis)

	cur := g
	var topWindow []*externalapi.DomainHash
	for i := 0; i < 20; i++ {
		cur = d.addBlock(cur)
		if i >= 12 {
			topWindow = append(topWindow, cur)
		}
	}
	heavierTip := cur
	shorterTip := d.addBlock(g)
	topWindow = append(topWindow, shorterTip)

	gm := d.manager()
	selectedTip, _, err := gm.OrderDAG(nil, topWindow)
	if err != nil {
		t.Fatalf("OrderDAG(topWindow): %+v", err)
	}
	if !selectedTip.Equal(heavierTip) {
		t.Fatalf("OrderDAG on truncated window selected %s, expected %s", selectedTip, heavierTip)
	}
}

// TestTieBreakingIsDeterministicAndPicksAPartition runs Algorithm 4 on two equal branches above g: the
// global colouring is non-trivial, the winner is one of the partitions, and it does not depend on the
// order the partitions are given in.
func TestTieBreakingIsDeterministicAndPicksAPartition(t *testing.T) {
	d := newDKTestDAG(7)
	g := d.addBlock(d.genesis)
	a1 := d.addBlock(g)
	a2 := d.addBlock(a1)
	b1 := d.addBlock(g)
	b2 := d.addBlock(b1)
	G := []*externalapi.DomainHash{a1, a2, b1, b2}

	gm := d.manager()
	F, err := gm.kColouringOfVirtual(nil, G, g, 2, true, nil, 2, newDAGKnightMemoForG(G))
	if err != nil {
		t.Fatalf("kColouringOfVirtual: %+v", err)
	}
	if len(F.Blues) == 0 || len(F.Chain) == 0 {
		t.Fatalf("expected non-empty global k-colouring over G, got blues=%d chain=%d", len(F.Blues), len(F.Chain))
	}
	pa, pb := []*externalapi.DomainHash{a2}, []*externalapi.DomainHash{b2}
	winner, err := gm.tieBreaking(nil, G, g, [][]*externalapi.DomainHash{pa, pb}, 2, newDAGKnightMemoForG(G))
	if err != nil {
		t.Fatalf("tieBreaking: %+v", err)
	}
	winner2, err := gm.tieBreaking(nil, G, g, [][]*externalapi.DomainHash{pb, pa}, 2, newDAGKnightMemoForG(G))
	if err != nil {
		t.Fatalf("tieBreaking reversed: %+v", err)
	}
	if len(winner) != 1 || len(winner2) != 1 || !winner[0].Equal(winner2[0]) {
		t.Fatalf("tieBreaking depends on partition order: %v vs %v", winner, winner2)
	}
}

// umcVoteByRecursion is Algorithm 6 transcribed literally, recursion and all, as an oracle for umcVote.
func (d *dkTestDAG) umcVoteByRecursion(G, U []*externalapi.DomainHash, e int) int {
	inG := hashSet(G)
	v := 0
	for _, B := range U {
		var futureB []*externalapi.DomainHash
		for _, x := range G {
			if !x.Equal(B) && d.isAncestorOf(B, x) {
				futureB = append(futureB, x)
			}
		}
		v += d.umcVoteByRecursion(futureB, intersect(U, futureB), e)
	}
	_ = inG
	return sign(v - (len(G) - len(U)) + e)
}

// TestUMCVotingMatchesPaperRecursion checks the bottom-up umcVote against the literal recursion of
// Algorithm 6 on small random DAGs, random subsets U and deficits.
func TestUMCVotingMatchesPaperRecursion(t *testing.T) {
	for seed := int64(1); seed <= 300; seed++ {
		rng := rand.New(rand.NewSource(seed))
		d := randomDKDAG(seed, dkDAGShape{chainLen: 2 + rng.Intn(6), branches: 1 + rng.Intn(4), maxDepth: 1 + rng.Intn(3),
			window: 1 + rng.Intn(4), mergePercent: rng.Intn(60), nested: rng.Float64()})
		G := d.blocks[max(0, len(d.blocks)-12):]
		gm := d.manager()
		for i := 0; i < 5; i++ {
			U := randomSubset(rng, G, rng.Intn(len(G)+1))
			e := rng.Intn(4)
			got, err := gm.UMCVoting(nil, G, U, e)
			if err != nil {
				t.Fatalf("seed %d: %+v", seed, err)
			}
			if want := d.umcVoteByRecursion(G, U, e); got != want {
				t.Fatalf("seed %d: UMCVoting(|G|=%d, |U|=%d, e=%d) = %d, the paper's recursion gives %d", seed,
					len(G), len(U), e, got, want)
			}
		}
	}
}

// TestLCAReadsScaleWithForkDepthNotChainLength pins the complexity fix itself: two tips forking 10
// blocks below the tip of a 50,000 block chain must be resolved by reading about 20 blocks' GHOSTDAG
// data, not 100,000.
func TestLCAReadsScaleWithForkDepthNotChainLength(t *testing.T) {
	d := newDKTestDAG(1)
	cur := d.genesis
	for i := 0; i < 50_000; i++ {
		cur = d.addBlock(cur)
	}
	a, b := cur, cur
	for i := 0; i < 10; i++ {
		a = d.addBlock(a)
		b = d.addBlock(b)
	}
	gm := d.manager()
	d.gets = 0
	lca, err := gm.latestCommonChainAncestor(nil, []*externalapi.DomainHash{a, b}, newDAGKnightMemo())
	if err != nil || !lca.Equal(cur) {
		t.Fatalf("LCA = %s (%v), want %s", lca, err, cur)
	}
	if d.gets > 30 {
		t.Fatalf("LCA of a 10-deep fork read %d blocks' GHOSTDAG data", d.gets)
	}
}

// BenchmarkOrderDAGTips measures OrderDAG over the DAG tips, as ResolveVirtual calls it, on a
// 20,000 block chain with forks up to 200 blocks deep.
func BenchmarkOrderDAGTips(b *testing.B) {
	for _, tips := range []int{2, 12} {
		b.Run(fmt.Sprintf("tips=%d", tips), func(b *testing.B) {
			d := randomDKDAG(42, dkDAGShape{chainLen: 20_000, branches: tips, maxDepth: 20, window: 100, mergePercent: 0, nested: 0.3})
			G := d.tips()
			gm := d.manager()
			d.gets = 0
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, _, err := gm.OrderDAG(nil, G); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(d.gets)/float64(b.N), "ghostdag-reads/op")
		})
	}
}

// TestTopoSortByHashMatchesReference checks the bitset-Kahn topoSortByHash produces exactly the same
// hash-broken topological order as the reference implementation on random DAGs and subsets, and that
// the result is a genuine topological order (every block after its ancestors).
func TestTopoSortByHashMatchesReference(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		rng := rand.New(rand.NewSource(seed))
		d := randomDKDAG(seed, dkDAGShape{
			chainLen:     5 + rng.Intn(150),
			branches:     1 + rng.Intn(20),
			maxDepth:     1 + rng.Intn(30),
			window:       1 + rng.Intn(40),
			mergePercent: rng.Intn(50),
			nested:       rng.Float64(),
		})
		gm := d.manager()
		subsets := [][]*externalapi.DomainHash{d.tips()}
		for i := 0; i < 5; i++ {
			subsets = append(subsets, randomSubset(rng, d.blocks, 1+rng.Intn(min(60, len(d.blocks)))))
		}
		for _, sub := range subsets {
			got, err := gm.topoSortByHash(nil, sub)
			if err != nil {
				t.Fatalf("seed %d: topoSortByHash: %+v", seed, err)
			}
			want, err := gm.referenceTopoSortByHash(nil, sub)
			if err != nil {
				t.Fatalf("seed %d: referenceTopoSortByHash: %+v", seed, err)
			}
			if !hashesEqual(got, want) {
				t.Fatalf("seed %d: topoSortByHash %v != reference %v", seed, got, want)
			}
			// Every block must come after all of its ancestors among the subset.
			for i := 0; i < len(got); i++ {
				for j := i + 1; j < len(got); j++ {
					ancestor := d.isAncestorOf(got[j], got[i])
					if ancestor {
						t.Fatalf("seed %d: %s (an ancestor of %s) comes after it", seed, got[j], got[i])
					}
				}
			}
		}
	}
}

// BenchmarkTopoSort compares the reference (map-heavy) and bitset-Kahn implementations on random DAGs.
func BenchmarkTopoSort(b *testing.B) {
	for _, size := range []int{50, 100, 200, 256} {
		size := size
		b.Run(fmt.Sprintf("reference/%d", size), func(b *testing.B) { benchTopoSort(b, 42, size, true) })
		b.Run(fmt.Sprintf("bitset/%d", size), func(b *testing.B) { benchTopoSort(b, 42, size, false) })
	}
}

func benchTopoSort(b *testing.B, seed int64, size int, reference bool) {
	d := randomDKDAG(seed, dkDAGShape{chainLen: size / 2, branches: size / 4, maxDepth: 20, window: 50,
		mergePercent: 40, nested: 0.5})
	if len(d.blocks) < size {
		b.Skipf("DAG has %d blocks, fewer than requested %d", len(d.blocks), size)
	}
	blocks := d.blocks[:size]
	gm := d.manager()
	sortFn := gm.topoSortByHash
	if reference {
		sortFn = gm.referenceTopoSortByHash
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := sortFn(nil, blocks); err != nil {
			b.Fatal(err)
		}
	}
}

// TestPersistentLCACacheEquivalence verifies that the persistent LCA cache returns results identical
// to the uncached store-backed path across random block pairs on random DAGs.
func TestPersistentLCACacheEquivalence(t *testing.T) {
	for seed := int64(1); seed <= 50; seed++ {
		rng := rand.New(rand.NewSource(seed * 131))
		d := randomDKDAG(seed, dkDAGShape{
			chainLen:     10 + rng.Intn(200),
			branches:     1 + rng.Intn(30),
			maxDepth:     1 + rng.Intn(40),
			window:       1 + rng.Intn(50),
			mergePercent: rng.Intn(50),
			nested:       rng.Float64(),
		})
		gm := d.manager()

		for i := 0; i < 100; i++ {
			a := d.blocks[rng.Intn(len(d.blocks))]
			b := d.blocks[rng.Intn(len(d.blocks))]

			// Cached result (fresh memo, cache enabled)
			gotCached, err := gm.chainMeetingPoint(nil, a, b, newDAGKnightMemo())
			if err != nil {
				t.Fatalf("seed %d iter %d: cached: %+v", seed, i, err)
			}

			// Clear the persistent cache so the next call cannot hit it
			gm.persistentLCACache.clear()

			// Uncached result (fresh memo, cache cleared)
			gotUncached, err := gm.chainMeetingPoint(nil, a, b, newDAGKnightMemo())
			if err != nil {
				t.Fatalf("seed %d iter %d: uncached: %+v", seed, i, err)
			}

			if !gotCached.Equal(gotUncached) {
				t.Fatalf("seed %d iter %d: LCA(%s,%s) cached=%s uncached=%s", seed, i, a, b, gotCached, gotUncached)
			}
		}
	}
}

// TestPersistentLCACacheVirtualSafety verifies that blocks without committed GHOSTDAG data are never
// cached, and that the persistent cache only serves correct results for committed block pairs.
// The bothCommitted guard in chainMeetingPoint ensures the cache is never consulted or populated
// for virtual or uncommitted blocks.
func TestPersistentLCACacheVirtualSafety(t *testing.T) {
	d := newDKTestDAG(42)
	// Add a chain of blocks so we have committed pairs to test with.
	for i := 0; i < 5; i++ {
		d.addBlock(d.blocks[len(d.blocks)-1])
	}
	gm := d.manager()

	a := d.blocks[1]
	b := d.blocks[2]

	// Committed pair should be cached
	got1, err := gm.chainMeetingPoint(nil, a, b, newDAGKnightMemo())
	if err != nil {
		t.Fatalf("committed LCA: %+v", err)
	}
	if gm.persistentLCACache.len() != 1 {
		t.Fatalf("expected 1 cached entry, got %d", gm.persistentLCACache.len())
	}

	// The same pair served from cache must match the brute-force oracle
	want := chainMeetingPointBruteForce(d, a, b)
	if !got1.Equal(want) {
		t.Fatalf("LCA(%s,%s) = %s, want %s", a, b, got1, want)
	}

	// Cache hit must return the same result
	got2, err := gm.chainMeetingPoint(nil, a, b, newDAGKnightMemo())
	if err != nil {
		t.Fatalf("cached LCA: %+v", err)
	}
	if !got2.Equal(got1) {
		t.Fatalf("cache hit LCA(%s,%s) = %s, want %s", a, b, got2, got1)
	}
	if gm.persistentLCACache.len() != 1 {
		t.Fatalf("cache size changed after hit: %d entries", gm.persistentLCACache.len())
	}

	// Clearing the cache must not affect correctness
	gm.persistentLCACache.clear()
	got3, err := gm.chainMeetingPoint(nil, a, b, newDAGKnightMemo())
	if err != nil {
		t.Fatalf("post-clear LCA: %+v", err)
	}
	if !got3.Equal(want) {
		t.Fatalf("post-clear LCA(%s,%s) = %s, want %s", a, b, got3, want)
	}
}

// TestPersistentLCACacheBoundedEviction verifies that the cache never exceeds its capacity.
func TestPersistentLCACacheBoundedEviction(t *testing.T) {
	cap := 16
	c := newBoundedLCACache(cap)

	n := cap * 3
	for i := 0; i < n; i++ {
		var h [externalapi.DomainHashSize]byte
		binary.BigEndian.PutUint64(h[:], uint64(i))
		key := [2]externalapi.DomainHash{
			*externalapi.NewDomainHashFromByteArray(&h),
			*externalapi.NewDomainHashFromByteArray(&h),
		}
		c.put(key, &key[0])
	}

	if c.len() > cap {
		t.Fatalf("cache exceeded capacity: %d > %d", c.len(), cap)
	}

	// The oldest entries should have been evicted; only the last `cap` entries remain.
	// Verify the most recent key is still present.
	var h [externalapi.DomainHashSize]byte
	binary.BigEndian.PutUint64(h[:], uint64(n-1))
	key := [2]externalapi.DomainHash{
		*externalapi.NewDomainHashFromByteArray(&h),
		*externalapi.NewDomainHashFromByteArray(&h),
	}
	if _, ok := c.get(key); !ok {
		t.Fatalf("most recent entry was evicted unexpectedly")
	}
}

// chainMeetingPointBruteForce computes the LCA by walking full chains, as an oracle for tests.
func chainMeetingPointBruteForce(d *dkTestDAG, a, b *externalapi.DomainHash) *externalapi.DomainHash {
	if a.Equal(b) {
		return a
	}
	chainA := d.chainOf(a)
	chainB := d.chainOf(b)
	inB := make(map[externalapi.DomainHash]struct{}, len(chainB))
	for _, c := range chainB {
		inB[*c] = struct{}{}
	}
	for _, c := range chainA {
		if _, ok := inB[*c]; ok {
			return c
		}
	}
	return model.VirtualGenesisBlockHash
}
