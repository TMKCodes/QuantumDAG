package consensus_test

import (
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// collectChainUpdates pages through GetSelectedChainUpdates from start and requires the pieces to add up to the
// whole path GetVirtualSelectedParentChainFromBlock returns.
func collectChainUpdates(t *testing.T, tc externalapi.Consensus, start *externalapi.DomainHash, limit int) (removed, added []*externalapi.DomainHash) {
	t.Helper()
	current := start
	for {
		updates, err := tc.GetSelectedChainUpdates(current, limit)
		if err != nil {
			t.Fatalf("GetSelectedChainUpdates: %+v", err)
		}
		if updates.StartBlockUnknown {
			t.Fatalf("start block %s is unknown", current)
		}
		if len(updates.Added) > limit {
			t.Fatalf("got %d added blocks with a limit of %d", len(updates.Added), limit)
		}
		removed = append(removed, updates.Removed...)
		added = append(added, updates.Added...)
		if len(updates.Added) == 0 {
			break
		}
		current = updates.Added[len(updates.Added)-1]
	}
	if start != nil {
		path, err := tc.GetVirtualSelectedParentChainFromBlock(start)
		if err != nil {
			t.Fatalf("GetVirtualSelectedParentChainFromBlock: %+v", err)
		}
		if !externalapi.HashesEqual(path.Added, added) || !externalapi.HashesEqual(path.Removed, removed) {
			t.Fatalf("the pieces are +%s -%s, the whole path is +%s -%s", added, removed, path.Added, path.Removed)
		}
	}
	return removed, added
}

func TestGetSelectedChainUpdates(t *testing.T) {
	config := consensus.Config{Params: dagconfig.SimnetParams}
	config.SkipProofOfWork = true
	tc, teardown, err := consensus.NewFactory().NewTestConsensus(&config, "TestGetSelectedChainUpdates")
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardown(false)

	addChain := func(tip *externalapi.DomainHash, length int) *externalapi.DomainHash {
		for range length {
			tip, _, err = tc.AddBlock([]*externalapi.DomainHash{tip}, nil, nil)
			if err != nil {
				t.Fatalf("AddBlock: %+v", err)
			}
		}
		return tip
	}

	shortTip := addChain(config.GenesisHash, 7)
	if _, added := collectChainUpdates(t, tc, config.GenesisHash, 3); len(added) != 7 {
		t.Fatalf("got %d added blocks from genesis, want 7", len(added))
	}
	// No start block means the pruning point, which is genesis here.
	if _, added := collectChainUpdates(t, tc, nil, 100); len(added) != 7 {
		t.Fatalf("got %d added blocks from the pruning point, want 7", len(added))
	}
	if removed, added := collectChainUpdates(t, tc, shortTip, 3); len(added)+len(removed) != 0 {
		t.Fatalf("the tip has -%d +%d blocks after it", len(removed), len(added))
	}

	longTip := addChain(config.GenesisHash, 12)
	removed, added := collectChainUpdates(t, tc, shortTip, 5)
	if len(removed) != 7 || !removed[0].Equal(shortTip) || len(added) != 12 || !added[11].Equal(longTip) {
		t.Fatalf("after the reorg: removed %s, added %s", removed, added)
	}

	requireChainBlocksByBlueScore(t, tc, config.GenesisHash, added)

	updates, err := tc.GetSelectedChainUpdates(externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{1}), 5)
	if err != nil {
		t.Fatalf("GetSelectedChainUpdates: %+v", err)
	}
	if !updates.StartBlockUnknown || len(updates.Added) != 0 {
		t.Fatalf("a block that does not exist gave %+v", updates)
	}
}

// TestGetSelectedChainUpdatesFromPrunedBlock requires a start block below the pruning point to be reported as
// unknown, and the chain from the pruning point to come with all of its acceptance data.
func TestGetSelectedChainUpdatesFromPrunedBlock(t *testing.T) {
	config := consensus.Config{Params: dagconfig.SimnetParams}
	config.SkipProofOfWork = true
	config.K = 1
	config.MergeSetSizeLimit = 1
	config.FinalityDuration = 5 * config.TargetTimePerBlock
	config.PruningMultiplier = 1
	config.DifficultyAdjustmentWindowSize = 10
	tc, teardown, err := consensus.NewFactory().NewTestConsensus(&config, "TestGetSelectedChainUpdatesFromPrunedBlock")
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardown(false)

	tip, second := config.GenesisHash, (*externalapi.DomainHash)(nil)
	pruningPoint := config.GenesisHash
	for deadline := time.Now().Add(time.Minute); pruningPoint.Equal(config.GenesisHash); {
		if time.Now().After(deadline) {
			t.Fatalf("the pruning point did not leave genesis")
		}
		tip, _, err = tc.AddBlock([]*externalapi.DomainHash{tip}, nil, nil)
		if err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}
		if second == nil {
			second = tip
		}
		pruningPoint, err = tc.PruningPoint()
		if err != nil {
			t.Fatalf("PruningPoint: %+v", err)
		}
	}

	updates, err := tc.GetSelectedChainUpdates(second, 5)
	if err != nil {
		t.Fatalf("GetSelectedChainUpdates: %+v", err)
	}
	if !updates.StartBlockUnknown || !updates.PruningPoint.Equal(pruningPoint) {
		t.Fatalf("a pruned block gave %+v", updates)
	}
	_, added := collectChainUpdates(t, tc, nil, 4)
	requireChainBlocksByBlueScore(t, tc, pruningPoint, added)
	if len(added) == 0 || !added[len(added)-1].Equal(tip) {
		t.Fatalf("the chain from the pruning point is %s, want it to end at %s", added, tip)
	}
	for _, hash := range added {
		acceptanceData, err := tc.GetBlockAcceptanceData(hash)
		if err != nil {
			t.Fatalf("GetBlockAcceptanceData(%s): %+v", hash, err)
		}
		header, err := tc.GetBlockHeader(acceptanceData[0].BlockHash)
		if err != nil || !consensushashing.HeaderHash(header).Equal(acceptanceData[0].BlockHash) {
			t.Fatalf("GetBlockHeader(%s): %+v", acceptanceData[0].BlockHash, err)
		}
	}
}

// requireChainBlocksByBlueScore compares GetSelectedChainBlockByBlueScore with a search through the whole chain.
func requireChainBlocksByBlueScore(t *testing.T, tc externalapi.Consensus, pruningPoint *externalapi.DomainHash, added []*externalapi.DomainHash) {
	t.Helper()
	blueScoreOf := func(hash *externalapi.DomainHash) uint64 {
		info, err := tc.GetBlockInfo(hash)
		if err != nil {
			t.Fatalf("GetBlockInfo: %+v", err)
		}
		return info.BlueScore
	}
	for blueScore := range blueScoreOf(added[len(added)-1]) + 3 {
		want := pruningPoint
		for _, hash := range added {
			if blueScoreOf(hash) <= blueScore {
				want = hash
			}
		}
		got, err := tc.GetSelectedChainBlockByBlueScore(blueScore)
		if err != nil {
			t.Fatalf("GetSelectedChainBlockByBlueScore(%d): %+v", blueScore, err)
		}
		if !got.Equal(want) {
			t.Fatalf("the chain block of blue score %d is %s, want %s", blueScore, got, want)
		}
	}
}
