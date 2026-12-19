package ghostdagmanager

// DAGKnight: M. Sutton and Y. Sompolinsky, "The DAG KNIGHT Protocol: A Parameterless Generalization of
// Nakamoto Consensus", Cryptology ePrint Archive 2022/1494. Line numbers below refer to Algorithms 2-6
// as printed there.
//
// What DAGKnight decides in this node: each block's chain parent (its selected parent, Algorithm 2
// lines 7-14, via dagKnightChainParent), and with it every fork choice made through
// ChooseSelectedParent - virtual's selected parent, the headers selected tip, the order in which
// ResolveVirtual tries pending tips; the order of each block's merge set (Algorithm 2 line 15,
// topoSortByHash); and the k each block is colored with, its rank (see ghostdag.go). Blue work and blue
// score decide none of these. The one exception is a conflict too deep for the rank window, which
// DAGKnight does not see whole: deepConflictChainParent decides it, by blue work (see
// dagKnightChainParent).
//
// DAA, finality, merge depth and pruning do not read the colouring at all: they measure in DAA score,
// the block count of a block's past.

import (
	"container/heap"
	"math"
	"math/bits"
	"sort"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/pkg/errors"
)

// umcDeficit returns the UMC deficit g(k) = ⌊√k⌋ (paper, after Definition 6).
func umcDeficit(k int) int {
	if k <= 0 {
		return 0
	}
	r := int(math.Sqrt(float64(k)))
	for r*r > k {
		r--
	}
	for (r+1)*(r+1) <= k {
		r++
	}
	return r
}

func filterNil(s []*externalapi.DomainHash) []*externalapi.DomainHash {
	valid := make([]*externalapi.DomainHash, 0, len(s))
	for _, x := range s {
		if x != nil {
			valid = append(valid, x)
		}
	}
	return valid
}

func hashSet(s []*externalapi.DomainHash) map[externalapi.DomainHash]struct{} {
	set := make(map[externalapi.DomainHash]struct{}, len(s))
	for _, h := range s {
		set[*h] = struct{}{}
	}
	return set
}

func (gm *ghostdagManager) getTipsInG(stagingArea *model.StagingArea, G []*externalapi.DomainHash) []*externalapi.DomainHash {
	gSet := hashSet(G)
	var tips []*externalapi.DomainHash
	for _, b := range G {
		children, _ := gm.dagTopologyManager.Children(stagingArea, b)
		hasChildInG := false
		for _, c := range children {
			if _, ok := gSet[*c]; ok {
				hasChildInG = true
				break
			}
		}
		if !hasChildInG {
			tips = append(tips, b)
		}
	}
	return tips
}

// OrderDAG implements Algorithm 2: it returns the selected tip of G and an ordering of G's blocks,
// order_p ∥ p ∥ anticone(p) with anticone(p) in hash-based bottom-up topological order.
func (gm *ghostdagManager) OrderDAG(stagingArea *model.StagingArea, G []*externalapi.DomainHash) (*externalapi.DomainHash, []*externalapi.DomainHash, error) {
	G = filterNil(G)
	memo := newDAGKnightMemoForG(G)
	defer memo.release()
	return gm.orderDAG(stagingArea, G, memo)
}

func (gm *ghostdagManager) orderDAG(stagingArea *model.StagingArea, G []*externalapi.DomainHash, memo *dagKnightMemo) (*externalapi.DomainHash, []*externalapi.DomainHash, error) {
	G = filterNil(G)

	// Lines 2-3: the empty DAG stands for genesis.
	if len(G) == 0 {
		genesis := model.VirtualGenesisBlockHash
		return genesis, []*externalapi.DomainHash{genesis}, nil
	}
	if mask, ok := memo.maskFor(G); ok {
		if cached, hit := memo.orderDAGMemo[mask]; hit {
			return cached.selectedTip, cached.ordering, nil
		}
	}

	// Lines 4-5: order the past of every tip.
	tips := gm.tipsInWindow(stagingArea, G, memo)
	orders := make(map[externalapi.DomainHash][]*externalapi.DomainHash, len(tips))
	for _, B := range tips {
		pastB, err := gm.pastInWindow(stagingArea, B, G, memo)
		if err != nil {
			return nil, nil, err
		}
		_, order, err := gm.orderDAG(stagingArea, pastB, memo)
		if err != nil {
			return nil, nil, err
		}
		orders[*B] = order
	}

	// Lines 6-14.
	p, _, err := gm.selectTip(stagingArea, tips, G, memo)
	if err != nil {
		return nil, nil, err
	}

	// Line 15.
	anticoneP, err := gm.anticoneInWindow(stagingArea, p, G, memo)
	if err != nil {
		return nil, nil, err
	}
	anticoneP, err = gm.topoSortByHashInWindow(stagingArea, anticoneP, memo)
	if err != nil {
		return nil, nil, err
	}
	ordering := make([]*externalapi.DomainHash, 0, len(orders[*p])+1+len(anticoneP))
	ordering = append(ordering, orders[*p]...)
	ordering = append(ordering, p)
	ordering = append(ordering, anticoneP...)

	if mask, ok := memo.maskFor(G); ok {
		memo.orderDAGMemo[mask] = orderDAGResult{selectedTip: p, ordering: ordering}
	}
	return p, ordering, nil
}

// selectTip runs Algorithm 2 lines 6-14 over G, starting from the tips P (an antichain), and returns
// the selected tip and the rank of the first conflict it resolved (rank_G,g at the first iteration of
// the While loop, g being the latest common chain ancestor of all of P; 0 when P has one tip).
func (gm *ghostdagManager) selectTip(stagingArea *model.StagingArea, P, G []*externalapi.DomainHash,
	memo *dagKnightMemo,
) (*externalapi.DomainHash, int, error) {
	P = append([]*externalapi.DomainHash(nil), filterNil(P)...)
	if len(P) == 0 {
		return nil, 0, errors.New("selectTip: no tips")
	}
	firstRank := -1
	for len(P) > 1 {
		// Line 8.
		g, err := gm.latestCommonChainAncestor(stagingArea, P, memo)
		if err != nil {
			return nil, 0, err
		}
		futureG, err := gm.futureInGInWindow(stagingArea, g, G, memo)
		if err != nil {
			return nil, 0, err
		}

		// Line 9.
		partitions, err := gm.partitionByLCAFuture(stagingArea, P, g, memo)
		if err != nil {
			return nil, 0, err
		}
		if len(partitions) < 2 {
			// The latest common chain ancestor of an antichain of two or more blocks is below all of
			// them, so they cannot all share its chain successor. Guard against looping forever.
			return nil, 0, errors.Errorf("selectTip: %d blocks with latest common chain ancestor %s form "+
				"a single partition", len(P), g)
		}

		// Lines 10-12.
		minRank := -1
		var minRankPartitions [][]*externalapi.DomainHash
		for _, Pi := range partitions {
			ranki, err := gm.calculateRank(stagingArea, Pi, futureG, g, memo)
			if err != nil {
				return nil, 0, err
			}
			if minRank == -1 || ranki < minRank {
				minRank = ranki
				minRankPartitions = [][]*externalapi.DomainHash{Pi}
			} else if ranki == minRank {
				minRankPartitions = append(minRankPartitions, Pi)
			}
		}
		if firstRank < 0 {
			firstRank = minRank
		}

		// Line 13: P becomes the winning partition, a set, and the loop goes on inside it.
		if len(minRankPartitions) == 1 {
			P = minRankPartitions[0]
			continue
		}
		P, err = gm.tieBreaking(stagingArea, futureG, g, minRankPartitions, minRank, memo)
		if err != nil {
			return nil, 0, err
		}
	}
	return P[0], max(firstRank, 0), nil
}

// dagKnightChainParent returns the chain parent DAGKnight selects among candidates, and the rank of
// the conflict that decided it (0 if there was none). It is Order-DAG(past(B)) line 5 for a block B
// whose parents are the candidates, computed without ordering the whole past: the candidates are the
// tips of past(B), and Algorithm 2 lines 6-14 only ever look at future(g) for latest common chain
// ancestors g of tips, which all lie above the latest common chain ancestor of all the candidates.
//
// Candidates that are ancestors of another candidate are not tips and cannot be selected.
//
// DAGKnight decides only a conflict it sees whole: when past(tips) ∩ future(g) fits in
// dagKnightRankWindow. A deeper conflict is decided by deepConflictChainParent and reported with rank
// math.MaxUint8. Ranking a truncated window instead would compare equal-sized slices of the competing
// sides - the top 50 blocks of a long chain against the top 50 of a short one - and hand the choice to
// the hash.
//
// Answers are memoized per staging area (see chainParentMemoShard).
func (gm *ghostdagManager) dagKnightChainParent(stagingArea *model.StagingArea,
	candidates []*externalapi.DomainHash,
) (*externalapi.DomainHash, int, error) {
	if stagingArea == nil || gm.chainParentMemoShardID == 0 {
		return gm.dagKnightChainParentWithWindowIndex(stagingArea, candidates, true)
	}
	memo := gm.chainParentMemo(stagingArea)
	key := newChainParentMemoKey(candidates)
	if choice, ok := memo.get(key); ok {
		return choice.chainParent, choice.rank, nil
	}
	chainParent, rank, err := gm.dagKnightChainParentWithWindowIndex(stagingArea, candidates, true)
	if err != nil {
		return nil, 0, err
	}
	memo.put(key, chainParentChoice{chainParent: chainParent, rank: rank})
	return chainParent, rank, nil
}

// dagKnightChainParentWithWindowIndex is dagKnightChainParent, answering the rank window's topology
// questions from a windowTopology when useWindowIndex is set and from the stores otherwise. The two
// return the same result; tests compare them.
func (gm *ghostdagManager) dagKnightChainParentWithWindowIndex(stagingArea *model.StagingArea,
	candidates []*externalapi.DomainHash, useWindowIndex bool,
) (*externalapi.DomainHash, int, error) {
	tips, err := gm.maximalBlocks(stagingArea, candidates)
	if err != nil {
		return nil, 0, err
	}
	if len(tips) == 0 {
		return nil, 0, errors.New("dagKnightChainParent: no candidates")
	}
	if len(tips) == 1 {
		return tips[0], 0, nil
	}
	// The window then holds at most constants.MaxKColouringSize blocks, which keeps every k compared
	// with a stored rank below KType's maximum (see GHOSTDAG). Block parents and the tips virtual
	// resolution hands over are far fewer.
	if len(tips) > constants.MaxKColouringSize {
		return nil, 0, errors.Errorf("dagKnightChainParent: %d candidates, at most %d supported", len(tips),
			constants.MaxKColouringSize)
	}
	lcaMemo := newDAGKnightMemo()
	window, complete, err := gm.dagKnightRankWindow(stagingArea, tips, lcaMemo)
	if err != nil {
		return nil, 0, err
	}
	if !complete {
		heaviest, err := gm.deepConflictChainParent(stagingArea, tips)
		if err != nil {
			return nil, 0, err
		}
		log.Debugf("DAGKnight: conflict among %d tips is deeper than the %d-block rank window; chose %s by "+
			"the deep-conflict rule", len(tips), constants.MaxKColouringSize, heaviest)
		return heaviest, math.MaxUint8, nil
	}
	memo := newDAGKnightMemoForG(window)
	defer memo.release()
	memo.selectedParents = lcaMemo.selectedParents
	memo.lcas = lcaMemo.lcas
	if useWindowIndex && memo.indexByHash != nil {
		g, err := gm.latestCommonChainAncestor(stagingArea, tips, memo)
		if err != nil {
			return nil, 0, err
		}
		var cacheKey windowTopologyCacheKey
		if gm.windowTopologyCache != nil {
			cacheKey = newWindowTopologyCacheKey(window, g)
			memo.topology, _ = gm.windowTopologyCache.get(cacheKey)
		}
		if memo.topology == nil {
			memo.topology, err = gm.newWindowTopology(stagingArea, memo, g)
			if err != nil {
				return nil, 0, err
			}
			if gm.windowTopologyCache != nil {
				gm.windowTopologyCache.put(cacheKey, memo.topology)
			}
		}
	}
	return gm.selectTip(stagingArea, tips, window, memo)
}

// deepConflictChainParent is the last-resort chain-parent rule, used only when the conflict between
// blocks does not fit DAGKnight's rank window (constants.MaxKColouringSize blocks, about ten seconds of
// blocks at 10 BPS). It picks the most blue work, ties to the larger hash: PHANTOM's heaviest-k-cluster
// rule, over the colouring each block's own rank produced.
//
// The DAGKnight paper has no such rule; it ranks the whole DAG. The window is what keeps a block's
// validation cost bounded: the rank computation grows about with the cube of the window (190 ms at 100
// blocks, 1.4 s at 200), any block can name deeply conflicting parents, and DynamicK and the memo masks
// cap the window near 255 blocks anyway. Blue work is the deep-conflict measure because it resists a
// withheld chain the way DAGKnight does - the honest blocks concurrent with it are outside its k-cluster -
// where the total work of a block's past would not: an attacker's tip can merge every honest block.
func (gm *ghostdagManager) deepConflictChainParent(stagingArea *model.StagingArea, blocks []*externalapi.DomainHash,
) (*externalapi.DomainHash, error) {
	var best *externalapi.DomainHash
	var bestData *externalapi.BlockGHOSTDAGData
	for _, b := range blocks {
		data, err := gm.ghostdagDataStore.Get(gm.databaseContext, stagingArea, b, false)
		if err != nil {
			return nil, err
		}
		if best == nil || gm.Less(best, bestData, b, data) {
			best, bestData = b, data
		}
	}
	return best, nil
}

// maximalBlocks returns the distinct non-nil candidates that are not ancestors of another candidate,
// sorted by hash.
func (gm *ghostdagManager) maximalBlocks(stagingArea *model.StagingArea,
	candidates []*externalapi.DomainHash,
) ([]*externalapi.DomainHash, error) {
	unique := make([]*externalapi.DomainHash, 0, len(candidates))
	seen := make(map[externalapi.DomainHash]struct{}, len(candidates))
	for _, c := range candidates {
		if c == nil {
			continue
		}
		if _, ok := seen[*c]; ok {
			continue
		}
		seen[*c] = struct{}{}
		unique = append(unique, c)
	}
	maximal := make([]*externalapi.DomainHash, 0, len(unique))
	for _, c := range unique {
		isAncestorOfOther := false
		for _, other := range unique {
			if other.Equal(c) {
				continue
			}
			isAncestor, err := gm.dagTopologyManager.IsAncestorOf(stagingArea, c, other)
			if err != nil {
				return nil, err
			}
			if isAncestor {
				isAncestorOfOther = true
				break
			}
		}
		if !isAncestorOfOther {
			maximal = append(maximal, c)
		}
	}
	sort.Slice(maximal, func(i, j int) bool { return maximal[i].Less(maximal[j]) })
	return maximal, nil
}

// dagKnightRankWindow returns the DAG the chain-parent conflict between tips is decided over: the
// blocks of past[tips] (tips included) in future(g), g being the tips' latest common chain ancestor,
// capped at constants.MaxKColouringSize blocks, and whether the cap left it whole.
//
// The cap must keep the window convex - if it holds a block it holds every block between that block
// and the tips - so that pasts, futures and anticones computed inside it agree with the full DAG's
// on the blocks it holds. Blue work cannot order it any more: with DAGKnight choosing chain parents,
// a block may have less blue work than a parent outside its chain. So the window is built in layers
// by longest path from the tips (Kahn's algorithm downward: a block joins once every one of its
// children in the region has), and whole layers are added while they fit. A block's layer is greater
// than every descendant's in the region, so a prefix of layers is convex. It depends only on the
// tips' past, so it is the same on every node.
func (gm *ghostdagManager) dagKnightRankWindow(stagingArea *model.StagingArea,
	tips []*externalapi.DomainHash, memo *dagKnightMemo,
) (window []*externalapi.DomainHash, complete bool, err error) {
	g, err := gm.latestCommonChainAncestor(stagingArea, tips, memo)
	if err != nil {
		return nil, false, err
	}
	inFutureOfG := func(block *externalapi.DomainHash) (bool, error) {
		if block.Equal(g) || block.Equal(model.VirtualGenesisBlockHash) {
			return false, nil
		}
		if g.Equal(model.VirtualGenesisBlockHash) {
			return true, nil
		}
		return gm.dagTopologyManager.IsAncestorOf(stagingArea, g, block)
	}
	isTip := hashSet(tips)
	inPastOfTips := func(block *externalapi.DomainHash) (bool, error) {
		if _, ok := isTip[*block]; ok {
			return true, nil
		}
		for _, tip := range tips {
			isAncestor, err := gm.dagTopologyManager.IsAncestorOf(stagingArea, block, tip)
			if err != nil {
				return false, err
			}
			if isAncestor {
				return true, nil
			}
		}
		return false, nil
	}

	window = append([]*externalapi.DomainHash(nil), tips...)
	placed := hashSet(tips)
	pendingChildren := make(map[externalapi.DomainHash]int)
	layer := tips
	for len(layer) > 0 {
		var next []*externalapi.DomainHash
		for _, block := range layer {
			parents, err := gm.dagTopologyManager.Parents(stagingArea, block)
			if err != nil {
				return nil, false, err
			}
			for _, parent := range parents {
				if _, ok := placed[*parent]; ok {
					continue
				}
				ok, err := inFutureOfG(parent)
				if err != nil {
					return nil, false, err
				}
				if !ok {
					continue
				}
				pending, counted := pendingChildren[*parent]
				if !counted {
					children, err := gm.dagTopologyManager.Children(stagingArea, parent)
					if err != nil {
						return nil, false, err
					}
					for _, child := range children {
						// Virtual is a child of every DAG tip, has no reachability data and is
						// never in the past of a block.
						if child.Equal(model.VirtualBlockHash) {
							continue
						}
						inRegion, err := inPastOfTips(child)
						if err != nil {
							return nil, false, err
						}
						if inRegion {
							pending++
						}
					}
				}
				pending--
				pendingChildren[*parent] = pending
				if pending == 0 {
					next = append(next, parent)
				}
			}
		}
		if len(window)+len(next) > constants.MaxKColouringSize {
			return window, false, nil
		}
		sort.Slice(next, func(i, j int) bool { return next[i].Less(next[j]) })
		for _, block := range next {
			placed[*block] = struct{}{}
		}
		window = append(window, next...)
		layer = next
	}
	return window, true, nil
}

const maxMemoizedSubDAGBlocks = 256

type subDAGMask [4]uint64

type orderDAGResult struct {
	selectedTip *externalapi.DomainHash
	ordering    []*externalapi.DomainHash
}

type kColouringKey struct {
	mask       subDAGMask
	c          externalapi.DomainHash
	g          externalapi.DomainHash
	k          int
	freeSearch bool
}

// dagKnightMemo memoizes pure lookups for the duration of ONE top-level DAGKnight call and is thrown
// away when that call returns.
//
// Everything it holds is a function of immutable data read through a single staging area: a block's
// selected parent never changes once its GHOSTDAG data exists, so neither does the latest common
// chain ancestor of two blocks. Sub-DAG masks use exact bit positions in the top-level G (up to
// maxMemoizedSubDAGBlocks), so keys are collision-free and results are identical to recomputing them.
type dagKnightMemo struct {
	// topology, set only by dagKnightChainParent for a complete rank window, answers the window's
	// topology questions without the stores; see windowTopology. blocks lists the indexed blocks by
	// index.
	topology        *windowTopology
	blocks          []*externalapi.DomainHash
	selectedParents map[externalapi.DomainHash]*externalapi.DomainHash
	lcas            map[[2]externalapi.DomainHash]*externalapi.DomainHash
	indexByHash     map[externalapi.DomainHash]int
	kColouringMemo  map[kColouringKey]KColouringResult
	orderDAGMemo    map[subDAGMask]orderDAGResult
	pastMemo        map[pastKey]pastMemoEntry
	// hashOrderByRank and hashRankOf order the indexed blocks by hash; see hashOrder.
	hashOrderByRank []int
	hashRankOf      []int
	// maps owns kColouringMemo, orderDAGMemo and pastMemo when they came from dagKnightMemoMapsPool.
	maps *dagKnightMemoMaps
}

type pastKey struct {
	mask  subDAGMask
	block externalapi.DomainHash
}

func newDAGKnightMemo() *dagKnightMemo {
	return &dagKnightMemo{
		selectedParents: make(map[externalapi.DomainHash]*externalapi.DomainHash),
		lcas:            make(map[[2]externalapi.DomainHash]*externalapi.DomainHash),
	}
}

func newDAGKnightMemoForG(G []*externalapi.DomainHash) *dagKnightMemo {
	memo := newDAGKnightMemo()
	if len(G) == 0 || len(G) > maxMemoizedSubDAGBlocks {
		return memo
	}
	indexByHash := make(map[externalapi.DomainHash]int, len(G))
	blocks := make([]*externalapi.DomainHash, 0, len(G))
	for _, h := range G {
		if h == nil {
			continue
		}
		if _, exists := indexByHash[*h]; !exists {
			indexByHash[*h] = len(indexByHash)
			blocks = append(blocks, h)
		}
	}
	if len(indexByHash) <= maxMemoizedSubDAGBlocks {
		memo.indexByHash = indexByHash
		memo.blocks = blocks
		memo.maps = dagKnightMemoMapsPool.Get().(*dagKnightMemoMaps)
		memo.kColouringMemo = memo.maps.kColouring
		memo.orderDAGMemo = memo.maps.orderDAG
		memo.pastMemo = memo.maps.past
	}
	return memo
}

// dagKnightMemoMaps are the memo maps keyed by sub-DAG masks. A wide conflict fills them with
// thousands of entries per chain-parent choice, so they are pooled: a cleared map keeps its buckets,
// and the next choice fills it without growing it again.
type dagKnightMemoMaps struct {
	kColouring map[kColouringKey]KColouringResult
	orderDAG   map[subDAGMask]orderDAGResult
	past       map[pastKey]pastMemoEntry
}

var dagKnightMemoMapsPool = sync.Pool{New: func() any {
	return &dagKnightMemoMaps{
		kColouring: make(map[kColouringKey]KColouringResult),
		orderDAG:   make(map[subDAGMask]orderDAGResult),
		past:       make(map[pastKey]pastMemoEntry),
	}
}}

// release returns the memo's pooled maps. Nothing may use the memo afterwards; results read from it
// stay valid, since only the maps are reused.
func (m *dagKnightMemo) release() {
	if m == nil || m.maps == nil {
		return
	}
	clear(m.maps.kColouring)
	clear(m.maps.orderDAG)
	clear(m.maps.past)
	dagKnightMemoMapsPool.Put(m.maps)
	m.maps, m.kColouringMemo, m.orderDAGMemo, m.pastMemo = nil, nil, nil, nil
}

func (m *dagKnightMemo) maskFor(G []*externalapi.DomainHash) (subDAGMask, bool) {
	if m.indexByHash == nil {
		return subDAGMask{}, false
	}
	var mask subDAGMask
	for _, h := range G {
		if h == nil {
			continue
		}
		idx, ok := m.indexByHash[*h]
		if !ok {
			return subDAGMask{}, false
		}
		mask[idx>>6] |= 1 << (uint(idx) & 63)
	}
	return mask, true
}

// selectedParent returns the chain parent of block, reading its GHOSTDAG data at most once per memo.
func (gm *ghostdagManager) selectedParent(stagingArea *model.StagingArea, block *externalapi.DomainHash, memo *dagKnightMemo) (*externalapi.DomainHash, error) {
	if block == nil || block.Equal(model.VirtualGenesisBlockHash) {
		return nil, nil
	}
	if selectedParent, ok := memo.selectedParents[*block]; ok {
		return selectedParent, nil
	}
	gd, err := gm.ghostdagDataStore.Get(gm.databaseContext, stagingArea, block, false)
	if err != nil {
		return nil, err
	}
	selectedParent := gd.SelectedParent()
	memo.selectedParents[*block] = selectedParent
	return selectedParent, nil
}

// latestCommonChainAncestor returns the deepest block on the chain of every block of P (each chain
// includes the block itself and ends at model.VirtualGenesisBlockHash). The chains of any two blocks
// share a suffix once they meet, so it is the fold of the pairwise meeting point over P.
func (gm *ghostdagManager) latestCommonChainAncestor(stagingArea *model.StagingArea, P []*externalapi.DomainHash, memo *dagKnightMemo) (*externalapi.DomainHash, error) {
	if len(P) == 0 {
		return nil, errors.New("empty set P")
	}
	lca := P[0]
	for _, block := range P[1:] {
		var err error
		lca, err = gm.chainMeetingPoint(stagingArea, lca, block, memo)
		if err != nil {
			return nil, err
		}
	}
	return lca, nil
}

// chainMeetingPoint returns the first block that lies on both a's and b's chains. It walks the two
// chains alternately, one block at a time, remembering what each side has seen, and stops at the
// first block one side steps onto that the other has already seen - O(fork depth) reads.
//
// The result is cached in the persistent bounded LCACache when both blocks have committed GHOSTDAG
// data. Virtual blocks and blocks without committed GHOSTDAG data always use the uncached store path.
// A committed block's selected parent changes only when a block inserted with trusted data replaces a
// proof block's GHOSTDAG data, and consensus clears the cache around that insertion.
func (gm *ghostdagManager) chainMeetingPoint(stagingArea *model.StagingArea, a, b *externalapi.DomainHash, memo *dagKnightMemo) (*externalapi.DomainHash, error) {
	if a.Equal(b) {
		return a, nil
	}
	key := [2]externalapi.DomainHash{*a, *b}
	if b.Less(a) {
		key = [2]externalapi.DomainHash{*b, *a}
	}
	if lca, ok := memo.lcas[key]; ok {
		return lca, nil
	}

	// Only consult the persistent cache when neither block is virtual and both have committed
	// GHOSTDAG data. Committed selectedParent is immutable, so a cache hit is always correct.
	// HasCommitted answers from the store's cache or a key lookup. Reading and decoding both blocks'
	// GHOSTDAG data for this, as this did, was most of a nearly-synced IBD's DAGKnight time.
	var bothCommitted bool
	if !a.Equal(model.VirtualBlockHash) && !b.Equal(model.VirtualBlockHash) {
		aCommitted, err := gm.ghostdagDataStore.HasCommitted(gm.databaseContext, a, false)
		if err != nil {
			return nil, err
		}
		if aCommitted {
			bCommitted, err := gm.ghostdagDataStore.HasCommitted(gm.databaseContext, b, false)
			if err != nil {
				return nil, err
			}
			if bCommitted {
				bothCommitted = true
				if cached, ok := gm.persistentLCACache.get(key); ok {
					return cached, nil
				}
			}
		}
	}

	seenA := map[externalapi.DomainHash]struct{}{*a: {}}
	seenB := map[externalapi.DomainHash]struct{}{*b: {}}
	x, y := a, b
	var lca *externalapi.DomainHash
	for lca == nil {
		xDone := x == nil || x.Equal(model.VirtualGenesisBlockHash)
		yDone := y == nil || y.Equal(model.VirtualGenesisBlockHash)
		if xDone && yDone {
			lca = model.VirtualGenesisBlockHash
			break
		}
		if !xDone {
			next, err := gm.selectedParent(stagingArea, x, memo)
			if err != nil {
				return nil, err
			}
			x = next
			if x == nil {
				x = model.VirtualGenesisBlockHash
			}
			if _, ok := seenB[*x]; ok {
				lca = x
				break
			}
			seenA[*x] = struct{}{}
		}
		if !yDone {
			next, err := gm.selectedParent(stagingArea, y, memo)
			if err != nil {
				return nil, err
			}
			y = next
			if y == nil {
				y = model.VirtualGenesisBlockHash
			}
			if _, ok := seenA[*y]; ok {
				lca = y
				break
			}
			seenB[*y] = struct{}{}
		}
	}
	memo.lcas[key] = lca
	if bothCommitted {
		gm.persistentLCACache.put(key, lca)
	}
	return lca, nil
}

// agreesOver reports whether a and b agree over future(g) (Definition 3): their latest common chain
// ancestor is a chain descendant of g other than g itself, i.e. they share g's chain successor.
func (gm *ghostdagManager) agreesOver(stagingArea *model.StagingArea, a, b, g *externalapi.DomainHash,
	memo *dagKnightMemo,
) (bool, error) {
	lca, err := gm.chainMeetingPoint(stagingArea, a, b, memo)
	if err != nil {
		return false, err
	}
	if lca.Equal(g) || lca.Equal(model.VirtualGenesisBlockHash) {
		return false, nil
	}
	if g.Equal(model.VirtualGenesisBlockHash) {
		return true, nil
	}
	return gm.isAncestorOfInWindow(stagingArea, g, lca, memo)
}

// partitionByLCAFuture implements Algorithm 2 line 9: it partitions P into the maximal disjoint sets
// whose latest common chain ancestor is in future(g). Two blocks are in the same set iff they agree
// over future(g), which is an equivalence (same chain successor of g), so grouping greedily by
// agreement with a set's first member is exact.
func (gm *ghostdagManager) partitionByLCAFuture(stagingArea *model.StagingArea, P []*externalapi.DomainHash,
	g *externalapi.DomainHash, memo *dagKnightMemo,
) ([][]*externalapi.DomainHash, error) {
	var partitions [][]*externalapi.DomainHash
	for _, block := range P {
		placed := false
		for i, partition := range partitions {
			agrees, err := gm.agreesOver(stagingArea, partition[0], block, g, memo)
			if err != nil {
				return nil, err
			}
			if agrees {
				partitions[i] = append(partitions[i], block)
				placed = true
				break
			}
		}
		if !placed {
			partitions = append(partitions, []*externalapi.DomainHash{block})
		}
	}
	return partitions, nil
}

// contains checks if a slice of DomainHash contains a specific element.
func contains(slice []*externalapi.DomainHash, element *externalapi.DomainHash) bool {
	for _, item := range slice {
		if item.Equal(element) {
			return true
		}
	}
	return false
}

// difference returns the set difference a - b.
func difference(a, b []*externalapi.DomainHash) []*externalapi.DomainHash {
	setB := hashSet(b)
	result := make([]*externalapi.DomainHash, 0, len(a))
	for _, item := range a {
		if _, ok := setB[*item]; !ok {
			result = append(result, item)
		}
	}
	return result
}

// intersect returns the elements of a that are also in b.
func intersect(a, b []*externalapi.DomainHash) []*externalapi.DomainHash {
	setB := hashSet(b)
	var res []*externalapi.DomainHash
	for _, h := range a {
		if _, ok := setB[*h]; ok {
			res = append(res, h)
		}
	}
	return res
}

// KColouringResult holds the result of Algorithm 5: the k-colouring (blues) and the k-chain.
type KColouringResult struct {
	Blues []*externalapi.DomainHash
	Chain []*externalapi.DomainHash
}

// representatives implements Definition 4: reps_G(X) = {x ∈ past[X] \ past[tips(G) \ X] : x agrees
// with X}, pasts inclusive (footnote 3), agreement taken over future(g) where g is G's genesis. It is
// sorted by hash so the rank search visits it in the same order everywhere.
func (gm *ghostdagManager) representatives(stagingArea *model.StagingArea, X, G []*externalapi.DomainHash,
	g *externalapi.DomainHash, memo *dagKnightMemo,
) ([]*externalapi.DomainHash, error) {
	inX := hashSet(X)
	var otherTips []*externalapi.DomainHash
	for _, tip := range gm.tipsInWindow(stagingArea, G, memo) {
		if _, ok := inX[*tip]; !ok {
			otherTips = append(otherTips, tip)
		}
	}
	var reps []*externalapi.DomainHash
	for _, x := range G {
		inPastOfX := false
		if _, ok := inX[*x]; ok {
			inPastOfX = true
		} else {
			for _, member := range X {
				isAncestor, err := gm.isAncestorOfInWindow(stagingArea, x, member, memo)
				if err != nil {
					return nil, err
				}
				if isAncestor {
					inPastOfX = true
					break
				}
			}
		}
		if !inPastOfX {
			continue
		}
		inPastOfOthers := false
		for _, other := range otherTips {
			isAncestor, err := gm.isAncestorOfInWindow(stagingArea, x, other, memo)
			if err != nil {
				return nil, err
			}
			if isAncestor {
				inPastOfOthers = true
				break
			}
		}
		if inPastOfOthers {
			continue
		}
		agrees, err := gm.agreesOver(stagingArea, x, X[0], g, memo)
		if err != nil {
			return nil, err
		}
		if agrees {
			reps = append(reps, x)
		}
	}
	sort.Slice(reps, func(i, j int) bool { return reps[i].Less(reps[j]) })
	return reps, nil
}

// calculateRank implements Algorithm 3 over G, whose genesis is g (G ⊆ future(g)): the smallest k for
// which some representative r of P has a k-colouring of past_G(r) that wins the g(k)-UMC vote over
// G \ future(r).
//
// k runs 0, 1, 2, ... as in the paper, without truncating it. Below |G| every k is tried. From k = |G|
// on the k-colouring no longer changes (no constraint of Algorithm 5 can bind with k at least the
// number of blocks), so the vote depends on k only through its deficit e = ⌊√k⌋, and it is monotone in
// e (raising e raises every sub-vote). The first k ≥ |G| that wins is max(|G|, e²) for the least
// winning e, and e = |G| always wins (the sum is at least -|G| before the deficit). This matters: the
// blocks of G \ future(r) outside past(r) - r's anticone - are never in r's colouring and always vote
// against it, so a tip facing a large anticone needs k well beyond |G|, and truncating at |G| would tie
// it with tips that genuinely win there.
//
// When useIncrementalCalculateRank is set, calculateRankIncremental is used instead: it precomputes
// the saturated C_|G|(r) coloring once per representative, skips representatives that cannot win even
// at k = |G|, and binary-searches the smallest winning k for each remaining representative. C_k(r) is
// monotone in k (more parents pass the k <= rankC filter and more anticone blocks pass added < k as k
// grows), and the UMC vote is monotone in both C_k.Blues and deficit(k) = ⌊√k⌋, so binary search is
// valid and returns the same result as the linear scan.
func (gm *ghostdagManager) calculateRank(stagingArea *model.StagingArea, P, G []*externalapi.DomainHash,
	g *externalapi.DomainHash, memo *dagKnightMemo,
) (int, error) {
	if gm.useIncrementalCalculateRank {
		return gm.calculateRankIncremental(stagingArea, P, G, g, memo)
	}
	return gm.calculateRankLinear(stagingArea, P, G, g, memo)
}

// calculateRankLinear is the original per-k evaluation of Algorithm 3: for every k = 0 .. |G|-1 and
// every representative r, compute C_k(r) from scratch and check the UMC vote. Returns the first k at
// which some representative wins, or falls through to the saturated k >= |G| path.
func (gm *ghostdagManager) calculateRankLinear(stagingArea *model.StagingArea, P, G []*externalapi.DomainHash,
	g *externalapi.DomainHash, memo *dagKnightMemo,
) (int, error) {
	P = filterNil(P)
	if len(P) == 0 {
		return 0, errors.New("CalculateRank: no valid blocks in P")
	}
	reps, err := gm.representatives(stagingArea, P, G, g, memo)
	if err != nil {
		return 0, err
	}
	if len(reps) == 0 {
		reps = append([]*externalapi.DomainHash(nil), P...)
	}
	votingDAGs := make(map[externalapi.DomainHash]*umcVotingDAG, len(reps))
	for _, r := range reps {
		futureR, err := gm.futureInWindow(stagingArea, r, G, memo)
		if err != nil {
			return 0, err
		}
		votingDAGs[*r], err = gm.umcVotingDAGInWindow(stagingArea, difference(G, futureR), memo)
		if err != nil {
			return 0, err
		}
	}
	gMask := memo.setMask(G)
	for k := 0; k < len(G); k++ {
		for _, r := range reps {
			// Line 4.
			Ck, err := gm.kColouringIn(stagingArea, r, G, gMask, g, k, false, memo)
			if err != nil {
				return 0, err
			}
			// Line 5.
			if gm.umcVoteOver(votingDAGs[*r], Ck.Blues, umcDeficit(k)) > 0 {
				return k, nil
			}
		}
	}
	// k ≥ |G|: the colouring is C_|G|(r) for every r; find the least deficit e ≥ ⌊√|G|⌋ some r wins with,
	// by binary search per r (the vote is monotone in e, and e = |G| wins).
	saturated := len(G)
	leastE := len(G)
	for _, r := range reps {
		Ck, err := gm.kColouringIn(stagingArea, r, G, gMask, g, saturated, false, memo)
		if err != nil {
			return 0, err
		}
		low, high := umcDeficit(saturated), leastE
		for low < high {
			mid := (low + high) / 2
			if gm.umcVoteOver(votingDAGs[*r], Ck.Blues, mid) > 0 {
				high = mid
			} else {
				low = mid + 1
			}
		}
		leastE = low
	}
	return max(saturated, leastE*leastE), nil
}

// calculateRankIncremental evaluates Algorithm 3 incrementally across k = 0 .. |G|-1. It relies on two
// monotonicity properties:
//   - C_k(r).Blues is monotone in k: as k grows, more parents pass the k <= rankC filter and more
//     anticone blocks pass the added < k budget, so the blue set only grows.
//   - The UMC vote is monotone in both C_k.Blues (more blues = more positive sub-votes) and deficit(k)
//     = ⌊√k⌋ (higher deficit raises every sub-vote). So if rep r wins at k, it wins at all k' > k.
//
// Because of this monotonicity:
//  1. Compute C_|G|(r) once per rep (saturated coloring, all parents and anticone blocks pass).
//  2. Skip reps that cannot win even at k = |G| (they cannot win at any k < |G| either).
//  3. For each remaining rep, binary-search the smallest winning k in [0, |G|-1].
//  4. Return the minimum winning k, or fall through to the saturated path.
func (gm *ghostdagManager) calculateRankIncremental(stagingArea *model.StagingArea, P, G []*externalapi.DomainHash,
	g *externalapi.DomainHash, memo *dagKnightMemo,
) (int, error) {
	P = filterNil(P)
	if len(P) == 0 {
		return 0, errors.New("CalculateRank: no valid blocks in P")
	}
	reps, err := gm.representatives(stagingArea, P, G, g, memo)
	if err != nil {
		return 0, err
	}
	if len(reps) == 0 {
		reps = append([]*externalapi.DomainHash(nil), P...)
	}
	votingDAGs := make(map[externalapi.DomainHash]*umcVotingDAG, len(reps))
	for _, r := range reps {
		futureR, err := gm.futureInWindow(stagingArea, r, G, memo)
		if err != nil {
			return 0, err
		}
		votingDAGs[*r], err = gm.umcVotingDAGInWindow(stagingArea, difference(G, futureR), memo)
		if err != nil {
			return 0, err
		}
	}
	gMask := memo.setMask(G)
	saturated := len(G)

	// Phase 1: saturated coloring C_|G|(r) per representative.
	// kColouringIn already caches results in memo.kColouringMemo, so the per-rep saturated
	// computations share sub-results through the memo.
	type repInfo struct {
		r      *externalapi.DomainHash
		ck     KColouringResult // C_|G|(r), reused in Phase 3 if needed
		canWin bool             // wins at k = |G| with C_|G|(r) and deficit ⌊√|G|⌋
	}
	repInfos := make([]repInfo, 0, len(reps))
	for _, r := range reps {
		Ck, err := gm.kColouringIn(stagingArea, r, G, gMask, g, saturated, false, memo)
		if err != nil {
			return 0, err
		}
		canWin := gm.umcVoteOver(votingDAGs[*r], Ck.Blues, umcDeficit(saturated)) > 0
		repInfos = append(repInfos, repInfo{r: r, ck: Ck, canWin: canWin})
	}

	// Phase 2: binary search the smallest winning k in [0, |G|-1] for each rep that can win.
	// C_k(r) and the vote are monotone in k, so binary search is valid.
	minK := saturated
	for _, info := range repInfos {
		if !info.canWin {
			continue
		}
		lo, hi := 0, saturated // hi exclusive; invariant: lo may win, hi may not
		for lo < hi {
			mid := (lo + hi) / 2
			Ck, err := gm.kColouringIn(stagingArea, info.r, G, gMask, g, mid, false, memo)
			if err != nil {
				return 0, err
			}
			if gm.umcVoteOver(votingDAGs[*info.r], Ck.Blues, umcDeficit(mid)) > 0 {
				hi = mid
			} else {
				lo = mid + 1
			}
		}
		if lo < minK {
			minK = lo
		}
	}
	if minK < saturated {
		return minK, nil
	}

	// Phase 3: k ≥ |G| — saturated path. C_|G|(r) was already computed in Phase 1.
	leastE := saturated
	for _, info := range repInfos {
		Ck := info.ck
		low, high := umcDeficit(saturated), leastE
		for low < high {
			mid := (low + high) / 2
			if gm.umcVoteOver(votingDAGs[*info.r], Ck.Blues, mid) > 0 {
				high = mid
			} else {
				low = mid + 1
			}
		}
		if low < leastE {
			leastE = low
		}
	}
	return max(saturated, leastE*leastE), nil
}

// tieBreaking implements Algorithm 4 over G = future(g) for partitions of equal rank k, returning the
// winning partition.
//
//	F ← K-Colouring(virtual(G), G, g(k), free_search = true)
//	for each Pi, for k' = ⌊k/2⌋..k: chain_i,k' ← the k'-chain of virtual(G) conditioned on virtual(G)
//	agreeing with Pi; Ci ← {k' : some B ∈ F has |anticone(B) ∩ chain_i,k'| > k'}
//	return the Pi minimizing max Ci
//
// An empty Ci counts as smaller than any k'. Ties go to the partition holding the largest hash, the
// same direction Algorithm 5 line 12 breaks ties in this implementation.
func (gm *ghostdagManager) tieBreaking(stagingArea *model.StagingArea, G []*externalapi.DomainHash,
	g *externalapi.DomainHash, partitions [][]*externalapi.DomainHash, k int, memo *dagKnightMemo,
) ([]*externalapi.DomainHash, error) {
	if len(partitions) == 0 {
		return nil, errors.New("tieBreaking: no partitions")
	}
	if len(partitions) == 1 {
		return partitions[0], nil
	}
	F, err := gm.kColouringOfVirtual(stagingArea, G, g, umcDeficit(k), true, nil, k, memo)
	if err != nil {
		return nil, err
	}

	bestIdx := -1
	bestMax := 0
	for i, Pi := range partitions {
		maxCi := -1
		// A k' ≥ |G| cannot enter Ci: |anticone(B) ∩ chain| ≤ |G| ≤ k'. Ranks reach |G|² (see
		// calculateRank), so the loop stops below |G| rather than running to k.
		for kp := k / 2; kp <= min(k, len(G)-1); kp++ {
			res, err := gm.kColouringOfVirtual(stagingArea, G, g, kp, false, Pi, k, memo)
			if err != nil {
				return nil, err
			}
			for _, B := range F.Blues {
				n, err := gm.anticoneIntersectionSizeInWindow(stagingArea, B, res.Chain, memo)
				if err != nil {
					return nil, err
				}
				if n > kp {
					maxCi = kp
					break
				}
			}
		}
		if bestIdx < 0 || maxCi < bestMax ||
			(maxCi == bestMax && largestHash(partitions[bestIdx]).Less(largestHash(Pi))) {
			bestIdx, bestMax = i, maxCi
		}
	}
	return partitions[bestIdx], nil
}

func largestHash(blocks []*externalapi.DomainHash) *externalapi.DomainHash {
	var largest *externalapi.DomainHash
	for _, b := range blocks {
		if largest == nil || largest.Less(b) {
			largest = b
		}
	}
	return largest
}

// anticoneIntersectionSize returns |anticone(B) ∩ blocks|.
func (gm *ghostdagManager) anticoneIntersectionSize(stagingArea *model.StagingArea, B *externalapi.DomainHash,
	blocks []*externalapi.DomainHash,
) (int, error) {
	n := 0
	for _, x := range blocks {
		if x.Equal(B) {
			continue
		}
		isAncestor, err := gm.dagTopologyManager.IsAncestorOf(stagingArea, x, B)
		if err != nil {
			return 0, err
		}
		if isAncestor {
			continue
		}
		isDescendant, err := gm.dagTopologyManager.IsAncestorOf(stagingArea, B, x)
		if err != nil {
			return 0, err
		}
		if !isDescendant {
			n++
		}
	}
	return n, nil
}

// kColouringOfVirtual runs Algorithm 5 for virtual(G), the block whose parents are tips(G) and whose
// past is G. Its chain is not known in advance, so whether a tip "agrees with" it is given: with
// conditioning set (Algorithm 4 line 6) a tip agrees iff it agrees over future(g) with the
// conditioning partition; without it, every tip agrees. rankVirtual stands in for rank_G(virtual(G))
// on line 9; Algorithm 4 passes the partitions' mutual rank.
func (gm *ghostdagManager) kColouringOfVirtual(stagingArea *model.StagingArea, G []*externalapi.DomainHash,
	g *externalapi.DomainHash, k int, freeSearch bool, conditioning []*externalapi.DomainHash, rankVirtual int,
	memo *dagKnightMemo,
) (KColouringResult, error) {
	G = filterNil(G)
	if len(G) == 0 {
		return KColouringResult{}, nil
	}
	agrees := func(B *externalapi.DomainHash) (bool, error) {
		if conditioning == nil {
			return true, nil
		}
		return gm.agreesOver(stagingArea, B, conditioning[0], g, memo)
	}
	gMask := memo.setMask(G)
	return gm.kColouringStepIn(stagingArea, gm.tipsInWindowIn(stagingArea, G, gMask, memo), G, gMask, G, gMask, g, k,
		freeSearch, agrees, rankVirtual, memo)
}

// kColouring implements Algorithm 5 for a block C of G, G's genesis being g: the k-colouring and
// k-chain of past_G(C).
func (gm *ghostdagManager) kColouring(stagingArea *model.StagingArea, C *externalapi.DomainHash,
	G []*externalapi.DomainHash, g *externalapi.DomainHash, k int, freeSearch bool, memo *dagKnightMemo,
) (KColouringResult, error) {
	return gm.kColouringIn(stagingArea, C, G, memo.setMask(G), g, k, freeSearch, memo)
}

// kColouringIn is kColouring for a G whose mask over memo's index is already known (gMask), so the
// recursion does not rebuild the same masks from the same lists at every level.
func (gm *ghostdagManager) kColouringIn(stagingArea *model.StagingArea, C *externalapi.DomainHash,
	G []*externalapi.DomainHash, gMask blockSetMask, g *externalapi.DomainHash, k int, freeSearch bool,
	memo *dagKnightMemo,
) (KColouringResult, error) {
	empty := KColouringResult{Blues: []*externalapi.DomainHash{}, Chain: []*externalapi.DomainHash{}}
	if C == nil || C.Equal(model.VirtualGenesisBlockHash) {
		return empty, nil
	}
	var cacheKey kColouringKey
	canCache := false
	if gMask.ok {
		cacheKey = kColouringKey{mask: gMask.mask, c: *C, g: *g, k: k, freeSearch: freeSearch}
		canCache = true
		if cached, hit := memo.kColouringMemo[cacheKey]; hit {
			return cached, nil
		}
	}

	// Lines 2-3.
	pastC, pastCMask, err := gm.getPastMemoizedIn(stagingArea, C, G, gMask, memo)
	if err != nil {
		return KColouringResult{}, err
	}
	res := empty
	if len(pastC) > 0 {
		parentsInG, err := gm.parentsInGIn(stagingArea, C, G, gMask, memo)
		if err != nil {
			return KColouringResult{}, err
		}
		rankC, err := gm.rank(stagingArea, C)
		if err != nil {
			return KColouringResult{}, err
		}
		agrees := func(B *externalapi.DomainHash) (bool, error) {
			return gm.agreesOver(stagingArea, B, C, g, memo)
		}
		res, err = gm.kColouringStepIn(stagingArea, parentsInG, pastC, pastCMask, G, gMask, g, k, freeSearch,
			agrees, rankC, memo)
		if err != nil {
			return KColouringResult{}, err
		}
	}
	if canCache {
		memo.kColouringMemo[cacheKey] = res
	}
	return res, nil
}

// kColouringStep is Algorithm 5 lines 4-17 for a block whose parents in G are parents and whose past in
// G is pastC.
func (gm *ghostdagManager) kColouringStep(stagingArea *model.StagingArea, parents, pastC,
	G []*externalapi.DomainHash, g *externalapi.DomainHash, k int, freeSearch bool,
	agrees func(B *externalapi.DomainHash) (bool, error), rankC int, memo *dagKnightMemo,
) (KColouringResult, error) {
	return gm.kColouringStepIn(stagingArea, parents, pastC, memo.setMask(pastC), G, memo.setMask(G), g, k,
		freeSearch, agrees, rankC, memo)
}

// kColouringStepIn is kColouringStep with the masks of pastC and G already known.
func (gm *ghostdagManager) kColouringStepIn(stagingArea *model.StagingArea, parents, pastC []*externalapi.DomainHash,
	pastCMask blockSetMask, G []*externalapi.DomainHash, gMask blockSetMask, g *externalapi.DomainHash, k int,
	freeSearch bool, agrees func(B *externalapi.DomainHash) (bool, error), rankC int, memo *dagKnightMemo,
) (KColouringResult, error) {
	// Lines 4-11.
	type parentResult struct {
		block *externalapi.DomainHash
		blues []*externalapi.DomainHash
		chain []*externalapi.DomainHash
	}
	// A block has few parents, so P lives on the stack in all but contrived DAGs.
	var resultsBuffer [8]parentResult
	P := resultsBuffer[:0]
	for _, B := range parents {
		agree, err := agrees(B)
		if err != nil {
			return KColouringResult{}, err
		}
		if !agree && !freeSearch && k <= rankC {
			continue
		}
		pastB, pastBMask, err := gm.getPastMemoizedIn(stagingArea, B, G, gMask, memo)
		if err != nil {
			return KColouringResult{}, err
		}
		res, err := gm.kColouringIn(stagingArea, B, pastB, pastBMask, g, k, freeSearch || !agree, memo)
		if err != nil {
			return KColouringResult{}, err
		}
		P = append(P, parentResult{block: B, blues: res.Blues, chain: res.Chain})
	}
	if len(P) == 0 {
		return KColouringResult{Blues: []*externalapi.DomainHash{}, Chain: []*externalapi.DomainHash{}}, nil
	}

	// Line 12: ties go to the larger hash.
	best := P[0]
	for _, candidate := range P[1:] {
		if len(candidate.blues) > len(best.blues) ||
			(len(candidate.blues) == len(best.blues) && best.block.Less(candidate.block)) {
			best = candidate
		}
	}
	Bmax := best.block

	// Line 13.
	bluesG := append(append(make([]*externalapi.DomainHash, 0, len(best.blues)+1+k), best.blues...), Bmax)
	chainG := append(append(make([]*externalapi.DomainHash, 0, len(best.chain)+1), best.chain...), Bmax)

	// Line 14: anticone(Bmax) within the past being coloured, in hash-based topological order.
	anticone, anticoneMask, err := gm.anticoneInWindowIn(stagingArea, Bmax, pastC, pastCMask, memo)
	if err != nil {
		return KColouringResult{}, err
	}
	anticone, err = gm.topoSortByHashInWindowIn(stagingArea, anticone, anticoneMask, memo)
	if err != nil {
		return KColouringResult{}, err
	}

	// Lines 15-16. Every block of bluesG outside past(Bmax) came from anticone(Bmax), so
	// |bluesG ∩ anticone(Bmax)| is the number added so far.
	chainMask := memo.setMask(chainG)
	added := 0
	for _, B := range anticone {
		if added >= k {
			break
		}
		n, err := gm.anticoneIntersectionSizeInWindowIn(stagingArea, B, chainG, chainMask, memo)
		if err != nil {
			return KColouringResult{}, err
		}
		if n <= k {
			bluesG = append(bluesG, B)
			added++
		}
	}
	return KColouringResult{Blues: bluesG, Chain: chainG}, nil
}

// UMCVoting implements Algorithm 6: vote(G, U, e) = sign(Σ_{B∈U} vote(future(B), U ∩ future(B), e)
// - |G \ U| + e), sign(x) = 1 for x ≥ 0 and -1 otherwise.
func (gm *ghostdagManager) UMCVoting(stagingArea *model.StagingArea, G, U []*externalapi.DomainHash, e int) (int, error) {
	return gm.umcVote(stagingArea, G, U, e)
}

// umcVote evaluates Algorithm 6 bottom-up. The recursive call for B ∈ U is on future_G(B), and inside
// it the call for C ∈ U ∩ future(B) is on future(C) ∩ future(B) = future(C): every sub-call depends on
// its block alone. So
//
//	vote(B) = sign(Σ_{C ∈ U ∩ future_G(B)} vote(C) - |future_G(B) \ U| + e)
//
// computed for U's blocks in order of growing future (a block's future strictly contains the future of
// every block in it), and the result is sign(Σ_{B∈U} vote(B) - |G \ U| + e). This is the paper's
// recursion exactly, with each sub-vote computed once instead of once per path to it.
func (gm *ghostdagManager) umcVote(stagingArea *model.StagingArea, G, U []*externalapi.DomainHash, e int) (int, error) {
	d, err := gm.newUMCVotingDAG(stagingArea, G)
	if err != nil {
		return 0, err
	}
	return gm.umcVoteOver(d, U, e), nil
}

// umcVotingDAG is the G of a UMC vote, indexed, with every block's future in G and the blocks ordered by
// growing future (a block's future strictly contains the future of every block in it, so each block comes
// after its whole future). Algorithm 3 votes over the same G = G \ future(r) for every k, so this is built
// once per representative, not once per k.
type umcVotingDAG struct {
	blocks      []*externalapi.DomainHash
	indexByHash map[externalapi.DomainHash]int
	futures     [][]int
	order       []int
}

func (gm *ghostdagManager) newUMCVotingDAG(stagingArea *model.StagingArea, G []*externalapi.DomainHash) (*umcVotingDAG, error) {
	G = filterNil(G)
	d := &umcVotingDAG{blocks: make([]*externalapi.DomainHash, 0, len(G)), indexByHash: make(map[externalapi.DomainHash]int, len(G))}
	for _, b := range G {
		if _, dup := d.indexByHash[*b]; dup {
			continue
		}
		d.indexByHash[*b] = len(d.blocks)
		d.blocks = append(d.blocks, b)
	}
	inG := make(map[externalapi.DomainHash]struct{}, len(d.blocks))
	for _, b := range d.blocks {
		inG[*b] = struct{}{}
	}
	d.futures = make([][]int, len(d.blocks))
	d.order = make([]int, len(d.blocks))
	for i, b := range d.blocks {
		future, err := gm.getFutureIn(stagingArea, b, inG)
		if err != nil {
			return nil, err
		}
		d.futures[i] = make([]int, len(future))
		for j, c := range future {
			d.futures[i][j] = d.indexByHash[*c]
		}
		d.order[i] = i
	}
	sort.SliceStable(d.order, func(i, j int) bool { return len(d.futures[d.order[i]]) < len(d.futures[d.order[j]]) })
	return d, nil
}

func (gm *ghostdagManager) umcVoteOver(G *umcVotingDAG, U []*externalapi.DomainHash, e int) int {
	// G holds at most maxMemoizedSubDAGBlocks blocks whenever it comes from a rank window, so the
	// scratch space usually fits on the stack.
	var inUBuffer [maxMemoizedSubDAGBlocks]bool
	var votesBuffer [maxMemoizedSubDAGBlocks]int
	var inU []bool
	var votes []int
	if len(G.blocks) <= maxMemoizedSubDAGBlocks {
		inU, votes = inUBuffer[:len(G.blocks)], votesBuffer[:len(G.blocks)]
	} else {
		inU, votes = make([]bool, len(G.blocks)), make([]int, len(G.blocks))
	}
	members := 0
	for _, b := range U {
		if i, ok := G.indexByHash[*b]; ok && !inU[i] {
			inU[i] = true
			members++
		}
	}
	total := 0
	for _, i := range G.order {
		if !inU[i] {
			continue
		}
		sum, outside := 0, 0
		for _, c := range G.futures[i] {
			if inU[c] {
				sum += votes[c]
			} else {
				outside++
			}
		}
		votes[i] = sign(sum - outside + e)
		total += votes[i]
	}
	return sign(total - (len(G.blocks) - members) + e)
}

func sign(x int) int {
	if x >= 0 {
		return 1
	}
	return -1
}

// getFutureInG returns all blocks in G that lie strictly in future(block), including blocks of a
// windowed G whose path from block passes through ancestors outside G.
func (gm *ghostdagManager) getFutureInG(stagingArea *model.StagingArea, block *externalapi.DomainHash, G []*externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	if block == nil || block.Equal(model.VirtualGenesisBlockHash) {
		return append([]*externalapi.DomainHash(nil), G...), nil
	}
	future := make([]*externalapi.DomainHash, 0, len(G))
	for _, x := range G {
		if x == nil || x.Equal(block) {
			continue
		}
		isDescendant, err := gm.dagTopologyManager.IsAncestorOf(stagingArea, block, x)
		if err != nil {
			return nil, err
		}
		if isDescendant {
			future = append(future, x)
		}
	}
	return future, nil
}

// getFuture returns the blocks of G reachable from block through children within G.
func (gm *ghostdagManager) getFuture(stagingArea *model.StagingArea, block *externalapi.DomainHash, G []*externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	return gm.getFutureIn(stagingArea, block, hashSet(G))
}

// getFutureIn is getFuture for a G given as a set.
func (gm *ghostdagManager) getFutureIn(stagingArea *model.StagingArea, block *externalapi.DomainHash,
	gSet map[externalapi.DomainHash]struct{},
) ([]*externalapi.DomainHash, error) {
	visited := map[externalapi.DomainHash]struct{}{*block: {}}
	queue := []*externalapi.DomainHash{block}
	var future []*externalapi.DomainHash
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if !current.Equal(block) {
			future = append(future, current)
		}
		children, err := gm.dagTopologyManager.Children(stagingArea, current)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			if _, inG := gSet[*child]; !inG {
				continue
			}
			if _, ok := visited[*child]; ok {
				continue
			}
			visited[*child] = struct{}{}
			queue = append(queue, child)
		}
	}
	return future, nil
}

// rank returns rank_G(C) for Algorithm 5 line 9: the DAGKnight rank C's own chain parent was chosen
// with, which GHOSTDAG stores in the block's DynamicK field (0 if C's parents did not conflict) and
// colors C with.
//
// Definition 5 asks for the rank of the conflict of C's parents at G's own genesis. The stored value is
// the rank of the first, deepest conflict among C's parents; the two coincide whenever G's genesis is
// that conflict's latest common chain ancestor, and line 9 is only reached when a parent of C disagrees
// with C over G, i.e. when C's parents do conflict at or below G's genesis.
func (gm *ghostdagManager) rank(stagingArea *model.StagingArea, C *externalapi.DomainHash) (int, error) {
	gd, err := gm.ghostdagDataStore.Get(gm.databaseContext, stagingArea, C, false)
	if err != nil {
		return 0, err
	}
	return int(gd.DynamicK()), nil
}

// getPast returns all ancestors of block that are in G, reached through parents within G.
// getPastMemoized is getPast, remembered per (G, block) for the duration of memo.
func (gm *ghostdagManager) getPastMemoized(stagingArea *model.StagingArea, block *externalapi.DomainHash,
	G []*externalapi.DomainHash, memo *dagKnightMemo,
) ([]*externalapi.DomainHash, error) {
	past, _, err := gm.getPastMemoizedIn(stagingArea, block, G, memo.setMask(G), memo)
	return past, err
}

type pastMemoEntry struct {
	past []*externalapi.DomainHash
	mask blockSetMask
}

// getPastMemoizedIn is getPastMemoized for a G whose mask is known. It also returns the past's mask.
func (gm *ghostdagManager) getPastMemoizedIn(stagingArea *model.StagingArea, block *externalapi.DomainHash,
	G []*externalapi.DomainHash, gMask blockSetMask, memo *dagKnightMemo,
) ([]*externalapi.DomainHash, blockSetMask, error) {
	if !gMask.ok {
		past, err := gm.getPast(stagingArea, block, G)
		if err != nil {
			return nil, blockSetMask{}, err
		}
		return past, memo.setMask(past), nil
	}
	key := pastKey{mask: gMask.mask, block: *block}
	if entry, hit := memo.pastMemo[key]; hit {
		return entry.past, entry.mask, nil
	}
	past, pastMask, err := gm.pastInWindowIn(stagingArea, block, G, gMask, memo)
	if err != nil {
		return nil, blockSetMask{}, err
	}
	memo.pastMemo[key] = pastMemoEntry{past: past, mask: pastMask}
	return past, pastMask, nil
}

func (gm *ghostdagManager) getPast(stagingArea *model.StagingArea, block *externalapi.DomainHash, G []*externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	gSet := hashSet(G)
	visited := map[externalapi.DomainHash]struct{}{*block: {}}
	queue := []*externalapi.DomainHash{block}
	var past []*externalapi.DomainHash
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if !current.Equal(block) {
			past = append(past, current)
		}
		parents, err := gm.dagTopologyManager.Parents(stagingArea, current)
		if err != nil {
			return nil, err
		}
		for _, parent := range parents {
			if _, inG := gSet[*parent]; !inG {
				continue
			}
			if _, ok := visited[*parent]; ok {
				continue
			}
			visited[*parent] = struct{}{}
			queue = append(queue, parent)
		}
	}
	return past, nil
}

// getAnticoneInG returns the blocks of G that are in the anticone of block.
func (gm *ghostdagManager) getAnticoneInG(stagingArea *model.StagingArea, block *externalapi.DomainHash, G []*externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	anticone := make([]*externalapi.DomainHash, 0)
	for _, candidate := range G {
		if candidate == nil || candidate.Equal(block) {
			continue
		}
		candidateIsAncestor, err := gm.dagTopologyManager.IsAncestorOf(stagingArea, candidate, block)
		if err != nil {
			return nil, err
		}
		if candidateIsAncestor {
			continue
		}
		blockIsAncestor, err := gm.dagTopologyManager.IsAncestorOf(stagingArea, block, candidate)
		if err != nil {
			return nil, err
		}
		if !blockIsAncestor {
			anticone = append(anticone, candidate)
		}
	}
	return anticone, nil
}

// referenceTopoSortByHash is the original map-heavy O(n² log n) hash-based bottom-up topological
// sort (Algorithm 2 line 15, Algorithm 5 line 14): every block after its ancestors among blocks, and
// among the blocks whose ancestors among blocks have all been placed, the smallest hash first. It is
// kept strictly as an equivalence oracle for topoSortByHash; production callers use the bitset-Kahn
// implementation below.
func (gm *ghostdagManager) referenceTopoSortByHash(stagingArea *model.StagingArea, blocks []*externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	if len(blocks) <= 1 {
		return append([]*externalapi.DomainHash(nil), blocks...), nil
	}
	// A block's ancestors among blocks are reachable through parent edges that may leave the set, so
	// dependencies are taken from reachability, not from direct parents.
	pending := make(map[externalapi.DomainHash]int, len(blocks))
	dependents := make(map[externalapi.DomainHash][]*externalapi.DomainHash, len(blocks))
	for _, b := range blocks {
		pending[*b] = 0
	}
	for _, a := range blocks {
		for _, b := range blocks {
			if a.Equal(b) {
				continue
			}
			isAncestor, err := gm.dagTopologyManager.IsAncestorOf(stagingArea, a, b)
			if err != nil {
				return nil, err
			}
			if isAncestor {
				pending[*b]++
				dependents[*a] = append(dependents[*a], b)
			}
		}
	}
	ready := make([]*externalapi.DomainHash, 0, len(blocks))
	for _, b := range blocks {
		if pending[*b] == 0 {
			ready = append(ready, b)
		}
	}
	sorted := make([]*externalapi.DomainHash, 0, len(blocks))
	for len(ready) > 0 {
		sort.Slice(ready, func(i, j int) bool { return ready[i].Less(ready[j]) })
		next := ready[0]
		ready = ready[1:]
		sorted = append(sorted, next)
		for _, d := range dependents[*next] {
			pending[*d]--
			if pending[*d] == 0 {
				ready = append(ready, d)
			}
		}
	}
	if len(sorted) != len(pending) {
		return nil, errors.New("topoSortByHash: cycle in ancestry")
	}
	return sorted, nil
}

// topoSortByHash returns blocks in the paper's "hash-based bottom-up topological order" (Algorithm 2
// line 15, Algorithm 5 line 14): every block after its ancestors among blocks, and among the blocks
// whose ancestors among blocks have all been placed, the smallest hash first.
//
// It is a bitset Kahn sort: ancestor relations are computed once per pair and then all bookkeeping is
// bit operations plus a hash-ordered heap, producing the exact same order as referenceTopoSortByHash
// without the per-pop slice re-sort and map churn.
func (gm *ghostdagManager) topoSortByHash(stagingArea *model.StagingArea, blocks []*externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	if len(blocks) <= 1 {
		return append([]*externalapi.DomainHash(nil), blocks...), nil
	}
	n := len(blocks)
	if n > maxMemoizedSubDAGBlocks {
		// subDAGMask is 256 bits; beyond that fall back to the reference implementation.
		return gm.referenceTopoSortByHash(stagingArea, blocks)
	}
	// anc[i] is the mask of strict ancestors of blocks[i] that are also in blocks (transitive
	// closure via IsAncestorOf, matching referenceTopoSortByHash).
	anc := make([]subDAGMask, n)
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			if i == j {
				continue
			}
			isAncestor, err := gm.dagTopologyManager.IsAncestorOf(stagingArea, blocks[j], blocks[i])
			if err != nil {
				return nil, err
			}
			if isAncestor {
				anc[i].set(j)
			}
		}
	}
	// desc[j] is the mask of strict descendants of blocks[j] within blocks (the dependents).
	desc := make([]subDAGMask, n)
	pending := make([]int, n)
	ready := &topoHashHeap{blocks: blocks}
	for i := 0; i < n; i++ {
		cnt := 0
		for w := range anc[i] {
			word := anc[i][w]
			for word != 0 {
				j := int(uint(w)<<6 | uint(bits.TrailingZeros64(word)))
				word &= word - 1
				desc[j].set(i)
				cnt++
			}
		}
		pending[i] = cnt
		if cnt == 0 {
			ready.indices = append(ready.indices, i)
		}
	}
	heap.Init(ready)
	sorted := make([]*externalapi.DomainHash, 0, n)
	for ready.Len() > 0 {
		next := heap.Pop(ready).(int)
		sorted = append(sorted, blocks[next])
		for w := range desc[next] {
			word := desc[next][w]
			for word != 0 {
				d := int(uint(w)<<6 | uint(bits.TrailingZeros64(word)))
				word &= word - 1
				pending[d]--
				if pending[d] == 0 {
					heap.Push(ready, d)
				}
			}
		}
	}
	if len(sorted) != n {
		return nil, errors.New("topoSortByHash: cycle in ancestry")
	}
	return sorted, nil
}

// topoHashHeap orders block indices by their hashes, smallest first, for the Kahn ready set.
type topoHashHeap struct {
	blocks  []*externalapi.DomainHash
	indices []int
}

func (h *topoHashHeap) Len() int { return len(h.indices) }
func (h *topoHashHeap) Less(i, j int) bool {
	return h.blocks[h.indices[i]].Less(h.blocks[h.indices[j]])
}
func (h *topoHashHeap) Swap(i, j int) { h.indices[i], h.indices[j] = h.indices[j], h.indices[i] }
func (h *topoHashHeap) Push(x any)    { h.indices = append(h.indices, x.(int)) }
func (h *topoHashHeap) Pop() any {
	last := h.indices[len(h.indices)-1]
	h.indices = h.indices[:len(h.indices)-1]
	return last
}

// boundedLCACache is a bounded, thread-safe cache of latestCommonChainAncestor results, keyed by a
// canonical pair of block hashes (min, max). Entries are evicted FIFO when the capacity is exceeded,
// so memory growth is bounded. It is only consulted for blocks with committed GHOSTDAG data, and is
// cleared when that data is replaced (see ghostdagManager.ClearPersistentLCACache).
type boundedLCACache struct {
	mu      sync.RWMutex
	entries map[[2]externalapi.DomainHash]*externalapi.DomainHash
	order   [][2]externalapi.DomainHash
	cap     int
}

// newBoundedLCACache returns an empty cache of at most cap entries. Nothing is allocated up front: a
// consensus builds a ghostdagManager for every block level, 226 of them, and preallocating each one's
// map and order slice for 10,000 entries held 422 MB that only level 0 fills - all of it scanned by
// the garbage collector on every cycle, since the map's values are pointers.
func newBoundedLCACache(cap int) *boundedLCACache {
	return &boundedLCACache{
		entries: make(map[[2]externalapi.DomainHash]*externalapi.DomainHash),
		cap:     cap,
	}
}

func (c *boundedLCACache) get(key [2]externalapi.DomainHash) (*externalapi.DomainHash, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	v, ok := c.entries[key]
	return v, ok
}

func (c *boundedLCACache) put(key [2]externalapi.DomainHash, lca *externalapi.DomainHash) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; exists {
		c.entries[key] = lca
		return
	}
	if len(c.entries) >= c.cap {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
	c.entries[key] = lca
	c.order = append(c.order, key)
}

func (c *boundedLCACache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[[2]externalapi.DomainHash]*externalapi.DomainHash)
	c.order = nil
}

func (c *boundedLCACache) len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.entries)
}
