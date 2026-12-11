package pruningmanager_test

import (
	"slices"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// pruningListTestChain builds a 200-block chain on mainnet parameters shrunk so the pruning point advances every 10
// blocks with a pruning depth of 42 blocks, which makes each pruning point's header commit to the one 5 indices back.
func pruningListTestChain(t *testing.T, name string,
) (tc testapi.TestConsensus, chain []*externalapi.DomainHash, teardown func(bool)) {
	config := &consensus.Config{Params: dagconfig.MainnetParams}
	config.SkipProofOfWork = true
	config.DisableDifficultyAdjustment = true
	config.FinalityDuration = 10 * config.TargetTimePerBlock
	config.K = 2
	config.PruningMultiplier = 1
	config.MergeSetSizeLimit = 2

	tc, teardown, err := consensus.NewFactory().NewTestConsensus(config, name)
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	chain = []*externalapi.DomainHash{config.GenesisHash}
	for i := range 200 {
		tip, _, err := tc.AddBlock([]*externalapi.DomainHash{chain[len(chain)-1]}, nil, nil)
		if err != nil {
			teardown(false)
			t.Fatalf("AddBlock #%d: %+v", i, err)
		}
		chain = append(chain, tip)
	}
	return tc, chain, teardown
}

// storedPruningPoints returns the stored pruning point list, oldest first.
func storedPruningPoints(t *testing.T, tc testapi.TestConsensus) []*externalapi.DomainHash {
	stagingArea := model.NewStagingArea()
	currentIndex, err := tc.PruningStore().CurrentPruningPointIndex(tc.DatabaseContext(), stagingArea)
	if err != nil {
		t.Fatalf("CurrentPruningPointIndex: %+v", err)
	}
	list := make([]*externalapi.DomainHash, 0, currentIndex+1)
	for i := uint64(0); i <= currentIndex; i++ {
		hash, err := tc.PruningStore().PruningPointByIndex(tc.DatabaseContext(), stagingArea, i)
		if err != nil {
			t.Fatalf("PruningPointByIndex(%d): %+v", i, err)
		}
		list = append(list, hash)
	}
	return list
}

// stagedList stages list as the whole pruning point list in a new staging area, which is never committed. The pruning
// store moves its staged current index only upwards from zero, so every index is staged, oldest first, the way
// ImportPruningPoints stages them.
func stagedList(t *testing.T, tc testapi.TestConsensus, list []*externalapi.DomainHash) *model.StagingArea {
	stagingArea := model.NewStagingArea()
	for i, hash := range list {
		err := tc.PruningStore().StagePruningPointByIndex(tc.DatabaseContext(), stagingArea, hash, uint64(i))
		if err != nil {
			t.Fatalf("StagePruningPointByIndex(%d): %+v", i, err)
		}
	}
	return stagingArea
}

func assertPruningListVerdict(t *testing.T, tc testapi.TestConsensus, stagingArea *model.StagingArea,
	want bool, scenario string,
) {
	t.Helper()
	got, err := tc.PruningManager().ArePruningPointsInValidChain(stagingArea)
	if err != nil {
		t.Fatalf("%s: ArePruningPointsInValidChain returned an error, want %t: %+v", scenario, want, err)
	}
	if got != want {
		t.Fatalf("%s: ArePruningPointsInValidChain = %t, want %t", scenario, got, want)
	}
}

// commitmentIndex returns the index in list of the pruning point list[i]'s own header commits to.
func commitmentIndex(t *testing.T, tc testapi.TestConsensus, list []*externalapi.DomainHash, i int) int {
	t.Helper()
	header, err := tc.BlockHeaderStore().BlockHeader(tc.DatabaseContext(), model.NewStagingArea(), list[i])
	if err != nil {
		t.Fatalf("BlockHeader: %+v", err)
	}
	for j, hash := range list {
		if hash.Equal(header.PruningPoint()) {
			return j
		}
	}
	t.Fatalf("stored pruning point %d commits to %s, which is not stored", i, header.PruningPoint())
	return 0
}

// notInList returns a chain block that is not a stored pruning point.
func notInList(t *testing.T, chain, list []*externalapi.DomainHash) *externalapi.DomainHash {
	t.Helper()
	for _, hash := range chain[1:] {
		if !slices.ContainsFunc(list, hash.Equal) {
			return hash
		}
	}
	t.Fatal("every chain block is a pruning point")
	return nil
}

// between returns a chain block that is not a stored pruning point and whose blue score lies strictly between those of
// list[i-1] and list[i+1], so it can replace list[i] without breaking the list's blue score order.
func between(t *testing.T, tc testapi.TestConsensus, chain, list []*externalapi.DomainHash, i int,
) *externalapi.DomainHash {
	t.Helper()
	blueScore := func(hash *externalapi.DomainHash) uint64 {
		header, err := tc.BlockHeaderStore().BlockHeader(tc.DatabaseContext(), model.NewStagingArea(), hash)
		if err != nil {
			t.Fatalf("BlockHeader: %+v", err)
		}
		return header.BlueScore()
	}
	low, high := blueScore(list[i-1]), blueScore(list[i+1])
	for _, hash := range chain[1:] {
		score := blueScore(hash)
		if score > low && score < high && !slices.ContainsFunc(list, hash.Equal) {
			return hash
		}
	}
	t.Fatalf("no chain block outside the list scores between list entries %d and %d", i-1, i+1)
	return nil
}

// replaced returns a copy of list with the entry at index replaced by hash.
func replaced(list []*externalapi.DomainHash, index int, hash *externalapi.DomainHash) []*externalapi.DomainHash {
	modified := append([]*externalapi.DomainHash{}, list...)
	modified[index] = hash
	return modified
}

// TestArePruningPointsInValidChain pins the list check on a chain whose pruning point has advanced 15 times. The list
// the consensus wrote passes. A pruning point staged on top that no header commits to fails, too shallow or off the
// chain alike, and does so as (false, nil), not as an error. The whole list must start at genesis and rise in blue
// score: a list whose first entry is not genesis fails, and so does an entry scored below the one before it. Beyond
// that order, only the previous pruning point the current one's header commits to is checked: replacing it fails,
// while replacing any other entry with a block that keeps the order passes.
func TestArePruningPointsInValidChain(t *testing.T) {
	tc, chain, teardown := pruningListTestChain(t, "TestArePruningPointsInValidChain")
	defer teardown(false)

	list := storedPruningPoints(t, tc)
	if len(list) < 10 {
		t.Fatalf("the pruning point advanced only %d time(s), too few to test a list", len(list)-1)
	}
	last := len(list) - 1
	previous := commitmentIndex(t, tc, list, last)
	if previous == last-1 {
		t.Fatalf("the pruning point commits to the entry right below it; the test needs an entry between them")
	}
	foreignEntry := notInList(t, chain, list)

	// A block beside the chain, above the pruning point and deep enough below the tip to pass for one by depth alone.
	sideBlock, _, err := tc.AddBlock([]*externalapi.DomainHash{chain[len(chain)-46]}, nil, nil)
	if err != nil {
		t.Fatalf("AddBlock: %+v", err)
	}

	assertPruningListVerdict(t, tc, model.NewStagingArea(), true, "the list the consensus wrote")
	assertPruningListVerdict(t, tc, stagedList(t, tc, list), true, "the same list, restaged")

	shallow := append(append([]*externalapi.DomainHash{}, list...), chain[len(chain)-2])
	assertPruningListVerdict(t, tc, stagedList(t, tc, shallow), false,
		"a pruning point one block below the tip staged on top")

	foreign := append(append([]*externalapi.DomainHash{}, list...), sideBlock)
	assertPruningListVerdict(t, tc, stagedList(t, tc, foreign), false,
		"a block off the selected chain staged on top")

	assertPruningListVerdict(t, tc, stagedList(t, tc, replaced(list, previous, foreignEntry)), false,
		"the pruning point the current one commits to replaced")
	assertPruningListVerdict(t, tc, stagedList(t, tc, replaced(list, last-1, between(t, tc, chain, list, last-1))), true,
		"an entry the current pruning point does not commit to replaced")
	assertPruningListVerdict(t, tc, stagedList(t, tc, replaced(list, 1, between(t, tc, chain, list, 1))), true,
		"an old entry replaced")

	assertPruningListVerdict(t, tc, stagedList(t, tc, replaced(list, 0, foreignEntry)), false,
		"genesis replaced as the first entry")
	assertPruningListVerdict(t, tc, stagedList(t, tc, list[1:]), false,
		"the list with genesis left out")
	assertPruningListVerdict(t, tc, stagedList(t, tc, replaced(list, last-1, chain[1])), false,
		"an entry scored below the one before it")
}

// TestIsValidPruningPointScoredAboveTheTip pins the depth check against a pruning point whose stored blue score is
// above the headers selected tip's. Subtracting the scores as uint64 wrapped around to a huge depth and passed it.
func TestIsValidPruningPointScoredAboveTheTip(t *testing.T) {
	tc, chain, teardown := pruningListTestChain(t, "TestIsValidPruningPointScoredAboveTheTip")
	defer teardown(false)

	stagingArea := model.NewStagingArea()
	pruningPoint := chain[100]
	valid, err := tc.PruningManager().IsValidPruningPoint(stagingArea, pruningPoint)
	if err != nil || !valid {
		t.Fatalf("IsValidPruningPoint of a block 100 below the tip = %t, %v; want true", valid, err)
	}

	data, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), stagingArea, pruningPoint, false)
	if err != nil {
		t.Fatalf("GHOSTDAGDataStore.Get: %+v", err)
	}
	tc.GHOSTDAGDataStore().Stage(stagingArea, pruningPoint, externalapi.NewBlockGHOSTDAGData(1_000, data.BlueWork(),
		data.SelectedParent(), data.MergeSetBlues(), data.MergeSetReds(), data.BluesAnticoneSizes(), data.DynamicK()),
		false)
	valid, err = tc.PruningManager().IsValidPruningPoint(stagingArea, pruningPoint)
	if err != nil {
		t.Fatalf("IsValidPruningPoint: %+v", err)
	}
	if valid {
		t.Fatal("a pruning point scored above the headers selected tip passed the depth check")
	}
}
