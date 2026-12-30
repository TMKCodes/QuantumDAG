package pruningmanager_test

import (
	"math/rand"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/pruningmanager"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig/dagtest"
)

// TestHistoryDeletionPlanIsParentsFirst checks on random DAGs that history is deleted parents before children. Blue work
// does not give that order: DAGKnight chooses the selected parent by rank, so another parent can have at least as much
// blue work as its child. The test fails if no planned block has such a parent, since it would then prove nothing.
func TestHistoryDeletionPlanIsParentsFirst(t *testing.T) {
	inversions := 0
	for seed := int64(1); seed <= 6; seed++ {
		inversions += checkHistoryDeletionOrder(t, seed)
	}
	if inversions == 0 {
		t.Fatalf("no planned block has a parent with as much blue work: the DAGs no longer test the order")
	}
}

// checkHistoryDeletionOrder returns how many parents in the plan have at least as much blue work as their child.
func checkHistoryDeletionOrder(t *testing.T, seed int64) (inversions int) {
	config := &consensus.Config{Params: dagtest.MainnetParams()}
	config.SkipProofOfWork = true
	config.DisableDifficultyAdjustment = true
	config.DifficultyAdjustmentWindowSize = 3

	tc, teardown, err := consensus.NewFactory().NewTestConsensus(config, "TestHistoryDeletionPlanIsParentsFirst")
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardown(false)

	// Each block names the tips of the DAG as it was up to 6 blocks earlier, like a miner with network delay.
	random := rand.New(rand.NewSource(seed))
	blocks := []*externalapi.DomainHash{config.GenesisHash}
	parentsOf := map[externalapi.DomainHash][]*externalapi.DomainHash{}
	add := func(delay int) *externalapi.DomainHash {
		seen := blocks[:max(1, len(blocks)-delay)]
		hasChild := map[externalapi.DomainHash]struct{}{}
		for _, block := range seen {
			for _, parent := range parentsOf[*block] {
				hasChild[*parent] = struct{}{}
			}
		}
		var tips []*externalapi.DomainHash
		for _, block := range seen {
			if _, ok := hasChild[*block]; !ok {
				tips = append(tips, block)
			}
		}
		block, _, err := tc.AddBlock(tips, nil, nil)
		if err != nil {
			t.Fatalf("seed %d: AddBlock #%d: %+v", seed, len(blocks), err)
		}
		parentsOf[*block] = tips
		blocks = append(blocks, block)
		return block
	}
	for range 80 {
		add(random.Intn(7))
	}
	var deletionPoint *externalapi.DomainHash
	for range 10 {
		deletionPoint = add(0)
	}

	plan, err := pruningmanager.PlanHistoryDeletionBelow(tc.PruningManager(), deletionPoint)
	if err != nil {
		t.Fatalf("seed %d: planHistoryDeletion: %+v", seed, err)
	}
	if len(plan) < 80 {
		t.Fatalf("seed %d: the plan has %d blocks, want at least the 80 random ones", seed, len(plan))
	}
	position := make(map[externalapi.DomainHash]int, len(plan))
	for i, block := range plan {
		position[*block] = i
	}
	stagingArea := model.NewStagingArea()
	ghostdagData := func(block *externalapi.DomainHash) *externalapi.BlockGHOSTDAGData {
		data, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), stagingArea, block, false)
		if err != nil {
			t.Fatalf("seed %d: GHOSTDAG data of %s: %+v", seed, block, err)
		}
		return data
	}
	for i, block := range plan {
		for _, parent := range parentsOf[*block] {
			parentPosition, ok := position[*parent]
			if !ok {
				continue
			}
			if parentPosition > i {
				t.Errorf("seed %d: block %s is deleted at %d, before its parent %s at %d",
					seed, block, i, parent, parentPosition)
			}
			if ghostdagData(parent).BlueWork().Cmp(ghostdagData(block).BlueWork()) >= 0 {
				inversions++
			}
		}
	}
	return inversions
}
