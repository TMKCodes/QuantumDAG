package dagtraversalmanager_test

import (
	"reflect"
	"sort"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/hashset"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/pkg/errors"
)

// TestBlockWindow checks the DAA window against its definition: the windowSize blocks of a block's past,
// genesis excluded, with the highest DAA score, ties to the larger hash. DAA score is the size of a block's
// past, so neither blue work nor the colouring has any say in which blocks the window holds.
func TestBlockWindow(t *testing.T) {
	dag := []struct {
		parents []string
		id      string // id is a virtual entity that is used only for tests so we can define relations between blocks without knowing their hash
	}{
		{parents: []string{"A"}, id: "B"},
		{parents: []string{"B"}, id: "C"},
		{parents: []string{"B"}, id: "D"},
		{parents: []string{"C", "D"}, id: "E"},
		{parents: []string{"C", "D"}, id: "F"},
		{parents: []string{"A"}, id: "G"},
		{parents: []string{"G"}, id: "H"},
		{parents: []string{"H", "F"}, id: "I"},
		{parents: []string{"I"}, id: "J"},
		{parents: []string{"J"}, id: "K"},
		{parents: []string{"K"}, id: "L"},
		{parents: []string{"L"}, id: "M"},
		{parents: []string{"M"}, id: "N"},
		{parents: []string{"N"}, id: "O"},
	}
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		consensusConfig.K = 1
		factory := consensus.NewFactory()
		tc, tearDown, err := factory.NewTestConsensus(consensusConfig, "TestBlockWindow")
		if err != nil {
			t.Fatalf("NewTestConsensus: %s", err)
		}
		defer tearDown(false)

		windowSize := 10
		blockByIDMap := make(map[string]*externalapi.DomainHash)
		idByBlockMap := make(map[externalapi.DomainHash]string)
		blockByIDMap["A"] = consensusConfig.GenesisHash
		idByBlockMap[*consensusConfig.GenesisHash] = "A"
		parentsByID := map[string][]string{"A": nil}

		for _, blockData := range dag {
			parents := hashset.New()
			for _, parentID := range blockData.parents {
				parent := blockByIDMap[parentID]
				parents.Add(parent)
			}

			block, _, err := tc.AddBlock(parents.ToSlice(), nil, nil)
			if err != nil {
				t.Fatalf("AddBlock: %+v", err)
			}

			blockByIDMap[blockData.id] = block
			idByBlockMap[*block] = blockData.id
			parentsByID[blockData.id] = blockData.parents

			stagingArea := model.NewStagingArea()

			window, err := tc.DAGTraversalManager().BlockWindow(stagingArea, block, windowSize)
			if err != nil {
				t.Fatalf("BlockWindow: %s", err)
			}

			// The reference: every block of the past but genesis, by DAA score then hash, highest first.
			past := map[string]struct{}{}
			queue := append([]string(nil), blockData.parents...)
			for len(queue) > 0 {
				id := queue[0]
				queue = queue[1:]
				if _, ok := past[id]; ok {
					continue
				}
				past[id] = struct{}{}
				queue = append(queue, parentsByID[id]...)
			}
			delete(past, "A")
			daaScore := make(map[string]uint64, len(past))
			reference := make([]*externalapi.DomainHash, 0, len(past))
			for id := range past {
				score, err := tc.DAABlocksStore().DAAScore(tc.DatabaseContext(), stagingArea, blockByIDMap[id])
				if err != nil {
					t.Fatalf("DAAScore(%s): %+v", id, err)
				}
				daaScore[id] = score
				reference = append(reference, blockByIDMap[id])
			}
			rankAbove := func(a, b *externalapi.DomainHash) bool {
				if sa, sb := daaScore[idByBlockMap[*a]], daaScore[idByBlockMap[*b]]; sa != sb {
					return sa > sb
				}
				return b.Less(a)
			}
			sort.Slice(reference, func(i, j int) bool { return rankAbove(reference[i], reference[j]) })
			if len(reference) > windowSize {
				reference = reference[:windowSize]
			}
			sort.Slice(window, func(i, j int) bool { return rankAbove(window[i], window[j]) })
			expectedIDs := make([]string, len(reference))
			for i, hash := range reference {
				expectedIDs[i] = idByBlockMap[*hash]
			}
			if err := checkWindowIDs(window, expectedIDs, idByBlockMap); err != nil {
				t.Errorf("Unexpected values for window for block %s: %s", blockData.id, err)
			}
		}
	})
}

func checkWindowIDs(window []*externalapi.DomainHash, expectedIDs []string, idByBlockMap map[externalapi.DomainHash]string) error {
	ids := make([]string, len(window))
	for i, node := range window {
		ids[i] = idByBlockMap[*node]
	}
	if !reflect.DeepEqual(ids, expectedIDs) {
		return errors.Errorf("window expected to have blocks %s but got %s", expectedIDs, ids)
	}
	return nil
}
