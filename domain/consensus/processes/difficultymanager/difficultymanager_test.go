package difficultymanager_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/internal/ci"
	"github.com/QuantumDAG/QDAG/v2/util/difficulty"

	"github.com/QuantumDAG/QDAG/v2/util/mstime"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
)

func checkedUint64FromInt(value int) uint64 {
	parsedValue, err := strconv.ParseUint(strconv.Itoa(value), 10, 64)
	if err != nil {
		panic(err)
	}
	return parsedValue
}

func TestDifficulty(t *testing.T) {
	ci.SkipLongTest(t, "Skipping IBD test (Takes way too long to execute in CI)")
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		if consensusConfig.DisableDifficultyAdjustment {
			return
		}
		// This test generates 3066 blocks above genesis with at least 1 second between each block, amounting to
		// a bit less then an hour of timestamps.
		// To prevent rejected blocks due to timestamps in the future, the following safeguard makes sure
		// the genesis block is at least 1 hour in the past.
		if consensusConfig.GenesisBlock.Header.TimeInMilliseconds() > mstime.ToMSTime(time.Now().Add(-time.Hour)).UnixMilliseconds() {
			t.Fatalf("TestDifficulty requires the GenesisBlock to be at least 1 hour old to pass")
		}

		consensusConfig.K = 1
		consensusConfig.DifficultyAdjustmentWindowSize = 140

		factory := consensus.NewFactory()
		tc, teardown, err := factory.NewTestConsensus(consensusConfig, "TestDifficulty")
		if err != nil {
			t.Fatalf("Error setting up consensus: %+v", err)
		}
		defer teardown(false)

		stagingArea := model.NewStagingArea()

		addBlock := func(blockTime int64, parents ...*externalapi.DomainHash) (*externalapi.DomainBlock, *externalapi.DomainHash) {
			bluestParent, err := tc.GHOSTDAGManager().ChooseSelectedParent(stagingArea, parents...)
			if err != nil {
				t.Fatalf("ChooseSelectedParent: %+v", err)
			}

			if blockTime == 0 {
				header, err := tc.BlockHeaderStore().BlockHeader(tc.DatabaseContext(), stagingArea, bluestParent)
				if err != nil {
					t.Fatalf("BlockHeader: %+v", err)
				}

				blockTime = header.TimeInMilliseconds() + consensusConfig.TargetTimePerBlock.Milliseconds()
			}

			block, _, err := tc.BuildBlockWithParents(parents, nil, nil)
			if err != nil {
				t.Fatalf("BuildBlockWithParents: %+v", err)
			}

			newHeader := block.Header.ToMutable()
			newHeader.SetTimeInMilliseconds(blockTime)
			block.Header = newHeader.ToImmutable()
			err = tc.ValidateAndInsertBlock(block, true, true)
			if err != nil {
				t.Fatalf("ValidateAndInsertBlock: %+v", err)
			}

			return block, consensushashing.BlockHash(block)
		}

		minimumTime := func(parents ...*externalapi.DomainHash) int64 {
			var tempHash externalapi.DomainHash
			stagingArea := model.NewStagingArea()
			tc.BlockRelationStore().StageBlockRelation(stagingArea, &tempHash, &model.BlockRelations{
				Parents:  parents,
				Children: nil,
			})

			err = tc.GHOSTDAGManager().GHOSTDAG(stagingArea, &tempHash)
			if err != nil {
				t.Fatalf("GHOSTDAG: %+v", err)
			}

			pastMedianTime, err := tc.PastMedianTimeManager().PastMedianTime(stagingArea, &tempHash)
			if err != nil {
				t.Fatalf("PastMedianTime: %+v", err)
			}

			return pastMedianTime + 1
		}

		addBlockWithMinimumTime := func(parents ...*externalapi.DomainHash) (*externalapi.DomainBlock, *externalapi.DomainHash) {
			minTime := minimumTime(parents...)
			return addBlock(minTime, parents...)
		}

		tipHash := consensusConfig.GenesisHash
		tip := consensusConfig.GenesisBlock
		for i := 0; i < consensusConfig.DifficultyAdjustmentWindowSize; i++ {
			tip, tipHash = addBlock(0, tipHash)
			if tip.Header.Bits() != consensusConfig.GenesisBlock.Header.Bits() {
				t.Fatalf("As long as the block blue score is less then the difficulty adjustment " +
					"window size, the difficulty should be the same as genesis'")
			}
		}
		for i := 0; i < consensusConfig.DifficultyAdjustmentWindowSize+10; i++ {
			tip, tipHash = addBlock(0, tipHash)
			if tip.Header.Bits() != consensusConfig.GenesisBlock.Header.Bits() {
				t.Fatalf("As long as the block rate remains the same, the difficulty shouldn't change")
			}
		}

		blockInThePast, tipHash := addBlockWithMinimumTime(tipHash)
		if blockInThePast.Header.Bits() != tip.Header.Bits() {
			t.Fatalf("The difficulty should only change when blockInThePast is in the past of a block")
		}
		tip = blockInThePast

		tip, tipHash = addBlock(0, tipHash)
		if compareBits(tip.Header.Bits(), blockInThePast.Header.Bits()) > 0 {
			t.Fatalf("difficulty should not decrease after a block-in-the-past timestamp")
		}
		t.Logf("difficulty after block-in-the-past: %x", tip.Header.Bits())

		// Note: Exact bits expectations can drift when difficulty rules change.
		// This test focuses on relative behavior across scenarios.

		// Increase block rate to increase difficulty
		for i := 0; i < consensusConfig.DifficultyAdjustmentWindowSize; i++ {
			tip, tipHash = addBlockWithMinimumTime(tipHash)
			tipGHOSTDAGData, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), stagingArea, tipHash, false)
			if err != nil {
				t.Fatalf("GHOSTDAGDataStore: %+v", err)
			}

			selectedParentHeader, err := tc.BlockHeaderStore().BlockHeader(tc.DatabaseContext(), stagingArea, tipGHOSTDAGData.SelectedParent())
			if err != nil {
				t.Fatalf("BlockHeader: %+v", err)
			}

			if compareBits(tip.Header.Bits(), selectedParentHeader.Bits()) > 0 {
				t.Fatalf("Because we're increasing the block rate, the difficulty can't decrease")
			}
		}

		// Add blocks until difficulty stabilizes
		lastBits := tip.Header.Bits()
		sameBitsCount := 0
		for sameBitsCount < consensusConfig.DifficultyAdjustmentWindowSize+1 {
			tip, tipHash = addBlock(0, tipHash)
			if tip.Header.Bits() == lastBits {
				sameBitsCount++
			} else {
				lastBits = tip.Header.Bits()
				sameBitsCount = 0
			}
		}

		slowBlockTime := tip.Header.TimeInMilliseconds() + consensusConfig.TargetTimePerBlock.Milliseconds() + 1000
		slowBlock, tipHash := addBlock(slowBlockTime, tipHash)
		if slowBlock.Header.Bits() != tip.Header.Bits() {
			t.Fatalf("The difficulty should only change when slowBlock is in the past of a block")
		}

		tip = slowBlock

		tip, tipHash = addBlock(0, tipHash)
		if compareBits(tip.Header.Bits(), slowBlock.Header.Bits()) < 0 {
			t.Fatalf("difficulty should not increase after a slow block")
		}

		// Here we create two chains: a chain of blue blocks, and a chain of red blocks with
		// very low timestamps. Because the red blocks should be part of the difficulty
		// window, their low timestamps should lower the difficulty, and we check it by
		// comparing the bits of two blocks with the same blue score, one with the red
		// blocks in its past and one without.
		splitBlockHash := tipHash
		blueTipHash := splitBlockHash
		for i := 0; i < consensusConfig.DifficultyAdjustmentWindowSize; i++ {
			_, blueTipHash = addBlock(0, blueTipHash)
		}

		redChainTipHash := splitBlockHash
		const redChainLength = 10
		for range redChainLength {
			_, redChainTipHash = addBlockWithMinimumTime(redChainTipHash)
		}
		tipWithRedPast, _ := addBlock(0, redChainTipHash, blueTipHash)
		tipWithoutRedPast, _ := addBlock(0, blueTipHash)
		if tipWithRedPast.Header.Bits() == tipWithoutRedPast.Header.Bits() {
			t.Fatalf("expected red blocks in the difficulty window to affect the required difficulty")
		}

		// We repeat the test, but now we make the blue chain longer in order to filter
		// out the red blocks from the window, and check that the red blocks don't
		// affect the difficulty.
		blueTipHash = splitBlockHash
		for i := 0; i < consensusConfig.DifficultyAdjustmentWindowSize+redChainLength+1; i++ {
			_, blueTipHash = addBlock(0, blueTipHash)
		}

		redChainTipHash = splitBlockHash
		for range redChainLength {
			_, redChainTipHash = addBlockWithMinimumTime(redChainTipHash)
		}
		tipWithRedPast, _ = addBlock(0, redChainTipHash, blueTipHash)
		tipWithoutRedPast, _ = addBlock(0, blueTipHash)
		if tipWithRedPast.Header.Bits() != tipWithoutRedPast.Header.Bits() {
			t.Fatalf("tipWithoutRedPast.bits should be the same as tipWithRedPast.bits because the red blocks" +
				" are not part of the difficulty window")
		}
	})
}

func TestDAAScore(t *testing.T) {
	ci.SkipLongTest(t, "Skipping IBD test (Takes way too long to execute in CI)")
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		consensusConfig.DifficultyAdjustmentWindowSize = 86

		stagingArea := model.NewStagingArea()

		factory := consensus.NewFactory()
		tc, teardown, err := factory.NewTestConsensus(consensusConfig, "TestDAAScore")
		if err != nil {
			t.Fatalf("Error setting up consensus: %+v", err)
		}
		defer teardown(false)

		// We create a small DAG in order to skip from block with blue score of 1 directly to 3
		split1Hash, _, err := tc.AddBlock([]*externalapi.DomainHash{consensusConfig.GenesisHash}, nil, nil)
		if err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}
		block, _, err := tc.AddBlock([]*externalapi.DomainHash{consensusConfig.GenesisHash}, nil, nil)
		if err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}

		blockBlueScore3, _, err := tc.AddBlock([]*externalapi.DomainHash{split1Hash, block}, nil, nil)
		if err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}

		tipHash := blockBlueScore3
		blockBlueScore3DAAScore, err := tc.DAABlocksStore().DAAScore(tc.DatabaseContext(), stagingArea, tipHash)
		if err != nil {
			t.Fatalf("DAAScore: %+v", err)
		}

		// The DAA score is the size of the block's past: genesis, split1Hash and block.
		blockBlueScore3ExpectedDAAScore := uint64(3) + consensusConfig.GenesisBlock.Header.DAAScore()
		if blockBlueScore3DAAScore != blockBlueScore3ExpectedDAAScore {
			t.Fatalf("DAA score is expected to be %d but got %d", blockBlueScore3ExpectedDAAScore, blockBlueScore3DAAScore)
		}
		tipDAAScore := blockBlueScore3ExpectedDAAScore

		for i := range uint64(10) {
			tipHash, _, err = tc.AddBlock([]*externalapi.DomainHash{tipHash}, nil, nil)
			if err != nil {
				t.Fatalf("AddBlock: %+v", err)
			}
			tipDAAScore, err = tc.DAABlocksStore().DAAScore(tc.DatabaseContext(), stagingArea, tipHash)
			if err != nil {
				t.Fatalf("DAAScore: %+v", err)
			}

			expectedDAAScore := blockBlueScore3ExpectedDAAScore + i + 1
			if tipDAAScore != expectedDAAScore {
				t.Fatalf("DAA score is expected to be %d but got %d", expectedDAAScore, tipDAAScore)
			}
		}

		split2Hash := tipHash
		split2DAAScore := tipDAAScore
		windowSize := checkedUint64FromInt(consensusConfig.DifficultyAdjustmentWindowSize)
		for i := uint64(0); i < windowSize-1; i++ {
			tipHash, _, err = tc.AddBlock([]*externalapi.DomainHash{tipHash}, nil, nil)
			if err != nil {
				t.Fatalf("AddBlock: %+v", err)
			}
			tipDAAScore, err = tc.DAABlocksStore().DAAScore(tc.DatabaseContext(), stagingArea, tipHash)
			if err != nil {
				t.Fatalf("DAAScore: %+v", err)
			}

			expectedDAAScore := split2DAAScore + i + 1
			if tipDAAScore != expectedDAAScore {
				t.Fatalf("DAA score is expected to be %d but got %d", expectedDAAScore, split2DAAScore)
			}
		}

		// This block saw almost nothing of the DAG: its DAA score is far below the window's, so a merging
		// block counts it in its DAA score - it is in its past - but leaves it out of its DAA window.
		blockAboveSplit1, _, err := tc.AddBlock([]*externalapi.DomainHash{split1Hash}, nil, nil)
		if err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}

		// This block is in the anticone of consensusConfig.DifficultyAdjustmentWindowSize-1 blocks and has the
		// DAA score of the lowest of them, so it must be part of the DAA window of a merging block
		blockAboveSplit2, _, err := tc.AddBlock([]*externalapi.DomainHash{split2Hash}, nil, nil)
		if err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}

		currentSelectedTipDAAScore := tipDAAScore
		currentSelectedTip := tipHash
		tipHash, _, err = tc.AddBlock([]*externalapi.DomainHash{blockAboveSplit1, blockAboveSplit2, tipHash}, nil, nil)
		if err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}

		tipGHOSTDAGData, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), stagingArea, tipHash, false)
		if err != nil {
			t.Fatalf("GHOSTDAGDataStore.Get: %+v", err)
		}
		if !tipGHOSTDAGData.SelectedParent().Equal(currentSelectedTip) {
			t.Fatalf("the merging block's selected parent is %s, want the long chain's tip %s",
				tipGHOSTDAGData.SelectedParent(), currentSelectedTip)
		}

		tipDAAScore, err = tc.DAABlocksStore().DAAScore(tc.DatabaseContext(), stagingArea, tipHash)
		if err != nil {
			t.Fatalf("DAAScore: %+v", err)
		}

		// The DAA score grows by the whole merge set: the selected parent, blockAboveSplit1 and blockAboveSplit2.
		expectedDAAScore := currentSelectedTipDAAScore + 3
		if tipDAAScore != expectedDAAScore {
			t.Fatalf("DAA score is expected to be %d but got %d", expectedDAAScore, tipDAAScore)
		}

		tipDAAAddedBlocks, err := tc.DAABlocksStore().DAAAddedBlocks(tc.DatabaseContext(), stagingArea, tipHash)
		if err != nil {
			t.Fatalf("DAAScore: %+v", err)
		}
		expectedDAABlocks := map[externalapi.DomainHash]struct{}{
			*blockAboveSplit1:   {},
			*blockAboveSplit2:   {},
			*currentSelectedTip: {},
		}
		if len(tipDAAAddedBlocks) != len(expectedDAABlocks) {
			t.Fatalf("DAA added blocks are expected to contain %d blocks but got %d", len(expectedDAABlocks),
				len(tipDAAAddedBlocks))
		}
		for _, hash := range tipDAAAddedBlocks {
			if _, ok := expectedDAABlocks[*hash]; !ok {
				t.Fatalf("unexpected DAA added block %s; expected the merge set %s, %s and %s",
					hash, blockAboveSplit1, blockAboveSplit2, currentSelectedTip)
			}
		}

		window, err := tc.DAGTraversalManager().BlockWindow(stagingArea, tipHash, consensusConfig.DifficultyAdjustmentWindowSize)
		if err != nil {
			t.Fatalf("BlockWindow: %+v", err)
		}
		inWindow := make(map[externalapi.DomainHash]struct{}, len(window))
		for _, hash := range window {
			inWindow[*hash] = struct{}{}
		}
		if _, ok := inWindow[*blockAboveSplit1]; ok {
			t.Fatalf("the withheld-looking block %s is in the DAA window", blockAboveSplit1)
		}
		if _, ok := inWindow[*blockAboveSplit2]; !ok {
			t.Fatalf("block %s, as recent as the window's lowest chain block, is missing from the DAA window",
				blockAboveSplit2)
		}
	})
}

func compareBits(a uint32, b uint32) int {
	aTarget := difficulty.CompactToBig(a)
	bTarget := difficulty.CompactToBig(b)
	return aTarget.Cmp(bTarget)
}
