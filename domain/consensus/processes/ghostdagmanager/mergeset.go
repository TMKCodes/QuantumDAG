package ghostdagmanager

import (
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
	return gm.topoSortByHash(stagingArea, mergeSetSlice)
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
	rest, err = gm.topoSortByHash(stagingArea, rest)
	if err != nil {
		return nil, err
	}
	return append([]*externalapi.DomainHash{selectedParent}, rest...), nil
}
