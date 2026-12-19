package ghostdagmanager

import (
	"encoding/binary"
	"math"
	"math/big"
	"math/rand"
	"sort"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/pkg/errors"
)

// gdTestDAG is an in-memory block DAG on which the real GHOSTDAG manager colors every block as it is
// added. It serves as the GHOSTDAG data store, block header store, DAG topology manager and DAG
// traversal manager. Unlike dkTestDAG, whose GHOSTDAG data is synthetic, every selected parent, blue
// set, blue score and DAGKnight rank here is what production GHOSTDAG computed, so the coloring can be
// checked against a brute-force oracle (referenceColoring) written directly from the definition.
type gdTestDAG struct {
	model.GHOSTDAGDataStore
	model.DAGTopologyManager
	model.DAGTraversalManager

	gm       *ghostdagManager
	genesis  *externalapi.DomainHash
	blocks   []*externalapi.DomainHash
	parents  map[externalapi.DomainHash][]*externalapi.DomainHash
	children map[externalapi.DomainHash][]*externalapi.DomainHash
	past     map[externalapi.DomainHash]map[externalapi.DomainHash]struct{}
	gd       map[externalapi.DomainHash]*externalapi.BlockGHOSTDAGData
	headers  map[externalapi.DomainHash]externalapi.BlockHeader
	rng      *rand.Rand
	nextID   uint64
	// bits, if set, is the difficulty of the blocks added from now on; gdTestBits otherwise.
	bits uint32
}

const (
	gdTestBits = 0x207fffff
	// gdTestMaxParents is MaxBlockParents on every 10 BPS network.
	gdTestMaxParents = 16
)

func newGDTestDAG(seed int64, k externalapi.KType) *gdTestDAG {
	d := &gdTestDAG{
		parents:  make(map[externalapi.DomainHash][]*externalapi.DomainHash),
		children: make(map[externalapi.DomainHash][]*externalapi.DomainHash),
		past:     make(map[externalapi.DomainHash]map[externalapi.DomainHash]struct{}),
		gd:       make(map[externalapi.DomainHash]*externalapi.BlockGHOSTDAGData),
		headers:  make(map[externalapi.DomainHash]externalapi.BlockHeader),
		rng:      rand.New(rand.NewSource(seed)),
	}
	d.genesis = d.newHash()
	d.gd[*d.genesis] = externalapi.NewBlockGHOSTDAGData(0, big.NewInt(0), model.VirtualGenesisBlockHash, nil, nil, nil, 0)
	d.headers[*d.genesis] = d.header(nil)
	d.past[*d.genesis] = map[externalapi.DomainHash]struct{}{}
	d.blocks = append(d.blocks, d.genesis)
	d.gm = &ghostdagManager{
		dagTopologyManager:  d,
		dagTraversalManager: d,
		ghostdagDataStore:   d,
		headerStore:         gdTestHeaderStore{d: d},
		k:                   k,
		genesisHash:         d.genesis,
		persistentLCACache:  newBoundedLCACache(10000),
	}
	return d
}

func (d *gdTestDAG) newHash() *externalapi.DomainHash {
	var b [externalapi.DomainHashSize]byte
	d.rng.Read(b[:24])
	d.nextID++
	binary.BigEndian.PutUint64(b[24:], d.nextID)
	return externalapi.NewDomainHashFromByteArray(&b)
}

func (d *gdTestDAG) header(parents []*externalapi.DomainHash) externalapi.BlockHeader {
	bits := uint32(gdTestBits)
	if d.bits != 0 {
		bits = d.bits
	}
	return blockheader.NewImmutableBlockHeader(constants.BlockVersion, []externalapi.BlockLevelParents{parents},
		nil, nil, nil, 0, bits, 0, 0, 0, big.NewInt(0), nil)
}

// addBlock adds a block with the given parents, which must be an antichain (checkParentsIncest
// enforces that from genesis), and colors it with the production GHOSTDAG.
func (d *gdTestDAG) addBlock(t testing.TB, parents ...*externalapi.DomainHash) *externalapi.DomainHash {
	t.Helper()
	h := d.newHash()
	past := make(map[externalapi.DomainHash]struct{})
	for _, p := range parents {
		past[*p] = struct{}{}
		for a := range d.past[*p] {
			past[a] = struct{}{}
		}
	}
	for _, p := range parents {
		for _, q := range parents {
			if !p.Equal(q) && d.isAncestorOf(p, q) {
				t.Fatalf("addBlock: parent %s is an ancestor of parent %s", p, q)
			}
		}
	}
	d.past[*h] = past
	d.parents[*h] = append([]*externalapi.DomainHash(nil), parents...)
	for _, p := range parents {
		d.children[*p] = append(d.children[*p], h)
	}
	d.headers[*h] = d.header(parents)
	d.blocks = append(d.blocks, h)
	if err := d.gm.GHOSTDAG(nil, h); err != nil {
		t.Fatalf("GHOSTDAG(%s): %+v", h, err)
	}
	return h
}

func (d *gdTestDAG) isAncestorOf(a, b *externalapi.DomainHash) bool {
	if a.Equal(b) {
		return true
	}
	_, ok := d.past[*b][*a]
	return ok
}

func (d *gdTestDAG) inAnticone(a, b *externalapi.DomainHash) bool {
	return !d.isAncestorOf(a, b) && !d.isAncestorOf(b, a)
}

// --- model.GHOSTDAGDataStore

func (d *gdTestDAG) Get(_ model.DBReader, _ *model.StagingArea, h *externalapi.DomainHash, _ bool) (*externalapi.BlockGHOSTDAGData, error) {
	gd, ok := d.gd[*h]
	if !ok {
		return nil, errors.Wrapf(database.ErrNotFound, "no GHOSTDAG data for %s", h)
	}
	return gd, nil
}

// GetWithoutCaching reads GHOSTDAG data from the in-memory map, simulating a committed-DB read that
// bypasses any staging or caching layer.
func (d *gdTestDAG) GetWithoutCaching(_ model.DBReader, h *externalapi.DomainHash, _ bool) (*externalapi.BlockGHOSTDAGData, error) {
	gd, ok := d.gd[*h]
	if !ok {
		return nil, errors.Wrapf(database.ErrNotFound, "no GHOSTDAG data for %s", h)
	}
	return gd, nil
}

// HasCommitted reports whether the in-memory map holds GHOSTDAG data for h.
func (d *gdTestDAG) HasCommitted(_ model.DBReader, h *externalapi.DomainHash, _ bool) (bool, error) {
	_, ok := d.gd[*h]
	return ok, nil
}

func (d *gdTestDAG) Stage(_ *model.StagingArea, h *externalapi.DomainHash, gd *externalapi.BlockGHOSTDAGData, _ bool) {
	d.gd[*h] = gd
}

// gdTestHeaderStore is gdTestDAG's model.BlockHeaderStore: a separate type, because its method set
// overlaps model.GHOSTDAGDataStore's (Stage, CacheLen, ...) with different signatures.
type gdTestHeaderStore struct {
	model.BlockHeaderStore
	d *gdTestDAG
}

func (s gdTestHeaderStore) BlockHeader(_ model.DBReader, _ *model.StagingArea, h *externalapi.DomainHash) (externalapi.BlockHeader, error) {
	header, ok := s.d.headers[*h]
	if !ok {
		return nil, errors.Wrapf(database.ErrNotFound, "no header for %s", h)
	}
	return header, nil
}

// --- model.DAGTopologyManager

func (d *gdTestDAG) Parents(_ *model.StagingArea, h *externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	return d.parents[*h], nil
}

func (d *gdTestDAG) Children(_ *model.StagingArea, h *externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	return d.children[*h], nil
}

func (d *gdTestDAG) IsAncestorOf(_ *model.StagingArea, a, b *externalapi.DomainHash) (bool, error) {
	return d.isAncestorOf(a, b), nil
}

// --- model.DAGTraversalManager

func (d *gdTestDAG) AnticoneFromBlocks(_ *model.StagingArea, tips []*externalapi.DomainHash, blockHash *externalapi.DomainHash, _ uint64) ([]*externalapi.DomainHash, error) {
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

// blueSet returns the full blue set of block: its own merge set blues plus, recursively, the blue
// set of its selected parent. This is the set GHOSTDAG's k-cluster rule is stated over.
func (d *gdTestDAG) blueSet(block *externalapi.DomainHash) map[externalapi.DomainHash]struct{} {
	set := make(map[externalapi.DomainHash]struct{})
	for current := block; current != nil && !current.Equal(model.VirtualGenesisBlockHash); {
		gd := d.gd[*current]
		for _, blue := range gd.MergeSetBlues() {
			set[*blue] = struct{}{}
		}
		if current.Equal(d.genesis) {
			set[*current] = struct{}{}
			break
		}
		current = gd.SelectedParent()
	}
	return set
}

func (d *gdTestDAG) blueAnticone(block *externalapi.DomainHash, blues map[externalapi.DomainHash]struct{}) int {
	n := 0
	for blue := range blues {
		if d.inAnticone(block, &blue) {
			n++
		}
	}
	return n
}

// colouringK returns the k a block is colored with: the DAGKnight rank its chain parent was chosen
// with (DynamicK), or the configured K when that rank saturated because the conflict was too deep for
// the rank window.
func (d *gdTestDAG) colouringK(block *externalapi.DomainHash) int {
	if rank := d.gd[*block].DynamicK(); rank < math.MaxUint8 {
		return int(rank)
	}
	return int(d.gm.k)
}

// referenceColoring colors block by brute force over explicit past sets, given the selected parent
// production stored for block and the block's own k (colouringK):
//
//	visiting the merge set in production's order, a candidate B becomes blue iff, with S the blue set
//	of the selected parent plus the selected parent plus the merge set blues accepted so far,
//	  (1) fewer than k+1 merge set blues (the selected parent included) were accepted so far,
//	  (2) |anticone(B) ∩ S| ≤ k, and
//	  (3) every b ∈ anticone(B) ∩ S has |anticone(b) ∩ S| < k, so adding B keeps it at most k.
//
// With one k for every block this is GHOSTDAG's k-cluster rule. With k the block's own rank, S was
// accepted under the ancestors' k and some b may already exceed this block's k; (3) then makes the
// candidate red. It shares nothing with production but the merge set order and the stored selected
// parents and ranks.
func (d *gdTestDAG) referenceColoring(t testing.TB, block *externalapi.DomainHash) (blues, reds []*externalapi.DomainHash) {
	t.Helper()
	gd := d.gd[*block]
	k := d.colouringK(block)
	selectedParent := gd.SelectedParent()
	mergeSet, err := d.gm.mergeSetWithoutSelectedParent(nil, selectedParent, d.parents[*block], d.gm.k)
	if err != nil {
		t.Fatalf("mergeSetWithoutSelectedParent: %+v", err)
	}
	S := d.blueSet(selectedParent)
	S[*selectedParent] = struct{}{}
	blues = []*externalapi.DomainHash{selectedParent}
	for _, candidate := range mergeSet {
		ok := len(blues) < k+1
		if ok && d.blueAnticone(candidate, S) > k {
			ok = false
		}
		if ok {
			for b := range S {
				if d.inAnticone(candidate, &b) && d.blueAnticone(&b, S) >= k {
					ok = false
					break
				}
			}
		}
		if ok {
			blues = append(blues, candidate)
			S[*candidate] = struct{}{}
		} else {
			reds = append(reds, candidate)
		}
	}
	return blues, reds
}

// simulateHonestNetwork adds n blocks, each of which sees every block except the ones mined in the
// last 0..maxDelay steps before it (a random delay per block), and points at the tips of what it sees,
// at most maxParents of them (highest blue work first). The visible set is a prefix of creation order,
// so it is past-closed and its tips form an antichain.
func (d *gdTestDAG) simulateHonestNetwork(t testing.TB, n, maxDelay, maxParents int) {
	t.Helper()
	for i := 0; i < n; i++ {
		visible := d.blocks[:max(1, len(d.blocks)-d.rng.Intn(maxDelay+1))]
		inVisible := make(map[externalapi.DomainHash]struct{}, len(visible))
		for _, b := range visible {
			inVisible[*b] = struct{}{}
		}
		var tips []*externalapi.DomainHash
		for _, b := range visible {
			hasVisibleChild := false
			for _, c := range d.children[*b] {
				if _, ok := inVisible[*c]; ok {
					hasVisibleChild = true
					break
				}
			}
			if !hasVisibleChild {
				tips = append(tips, b)
			}
		}
		sort.Slice(tips, func(i, j int) bool {
			return d.gm.Less(tips[j], d.gd[*tips[j]], tips[i], d.gd[*tips[i]])
		})
		if len(tips) > maxParents {
			tips = tips[:maxParents]
		}
		d.addBlock(t, tips...)
	}
}

func hashSetString(hashes []*externalapi.DomainHash) []string {
	out := make([]string, len(hashes))
	for i, h := range hashes {
		out[i] = h.String()[:8]
	}
	return out
}

// TestGHOSTDAGColoringMatchesRankColouringReference checks every block's production coloring against
// referenceColoring, with each block's own rank as its k, on honest networks of increasing delay and on a
// withheld attacker chain.
func TestGHOSTDAGColoringMatchesRankColouringReference(t *testing.T) {
	check := func(t *testing.T, name string, d *gdTestDAG) {
		t.Helper()
		for _, block := range d.blocks[1:] {
			gd := d.gd[*block]
			wantBlues, wantReds := d.referenceColoring(t, block)
			if !hashesEqual(gd.MergeSetBlues(), wantBlues) || !hashesEqual(gd.MergeSetReds(), wantReds) {
				t.Fatalf("%s: block %s (k=%d, %d parents): GHOSTDAG colored blues %v reds %v; the reference "+
					"gives blues %v reds %v", name, block, d.colouringK(block), len(d.parents[*block]),
					hashSetString(gd.MergeSetBlues()), hashSetString(gd.MergeSetReds()),
					hashSetString(wantBlues), hashSetString(wantReds))
			}
		}
	}

	// A small K, so merge sets often exceed it and the k-cluster checks decide real colorings.
	for seed := int64(1); seed <= 30; seed++ {
		d := newGDTestDAG(seed, externalapi.KType(2+seed%6))
		d.simulateHonestNetwork(t, 80, 1+int(seed%12), gdTestMaxParents)
		check(t, "honest", d)
	}

	// An attacker mines a private chain off genesis while the honest network builds a wide DAG, then
	// publishes it, and an honest block merges both.
	for seed := int64(1); seed <= 10; seed++ {
		d := newGDTestDAG(seed, 6)
		d.simulateHonestNetwork(t, 40, 3, gdTestMaxParents)
		attacker := d.genesis
		for range 12 {
			attacker = d.addBlock(t, attacker)
		}
		tips := []*externalapi.DomainHash{attacker}
		for _, b := range d.blocks {
			if len(d.children[*b]) == 0 && !b.Equal(attacker) {
				tips = append(tips, b)
			}
		}
		d.addBlock(t, tips[:min(len(tips), gdTestMaxParents)]...)
		check(t, "withheld chain", d)
	}
}

// TestSelectedParentIsDAGKnightsChainParent checks that GHOSTDAG takes every block's selected parent,
// and the rank it stores as DynamicK, from dagKnightChainParent over the block's parents, and that a
// block whose parents do not conflict (a single parent) stores rank 0.
func TestSelectedParentIsDAGKnightsChainParent(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		d := newGDTestDAG(seed, 18)
		d.simulateHonestNetwork(t, 80, 1+int(seed%10), gdTestMaxParents)
		for _, block := range d.blocks[1:] {
			gd := d.gd[*block]
			want, rank, err := d.gm.dagKnightChainParent(nil, d.parents[*block])
			if err != nil {
				t.Fatalf("seed %d: dagKnightChainParent: %+v", seed, err)
			}
			if !gd.SelectedParent().Equal(want) || int(gd.DynamicK()) != rank {
				t.Fatalf("seed %d block %s: stored selected parent %s rank %d, DAGKnight picks %s rank %d", seed,
					block, gd.SelectedParent(), gd.DynamicK(), want, rank)
			}
			if len(d.parents[*block]) == 1 && gd.DynamicK() != 0 {
				t.Fatalf("seed %d block %s: single parent but rank %d", seed, block, gd.DynamicK())
			}
		}
	}
}

// TestGetSortedMergeSetIsTopological checks that the merge set order transactions are accepted in
// puts every block after its ancestors, starts with the selected parent, and holds exactly the merge
// set.
func TestGetSortedMergeSetIsTopological(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		d := newGDTestDAG(seed, 6)
		d.simulateHonestNetwork(t, 80, 2+int(seed%10), gdTestMaxParents)
		for _, block := range d.blocks[1:] {
			gd := d.gd[*block]
			sorted, err := d.gm.GetSortedMergeSet(nil, block)
			if err != nil {
				t.Fatalf("seed %d: GetSortedMergeSet: %+v", seed, err)
			}
			if len(sorted) != len(gd.MergeSetBlues())+len(gd.MergeSetReds()) || !sorted[0].Equal(gd.SelectedParent()) {
				t.Fatalf("seed %d block %s: sorted merge set %v does not start with the selected parent or has "+
					"the wrong size", seed, block, hashSetString(sorted))
			}
			for i := range sorted {
				for j := i + 1; j < len(sorted); j++ {
					if d.isAncestorOf(sorted[j], sorted[i]) {
						t.Fatalf("seed %d block %s: %s comes before its ancestor %s", seed, block, sorted[i], sorted[j])
					}
				}
			}
		}
	}
}

// TestDAGKnightPrefersTheHonestNetworkOverAWithheldChain lets an attacker mine a private chain off
// genesis that is longer than the honest selected chain but has far less of the DAG behind it, then
// merges both. DAGKnight must keep the honest tip as the chain parent, and GHOSTDAG must color the
// withheld chain red. (How many honest blocks stay blue is not checked: each block is colored with its
// own rank, small on an honest network, so an honest block merged late can be red by design.)
func TestDAGKnightPrefersTheHonestNetworkOverAWithheldChain(t *testing.T) {
	for seed := int64(1); seed <= 5; seed++ {
		d := newGDTestDAG(seed, 18)
		d.simulateHonestNetwork(t, 120, 3, gdTestMaxParents)
		honestTip := d.blocks[len(d.blocks)-1]
		for _, b := range d.blocks {
			if len(d.children[*b]) == 0 && d.gm.Less(honestTip, d.gd[*honestTip], b, d.gd[*b]) {
				honestTip = b
			}
		}
		honestChain := 0
		for c := honestTip; !c.Equal(d.genesis); c = d.gd[*c].SelectedParent() {
			honestChain++
		}
		attacker := d.genesis
		var attackerBlocks []*externalapi.DomainHash
		for range honestChain + 5 {
			attacker = d.addBlock(t, attacker)
			attackerBlocks = append(attackerBlocks, attacker)
		}
		merge := d.addBlock(t, honestTip, attacker)
		if !d.gd[*merge].SelectedParent().Equal(honestTip) {
			t.Fatalf("seed %d: DAGKnight chose the withheld chain (%d blocks) over the honest network (chain of %d, "+
				"%d blocks)", seed, len(attackerBlocks), honestChain, len(d.past[*honestTip])+1)
		}
		blues := d.blueSet(merge)
		for _, b := range attackerBlocks {
			if _, ok := blues[*b]; ok {
				t.Fatalf("seed %d: withheld block %s is blue", seed, b)
			}
		}
	}
}

// calculateRankByUnboundedLoop is Algorithm 3 transcribed literally, k = 0, 1, 2, ... until a vote passes
// (it must by k = |G|², where the deficit alone outweighs every other vote), as an oracle for calculateRank.
func (d *gdTestDAG) calculateRankByUnboundedLoop(t *testing.T, P, G []*externalapi.DomainHash,
	g *externalapi.DomainHash,
) int {
	memo := newDAGKnightMemoForG(G)
	reps, err := d.gm.representatives(nil, P, G, g, memo)
	if err != nil {
		t.Fatalf("representatives: %+v", err)
	}
	if len(reps) == 0 {
		reps = P
	}
	for k := 0; k <= len(G)*len(G); k++ {
		for _, r := range reps {
			futureR, err := d.gm.getFuture(nil, r, G)
			if err != nil {
				t.Fatalf("getFuture: %+v", err)
			}
			Ck, err := d.gm.kColouring(nil, r, G, g, k, false, memo)
			if err != nil {
				t.Fatalf("kColouring: %+v", err)
			}
			vote, err := d.gm.umcVote(nil, difference(G, futureR), Ck.Blues, umcDeficit(k))
			if err != nil {
				t.Fatalf("umcVote: %+v", err)
			}
			if vote > 0 {
				return k
			}
		}
	}
	t.Fatalf("no vote passed by k = |G|² = %d", len(G)*len(G))
	return 0
}

// TestCalculateRankMatchesUnboundedLoop checks calculateRank, which jumps over the k ≥ |G| range, against the
// literal unbounded k loop of Algorithm 3, for every tip of small random DAGs.
func TestCalculateRankMatchesUnboundedLoop(t *testing.T) {
	for seed := int64(1); seed <= 25; seed++ {
		d := newGDTestDAG(seed, 6)
		for i := 0; i < 10; i++ {
			var parents []*externalapi.DomainHash
			if d.rng.Intn(4) == 0 {
				for _, b := range d.blocks {
					if len(d.children[*b]) == 0 {
						parents = append(parents, b)
					}
				}
			} else {
				parents = []*externalapi.DomainHash{d.blocks[d.rng.Intn(len(d.blocks))]}
			}
			d.addBlock(t, parents...)
		}
		var tips []*externalapi.DomainHash
		for _, b := range d.blocks {
			if len(d.children[*b]) == 0 {
				tips = append(tips, b)
			}
		}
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
		for _, tip := range tips {
			P := []*externalapi.DomainHash{tip}
			got, err := d.gm.calculateRank(nil, P, G, g, newDAGKnightMemoForG(G))
			if err != nil {
				t.Fatalf("seed %d: calculateRank: %+v", seed, err)
			}
			if want := d.calculateRankByUnboundedLoop(t, P, G, g); got != want {
				t.Fatalf("seed %d tip %s: calculateRank = %d, the unbounded loop gives %d (|G| = %d)", seed, tip, got,
					want, len(G))
			}
		}
	}
}

// TestLongerChainOutranksLoneBlocks: genesis has three children A, B and D, and C extends B. The two-block
// chain B-C wins a UMC vote at a smaller k than the lone blocks A and D, whose anticones outvote them until
// the deficit ⌊√k⌋ covers the whole window, so DAGKnight selects C whatever the hashes.
func TestLongerChainOutranksLoneBlocks(t *testing.T) {
	for seed := int64(1); seed <= 30; seed++ {
		d := newGDTestDAG(seed, 18)
		a := d.addBlock(t, d.genesis)
		b := d.addBlock(t, d.genesis)
		c := d.addBlock(t, b)
		dd := d.addBlock(t, d.genesis)
		chosen, _, err := d.gm.dagKnightChainParent(nil, []*externalapi.DomainHash{a, c, dd})
		if err != nil {
			t.Fatalf("seed %d: %+v", seed, err)
		}
		if !chosen.Equal(c) {
			t.Fatalf("seed %d: DAGKnight chose %s over the two-block chain's tip %s", seed, chosen, c)
		}
	}
}

// TestDeepConflictFallsBackToBlueWork: two chains off genesis, 81 and 50 blocks, do not fit the rank
// window together. Ranking the window would compare the top 50 blocks of each - equal - and leave the
// choice to the hash; DAGKnight falls back to the most blue work for such a conflict, which picks the
// longer chain, and reports the saturated rank. Two chains that do fit are ranked by DAGKnight.
func TestDeepConflictFallsBackToBlueWork(t *testing.T) {
	chain := func(d *gdTestDAG, n int) *externalapi.DomainHash {
		tip := d.genesis
		for range n {
			tip = d.addBlock(t, tip)
		}
		return tip
	}
	for seed := int64(1); seed <= 10; seed++ {
		d := newGDTestDAG(seed, 18)
		long, short := chain(d, 81), chain(d, 50)
		chosen, rank, err := d.gm.dagKnightChainParent(nil, []*externalapi.DomainHash{short, long})
		if err != nil {
			t.Fatalf("seed %d: %+v", seed, err)
		}
		if !chosen.Equal(long) || rank != math.MaxUint8 {
			t.Fatalf("seed %d: deep conflict chose the long chain = %v with rank %d, want the long chain with rank %d",
				seed, chosen.Equal(long), rank, math.MaxUint8)
		}

		d = newGDTestDAG(seed, 18)
		long, short = chain(d, 30), chain(d, 29)
		chosen, rank, err = d.gm.dagKnightChainParent(nil, []*externalapi.DomainHash{short, long})
		if err != nil {
			t.Fatalf("seed %d: %+v", seed, err)
		}
		if !chosen.Equal(long) || rank >= math.MaxUint8 {
			t.Fatalf("seed %d: a conflict inside the window chose the long chain = %v with rank %d", seed,
				chosen.Equal(long), rank)
		}
	}
}
