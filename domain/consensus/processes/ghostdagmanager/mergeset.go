package ghostdagmanager

import (
	"container/heap"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/pkg/errors"
)

func (gm *ghostdagManager) mergeSetWithoutSelectedParent(stagingArea *model.StagingArea,
	selectedParent *externalapi.DomainHash, blockParents []*externalapi.DomainHash, k externalapi.KType,
) ([]*externalapi.DomainHash, error) {
	mergeSetMap := make(map[externalapi.DomainHash]struct{}, k)
	mergeSetSlice := make([]*externalapi.DomainHash, 0, k)
	selectedParentPast := make(map[externalapi.DomainHash]struct{})
	queue := []*externalapi.DomainHash{}
	// Queueing all parents (other than the selected parent itself) for processing.
	for _, parent := range blockParents {
		if parent.Equal(selectedParent) {
			continue
		}
		mergeSetMap[*parent] = struct{}{}
		mergeSetSlice = append(mergeSetSlice, parent)
		queue = append(queue, parent)
	}

	for len(queue) > 0 {
		var current *externalapi.DomainHash
		current, queue = queue[0], queue[1:]
		// For each parent of the current block we check whether it is in the past of the selected parent. If not,
		// we add the it to the resulting anticone-set and queue it for further processing.
		currentParents, err := gm.dagTopologyManager.Parents(stagingArea, current)
		if err != nil {
			return nil, err
		}
		for _, parent := range currentParents {
			if _, ok := mergeSetMap[*parent]; ok {
				continue
			}

			if _, ok := selectedParentPast[*parent]; ok {
				continue
			}

			isAncestorOfSelectedParent, err := gm.dagTopologyManager.IsAncestorOf(stagingArea, parent, selectedParent)
			if err != nil {
				return nil, err
			}

			if isAncestorOfSelectedParent {
				selectedParentPast[*parent] = struct{}{}
				continue
			}

			mergeSetMap[*parent] = struct{}{}
			mergeSetSlice = append(mergeSetSlice, parent)
			queue = append(queue, parent)
		}
	}

	// DAGKnight's hash-based bottom-up topological order (Algorithm 2 line 15). GHOSTDAG visits the
	// candidates in this order, and GetSortedMergeSet returns it.
	return gm.topoSortMergeSetByHash(stagingArea, mergeSetSlice)
}

// topoSortMergeSetByHash returns a merge set in topoSortByHash's order, built from parent edges instead
// of ancestor queries between every pair of blocks.
//
// A merge set M = past(B) \ (past(SP) ∪ {SP}) is convex: on any parent path from b to a, both in M, every
// block c is in past(B), and c is not in past(SP) ∪ {SP} because then a, below c, would be too. So the
// ancestors of b within M are exactly what b's parents within M reach within M. While the placed blocks
// are closed under ancestry within M (each one was placed after its parents within M), "every parent
// within M is placed" and "every ancestor within M is placed" pick the same ready blocks, and taking the
// smallest ready hash each time yields the same order as topoSortByHash. This costs one parent lookup
// per block instead of up to |M|² reachability queries, which at the 800-block merge set limit took
// seconds per block.
//
// A merge set whose blocks have no stored relations (blocks under the pruning point) is sorted by
// topoSortByHash, which reads reachability instead.
func (gm *ghostdagManager) topoSortMergeSetByHash(stagingArea *model.StagingArea,
	mergeSet []*externalapi.DomainHash,
) ([]*externalapi.DomainHash, error) {
	n := len(mergeSet)
	if n <= 1 {
		return append([]*externalapi.DomainHash(nil), mergeSet...), nil
	}
	index := make(map[externalapi.DomainHash]int, n)
	for i, block := range mergeSet {
		index[*block] = i
	}
	if len(index) != n {
		// Repeats make topoSortByHash fail its cycle check; that case is left to it.
		return gm.topoSortByHash(stagingArea, mergeSet)
	}
	pending := make([]int, n)
	dependents := make([][]int, n)
	for i, block := range mergeSet {
		parents, err := gm.dagTopologyManager.Parents(stagingArea, block)
		if database.IsNotFoundError(err) {
			return gm.topoSortByHash(stagingArea, mergeSet)
		}
		if err != nil {
			return nil, err
		}
		for _, parent := range parents {
			if j, ok := index[*parent]; ok {
				pending[i]++
				dependents[j] = append(dependents[j], i)
			}
		}
	}
	ready := &topoHashHeap{blocks: mergeSet}
	for i := range mergeSet {
		if pending[i] == 0 {
			ready.indices = append(ready.indices, i)
		}
	}
	heap.Init(ready)
	sorted := make([]*externalapi.DomainHash, 0, n)
	for ready.Len() > 0 {
		next := heap.Pop(ready).(int)
		sorted = append(sorted, mergeSet[next])
		for _, d := range dependents[next] {
			pending[d]--
			if pending[d] == 0 {
				heap.Push(ready, d)
			}
		}
	}
	if len(sorted) != n {
		return nil, errors.New("topoSortMergeSetByHash: cycle in parents")
	}
	return sorted, nil
}

// GetSortedMergeSet returns the merge set of current in the order its transactions are accepted:
// the selected parent, then the rest of the merge set in DAGKnight's hash-based bottom-up topological
// order (Algorithm 2 line 15: order_p ∥ p ∥ anticone(p)), blue and red alike. It must be topological -
// a transaction is accepted only after the transactions it spends - and blue work no longer is: with
// DAGKnight choosing chain parents, a block can have less blue work than one of its parents.
func (gm *ghostdagManager) GetSortedMergeSet(stagingArea *model.StagingArea,
	current *externalapi.DomainHash,
) ([]*externalapi.DomainHash, error) {
	if current == nil {
		return nil, errors.Errorf("current hash is nil")
	}
	currentGhostdagData, err := gm.ghostdagDataStore.Get(gm.databaseContext, stagingArea, current, false)
	if database.IsNotFoundError(err) {
		log.Infof("GetSortedMergeSet failed to retrieve with %s\n", current)
		return nil, err
	}
	if err != nil {
		return nil, err
	}

	blueMergeSet := currentGhostdagData.MergeSetBlues()
	redMergeSet := currentGhostdagData.MergeSetReds()
	// If the current block is the genesis block:
	if len(blueMergeSet) == 0 {
		return []*externalapi.DomainHash{}, nil
	}
	selectedParent := currentGhostdagData.SelectedParent()
	rest := make([]*externalapi.DomainHash, 0, len(blueMergeSet)+len(redMergeSet)-1)
	for _, hash := range blueMergeSet {
		if !hash.Equal(selectedParent) {
			rest = append(rest, hash)
		}
	}
	rest = append(rest, redMergeSet...)
	rest, err = gm.topoSortMergeSetByHash(stagingArea, rest)
	if err != nil {
		return nil, err
	}
	return append([]*externalapi.DomainHash{selectedParent}, rest...), nil
}
