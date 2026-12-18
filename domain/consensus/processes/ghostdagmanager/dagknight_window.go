package ghostdagmanager

import (
	"math/bits"
	"sort"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// windowTopology is the DAG restricted to one complete DAGKnight rank window, read once per
// dagKnightChainParent call so the rank computation does not ask the stores the same questions again.
//
// A rank computation with a large rank asks hundreds of thousands of reachability questions about
// the same at most constants.MaxKColouringSize blocks: Algorithm 3 recolours past_G(r) for every k
// below the rank, and every colouring step takes anticones, topological sorts and anticone
// intersections. Each question is a reachability or relations store read through the staging area.
// Answered from bitsets, the same computation reads the stores once per window block.
//
// The answers are the same as the stores': a complete window is past[tips] ∩ future(g), which is
// convex - a block on a path between two of its blocks is in it (it is in past[tips] because the upper
// block is, and in future(g) because the lower block is) - so ancestry closed over in-window parent
// edges is the DAG's ancestry for every pair of window blocks, and g is an ancestor of every window
// block. Only dagKnightChainParent builds it, only for a complete window, and every query about a
// block outside it goes to the stores.
type windowTopology struct {
	// g is the window's genesis: the latest common chain ancestor of the tips whose conflict the window
	// decides. Every window block is in its future.
	g *externalapi.DomainHash
	// parents and children hold, for each window block, its parents and children in the window, in
	// the order dagTopologyManager returns them, so traversals visit blocks in the same order as
	// traversals through the stores.
	parents   [][]int
	children  [][]int
	childMask []subDAGMask
	// ancestors and descendants hold each window block's strict ancestors and descendants in the window.
	ancestors   []subDAGMask
	descendants []subDAGMask
	// outside remembers the stores' answers to ancestry questions involving a block outside the window.
	outside map[[2]externalapi.DomainHash]bool
}

func (m subDAGMask) has(i int) bool {
	return m[i>>6]&(1<<(uint(i)&63)) != 0
}

func (m *subDAGMask) set(i int) {
	m[i>>6] |= 1 << (uint(i) & 63)
}

func (m subDAGMask) intersects(other subDAGMask) bool {
	for i := range m {
		if m[i]&other[i] != 0 {
			return true
		}
	}
	return false
}

func (m subDAGMask) count() int {
	n := 0
	for _, w := range m {
		n += bits.OnesCount64(w)
	}
	return n
}

// blockSetMask is a list of blocks as a mask over a memo's index; ok is false when the memo has no
// index, or the list holds a nil entry or a block outside the index.
type blockSetMask struct {
	mask subDAGMask
	ok   bool
}

// setMask returns blocks as a mask over m's index.
func (m *dagKnightMemo) setMask(blocks []*externalapi.DomainHash) blockSetMask {
	if m == nil || m.indexByHash == nil {
		return blockSetMask{}
	}
	var mask subDAGMask
	for _, h := range blocks {
		if h == nil {
			return blockSetMask{}
		}
		i, ok := m.indexByHash[*h]
		if !ok {
			return blockSetMask{}
		}
		mask.set(i)
	}
	return blockSetMask{mask: mask, ok: true}
}

// inWindow reports whether set can be answered from m's window topology.
func (m *dagKnightMemo) inWindow(set blockSetMask) bool {
	return set.ok && m != nil && m.topology != nil
}

// newWindowTopology indexes the complete rank window memo indexes (newDAGKnightMemoForG(window)),
// whose genesis is g.
func (gm *ghostdagManager) newWindowTopology(stagingArea *model.StagingArea, memo *dagKnightMemo,
	g *externalapi.DomainHash,
) (*windowTopology, error) {
	n := len(memo.blocks)
	t := &windowTopology{
		g:           g,
		parents:     make([][]int, n),
		children:    make([][]int, n),
		childMask:   make([]subDAGMask, n),
		ancestors:   make([]subDAGMask, n),
		descendants: make([]subDAGMask, n),
		outside:     make(map[[2]externalapi.DomainHash]bool),
	}
	for i, block := range memo.blocks {
		parents, err := gm.dagTopologyManager.Parents(stagingArea, block)
		if err != nil {
			return nil, err
		}
		for _, parent := range parents {
			if j, ok := memo.indexByHash[*parent]; ok {
				t.parents[i] = append(t.parents[i], j)
			}
		}
		children, err := gm.dagTopologyManager.Children(stagingArea, block)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			if j, ok := memo.indexByHash[*child]; ok {
				t.children[i] = append(t.children[i], j)
				t.childMask[i].set(j)
			}
		}
	}

	done := make([]bool, n)
	var visit func(i int)
	visit = func(i int) {
		if done[i] {
			return
		}
		for _, p := range t.parents[i] {
			visit(p)
			for w := range t.ancestors[i] {
				t.ancestors[i][w] |= t.ancestors[p][w]
			}
			t.ancestors[i].set(p)
		}
		done[i] = true
	}
	for i := range n {
		visit(i)
	}
	for i := range n {
		for j := range n {
			if t.ancestors[j].has(i) {
				t.descendants[i].set(j)
			}
		}
	}
	return t, nil
}

// windowIndex returns block's index in memo's window topology.
func (m *dagKnightMemo) windowIndex(block *externalapi.DomainHash) (int, bool) {
	if m == nil || m.topology == nil || block == nil {
		return 0, false
	}
	i, ok := m.indexByHash[*block]
	return i, ok
}

// notAnticone is the mask of the window blocks outside i's anticone: its ancestors, its descendants
// and i itself.
func (t *windowTopology) notAnticone(i int) subDAGMask {
	var related subDAGMask
	for w := range related {
		related[w] = t.ancestors[i][w] | t.descendants[i][w]
	}
	related.set(i)
	return related
}

// isAncestorOfInWindow is dagTopologyManager.IsAncestorOf (reflexive), answered from the window.
func (gm *ghostdagManager) isAncestorOfInWindow(stagingArea *model.StagingArea, a, b *externalapi.DomainHash,
	memo *dagKnightMemo,
) (bool, error) {
	if memo == nil || memo.topology == nil {
		return gm.dagTopologyManager.IsAncestorOf(stagingArea, a, b)
	}
	j, bInWindow := memo.windowIndex(b)
	if bInWindow {
		if i, ok := memo.windowIndex(a); ok {
			return i == j || memo.topology.ancestors[j].has(i), nil
		}
		// Every window block is in the future of the window's genesis. The virtual genesis marker is
		// left to the stores.
		if a.Equal(memo.topology.g) && !a.Equal(model.VirtualGenesisBlockHash) {
			return true, nil
		}
	}
	key := [2]externalapi.DomainHash{*a, *b}
	if answer, ok := memo.topology.outside[key]; ok {
		return answer, nil
	}
	answer, err := gm.dagTopologyManager.IsAncestorOf(stagingArea, a, b)
	if err != nil {
		return false, err
	}
	memo.topology.outside[key] = answer
	return answer, nil
}

// tipsInWindow is getTipsInG, answered from the window.
func (gm *ghostdagManager) tipsInWindow(stagingArea *model.StagingArea, G []*externalapi.DomainHash,
	memo *dagKnightMemo,
) []*externalapi.DomainHash {
	return gm.tipsInWindowIn(stagingArea, G, memo.setMask(G), memo)
}

func (gm *ghostdagManager) tipsInWindowIn(stagingArea *model.StagingArea, G []*externalapi.DomainHash,
	gMask blockSetMask, memo *dagKnightMemo,
) []*externalapi.DomainHash {
	if !memo.inWindow(gMask) {
		return gm.getTipsInG(stagingArea, G)
	}
	var tips []*externalapi.DomainHash
	for _, b := range G {
		if !memo.topology.childMask[memo.indexByHash[*b]].intersects(gMask.mask) {
			tips = append(tips, b)
		}
	}
	return tips
}

// parentsInGIn returns C's parents that are in G, in dagTopologyManager.Parents order.
func (gm *ghostdagManager) parentsInGIn(stagingArea *model.StagingArea, C *externalapi.DomainHash,
	G []*externalapi.DomainHash, gMask blockSetMask, memo *dagKnightMemo,
) ([]*externalapi.DomainHash, error) {
	if i, ok := memo.windowIndex(C); ok && memo.inWindow(gMask) {
		parents := memo.topology.parents[i]
		parentsInG := make([]*externalapi.DomainHash, 0, len(parents))
		for _, p := range parents {
			if gMask.mask.has(p) {
				parentsInG = append(parentsInG, memo.blocks[p])
			}
		}
		return parentsInG, nil
	}
	inG := hashSet(G)
	parents, err := gm.dagTopologyManager.Parents(stagingArea, C)
	if err != nil {
		return nil, err
	}
	parentsInG := make([]*externalapi.DomainHash, 0, len(parents))
	for _, B := range parents {
		if _, ok := inG[*B]; ok {
			parentsInG = append(parentsInG, B)
		}
	}
	return parentsInG, nil
}

// pastInWindow is getPast, answered from the window: the same breadth-first walk through parents in G.
func (gm *ghostdagManager) pastInWindow(stagingArea *model.StagingArea, block *externalapi.DomainHash,
	G []*externalapi.DomainHash, memo *dagKnightMemo,
) ([]*externalapi.DomainHash, error) {
	past, _, err := gm.pastInWindowIn(stagingArea, block, G, memo.setMask(G), memo)
	return past, err
}

// pastInWindowIn is pastInWindow for a G whose mask is known. It also returns the past's mask.
func (gm *ghostdagManager) pastInWindowIn(stagingArea *model.StagingArea, block *externalapi.DomainHash,
	G []*externalapi.DomainHash, gMask blockSetMask, memo *dagKnightMemo,
) ([]*externalapi.DomainHash, blockSetMask, error) {
	if i, ok := memo.windowIndex(block); ok && memo.inWindow(gMask) {
		past, pastMask := memo.walkWindow(i, gMask.mask, memo.topology.parents)
		return past, blockSetMask{mask: pastMask, ok: true}, nil
	}
	past, err := gm.getPast(stagingArea, block, G)
	if err != nil {
		return nil, blockSetMask{}, err
	}
	return past, memo.setMask(past), nil
}

// futureInWindow is getFuture, answered from the window: the same breadth-first walk through children
// in G.
func (gm *ghostdagManager) futureInWindow(stagingArea *model.StagingArea, block *externalapi.DomainHash,
	G []*externalapi.DomainHash, memo *dagKnightMemo,
) ([]*externalapi.DomainHash, error) {
	gMask := memo.setMask(G)
	if i, ok := memo.windowIndex(block); ok && memo.inWindow(gMask) {
		future, _ := memo.walkWindow(i, gMask.mask, memo.topology.children)
		return future, nil
	}
	return gm.getFuture(stagingArea, block, G)
}

// walkWindow walks edges breadth-first from start, through blocks of mask only, and returns the blocks
// reached (start excluded) in the order reached, and their mask.
func (m *dagKnightMemo) walkWindow(start int, mask subDAGMask, edges [][]int) ([]*externalapi.DomainHash, subDAGMask) {
	var queueBuffer [maxMemoizedSubDAGBlocks]int
	queue, reachedMask := walkWindowInto(queueBuffer[:0], start, mask, edges)
	reached := make([]*externalapi.DomainHash, len(queue)-1)
	for j, i := range queue[1:] {
		reached[j] = m.blocks[i]
	}
	return reached, reachedMask
}

// walkWindowInto is walkWindow's traversal: it appends start and then the blocks reached, in the order
// reached, to queue, and returns it with the mask of the blocks reached (start excluded).
func walkWindowInto(queue []int, start int, mask subDAGMask, edges [][]int) ([]int, subDAGMask) {
	var visited, reachedMask subDAGMask
	visited.set(start)
	queue = append(queue, start)
	for head := 0; head < len(queue); head++ {
		for _, next := range edges[queue[head]] {
			if !mask.has(next) || visited.has(next) {
				continue
			}
			visited.set(next)
			reachedMask.set(next)
			queue = append(queue, next)
		}
	}
	return queue, reachedMask
}

// futureInGInWindow is getFutureInG, answered from the window.
func (gm *ghostdagManager) futureInGInWindow(stagingArea *model.StagingArea, block *externalapi.DomainHash,
	G []*externalapi.DomainHash, memo *dagKnightMemo,
) ([]*externalapi.DomainHash, error) {
	gMask := memo.setMask(G)
	if !memo.inWindow(gMask) {
		return gm.getFutureInG(stagingArea, block, G)
	}
	i, blockInWindow := memo.windowIndex(block)
	if !blockInWindow && (block == nil || !block.Equal(memo.topology.g)) {
		return gm.getFutureInG(stagingArea, block, G)
	}
	future := make([]*externalapi.DomainHash, 0, len(G))
	for _, x := range G {
		if x.Equal(block) {
			continue
		}
		// Every window block is in the future of the window's genesis.
		if !blockInWindow || memo.topology.ancestors[memo.indexByHash[*x]].has(i) {
			future = append(future, x)
		}
	}
	return future, nil
}

// anticoneInWindow is getAnticoneInG, answered from the window.
func (gm *ghostdagManager) anticoneInWindow(stagingArea *model.StagingArea, block *externalapi.DomainHash,
	G []*externalapi.DomainHash, memo *dagKnightMemo,
) ([]*externalapi.DomainHash, error) {
	anticone, _, err := gm.anticoneInWindowIn(stagingArea, block, G, memo.setMask(G), memo)
	return anticone, err
}

// anticoneInWindowIn is anticoneInWindow for a G whose mask is known. It also returns the anticone's mask.
func (gm *ghostdagManager) anticoneInWindowIn(stagingArea *model.StagingArea, block *externalapi.DomainHash,
	G []*externalapi.DomainHash, gMask blockSetMask, memo *dagKnightMemo,
) ([]*externalapi.DomainHash, blockSetMask, error) {
	i, ok := memo.windowIndex(block)
	if !ok || !memo.inWindow(gMask) {
		anticone, err := gm.getAnticoneInG(stagingArea, block, G)
		if err != nil {
			return nil, blockSetMask{}, err
		}
		return anticone, memo.setMask(anticone), nil
	}
	related := memo.topology.notAnticone(i)
	var anticoneMask subDAGMask
	for w := range anticoneMask {
		anticoneMask[w] = gMask.mask[w] &^ related[w]
	}
	anticone := make([]*externalapi.DomainHash, 0, anticoneMask.count())
	for _, candidate := range G {
		if anticoneMask.has(memo.indexByHash[*candidate]) {
			anticone = append(anticone, candidate)
		}
	}
	return anticone, blockSetMask{mask: anticoneMask, ok: true}, nil
}

// anticoneIntersectionSizeInWindow is anticoneIntersectionSize, answered from the window.
func (gm *ghostdagManager) anticoneIntersectionSizeInWindow(stagingArea *model.StagingArea,
	B *externalapi.DomainHash, blocks []*externalapi.DomainHash, memo *dagKnightMemo,
) (int, error) {
	return gm.anticoneIntersectionSizeInWindowIn(stagingArea, B, blocks, memo.setMask(blocks), memo)
}

// anticoneIntersectionSizeInWindowIn is anticoneIntersectionSizeInWindow for blocks whose mask is known.
func (gm *ghostdagManager) anticoneIntersectionSizeInWindowIn(stagingArea *model.StagingArea,
	B *externalapi.DomainHash, blocks []*externalapi.DomainHash, blocksMask blockSetMask, memo *dagKnightMemo,
) (int, error) {
	i, ok := memo.windowIndex(B)
	// anticoneIntersectionSize counts list entries; a mask counts each block once, so it is used only
	// for a list without repeats.
	if !ok || !memo.inWindow(blocksMask) || blocksMask.mask.count() != len(blocks) {
		return gm.anticoneIntersectionSize(stagingArea, B, blocks)
	}
	related := memo.topology.notAnticone(i)
	n := 0
	for w := range related {
		n += bits.OnesCount64(blocksMask.mask[w] &^ related[w])
	}
	return n, nil
}

// topoSortByHashInWindow is topoSortByHash, answered from the window.
func (gm *ghostdagManager) topoSortByHashInWindow(stagingArea *model.StagingArea, blocks []*externalapi.DomainHash,
	memo *dagKnightMemo,
) ([]*externalapi.DomainHash, error) {
	return gm.topoSortByHashInWindowIn(stagingArea, blocks, memo.setMask(blocks), memo)
}

// topoSortByHashInWindowIn is topoSortByHashInWindow for blocks whose mask is known: every block after
// its ancestors among blocks, the smallest hash first among the blocks ready to be placed.
func (gm *ghostdagManager) topoSortByHashInWindowIn(stagingArea *model.StagingArea, blocks []*externalapi.DomainHash,
	blocksMask blockSetMask, memo *dagKnightMemo,
) ([]*externalapi.DomainHash, error) {
	if len(blocks) <= 1 {
		return append([]*externalapi.DomainHash(nil), blocks...), nil
	}
	// Repeats make topoSortByHash fail its cycle check; that case is left to it.
	if !memo.inWindow(blocksMask) || blocksMask.mask.count() != len(blocks) {
		return gm.topoSortByHash(stagingArea, blocks)
	}
	t := memo.topology
	order, rankOf := memo.hashOrder()
	// ready holds the blocks whose ancestors among blocks are all placed, as a mask over hash ranks, so
	// its lowest set bit is the smallest ready hash.
	var pending [maxMemoizedSubDAGBlocks]int
	var ready subDAGMask
	for _, b := range blocks {
		i := memo.indexByHash[*b]
		n := 0
		for w := range blocksMask.mask {
			n += bits.OnesCount64(t.ancestors[i][w] & blocksMask.mask[w])
		}
		pending[i] = n
		if n == 0 {
			ready.set(rankOf[i])
		}
	}
	sorted := make([]*externalapi.DomainHash, 0, len(blocks))
	for {
		rank, ok := ready.popLowest()
		if !ok {
			break
		}
		next := order[rank]
		sorted = append(sorted, memo.blocks[next])
		for w := range blocksMask.mask {
			dependents := t.descendants[next][w] & blocksMask.mask[w]
			for dependents != 0 {
				d := w<<6 | bits.TrailingZeros64(dependents)
				dependents &= dependents - 1
				pending[d]--
				if pending[d] == 0 {
					ready.set(rankOf[d])
				}
			}
		}
	}
	return sorted, nil
}

// popLowest clears m's lowest set bit and returns its position, or false when m is empty.
func (m *subDAGMask) popLowest() (int, bool) {
	for w := range m {
		if m[w] != 0 {
			bit := bits.TrailingZeros64(m[w])
			m[w] &= m[w] - 1
			return w<<6 | bit, true
		}
	}
	return 0, false
}

// hashOrder returns the memo's indexed blocks sorted by hash, as indices (order[rank] is the index of
// the rank-th smallest hash), and each index's rank. It is computed once per memo.
func (m *dagKnightMemo) hashOrder() (order []int, rankOf []int) {
	if m.hashOrderByRank == nil {
		order = make([]int, len(m.blocks))
		for i := range order {
			order[i] = i
		}
		sort.Slice(order, func(a, b int) bool { return m.blocks[order[a]].Less(m.blocks[order[b]]) })
		rankOf = make([]int, len(m.blocks))
		for rank, i := range order {
			rankOf[i] = rank
		}
		m.hashOrderByRank, m.hashRankOf = order, rankOf
	}
	return m.hashOrderByRank, m.hashRankOf
}

// umcVotingDAGInWindow is newUMCVotingDAG, answered from the window.
func (gm *ghostdagManager) umcVotingDAGInWindow(stagingArea *model.StagingArea, G []*externalapi.DomainHash,
	memo *dagKnightMemo,
) (*umcVotingDAG, error) {
	G = filterNil(G)
	gMask := memo.setMask(G)
	if !memo.inWindow(gMask) {
		return gm.newUMCVotingDAG(stagingArea, G)
	}
	d := &umcVotingDAG{blocks: make([]*externalapi.DomainHash, 0, len(G)), indexByHash: make(map[externalapi.DomainHash]int, len(G))}
	for _, b := range G {
		if _, dup := d.indexByHash[*b]; dup {
			continue
		}
		d.indexByHash[*b] = len(d.blocks)
		d.blocks = append(d.blocks, b)
	}
	// localOf maps a window index to its block's index in d, so the futures are translated without
	// hashing.
	var localOf [maxMemoizedSubDAGBlocks]int
	windowIndices := make([]int, len(d.blocks))
	for i, b := range d.blocks {
		windowIndices[i] = memo.indexByHash[*b]
		localOf[windowIndices[i]] = i
	}
	d.futures = make([][]int, len(d.blocks))
	d.order = make([]int, len(d.blocks))
	var queueBuffer [maxMemoizedSubDAGBlocks]int
	for i := range d.blocks {
		queue, _ := walkWindowInto(queueBuffer[:0], windowIndices[i], gMask.mask, memo.topology.children)
		future := make([]int, len(queue)-1)
		for j, w := range queue[1:] {
			future[j] = localOf[w]
		}
		d.futures[i] = future
		d.order[i] = i
	}
	sort.SliceStable(d.order, func(i, j int) bool { return len(d.futures[d.order[i]]) < len(d.futures[d.order[j]]) })
	return d, nil
}
