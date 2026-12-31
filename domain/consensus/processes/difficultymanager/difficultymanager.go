package difficultymanager

import (
	"math/big"
	"strconv"
	"time"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/util/math"

	"github.com/QuantumDAG/QDAG/v2/util/difficulty"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/windowmemo"
)

// DifficultyManager provides a method to resolve the
// difficulty value of a block
type difficultyManager struct {
	databaseContext                model.DBReader
	ghostdagManager                model.GHOSTDAGManager
	ghostdagStore                  model.GHOSTDAGDataStore
	headerStore                    model.BlockHeaderStore
	daaBlocksStore                 model.DAABlocksStore
	dagTopologyManager             model.DAGTopologyManager
	dagTraversalManager            model.DAGTraversalManager
	genesisHash                    *externalapi.DomainHash
	powMax                         *big.Int
	difficultyAdjustmentWindowSize int
	disableDifficultyAdjustment    bool
	targetTimePerBlock             time.Duration
	genesisBits                    uint32
	// timeBits holds the timestamp and bits of recent DAA window blocks; see timeBitsCache.
	timeBits *timeBitsCache
	// requiredDifficulties remembers the required difficulty of recent windows; see package windowmemo.
	// Without it a node computed one window's difficulty up to four times per block - validating it, for
	// virtual, for a template's prospective block and for GetVirtualInfo - each a scan of every window
	// block under the consensus lock.
	requiredDifficulties *windowmemo.Memo[uint32]
}

// New instantiates a new DifficultyManager
func New(databaseContext model.DBReader,
	ghostdagManager model.GHOSTDAGManager,
	ghostdagStore model.GHOSTDAGDataStore,
	headerStore model.BlockHeaderStore,
	daaBlocksStore model.DAABlocksStore,
	dagTopologyManager model.DAGTopologyManager,
	dagTraversalManager model.DAGTraversalManager,

	powMax *big.Int,
	difficultyAdjustmentWindowSize int,
	disableDifficultyAdjustment bool,
	targetTimePerBlock time.Duration,
	genesisHash *externalapi.DomainHash,
	genesisBits uint32,
) model.DifficultyManager {
	return &difficultyManager{
		databaseContext:                databaseContext,
		ghostdagManager:                ghostdagManager,
		ghostdagStore:                  ghostdagStore,
		headerStore:                    headerStore,
		daaBlocksStore:                 daaBlocksStore,
		dagTopologyManager:             dagTopologyManager,
		dagTraversalManager:            dagTraversalManager,
		powMax:                         powMax,
		difficultyAdjustmentWindowSize: difficultyAdjustmentWindowSize,
		disableDifficultyAdjustment:    disableDifficultyAdjustment,
		targetTimePerBlock:             targetTimePerBlock,
		genesisHash:                    genesisHash,
		genesisBits:                    genesisBits,
		// Four windows' worth: the windows of a block, of virtual and of a block template overlap almost
		// entirely, and a generation change keeps the previous generation, so this holds them all.
		timeBits: newTimeBitsCache(4 * difficultyAdjustmentWindowSize),
		// A few seconds of blocks, virtuals and templates; a template's window is the one virtual's
		// update computed moments before.
		requiredDifficulties: windowmemo.New[uint32](1024),
	}
}

// StageDAADataAndReturnRequiredDifficulty calculates the DAA window, stages the DAA score and DAA added
// blocks, and returns the required difficulty for the given block.
// The reason this function both stages DAA data and returns the difficulty is because in order to calculate
// both of them we need to calculate the DAA window, which is a relatively heavy operation, so we reuse the
// block window instead of recalculating it for the two purposes.
// For cases where no staging should happen and the caller only needs to know the difficulty he should
// use RequiredDifficulty.
func (dm *difficultyManager) StageDAADataAndReturnRequiredDifficulty(
	stagingArea *model.StagingArea,
	blockHash *externalapi.DomainHash,
	isBlockWithTrustedData bool,
) (uint32, error) {
	onEnd := logger.LogAndMeasureExecutionTime(log, "StageDAADataAndReturnRequiredDifficulty")
	defer onEnd()

	// A block with trusted data has its DAA window in daaWindowStore rather than derived from its merge
	// set, so the memo, keyed by the merge set, does not describe it.
	bits, err := dm.requiredDifficulty(stagingArea, blockHash, !isBlockWithTrustedData)
	if err != nil {
		return 0, err
	}

	err = dm.stageDAAScoreAndAddedBlocks(stagingArea, blockHash, isBlockWithTrustedData)
	if err != nil {
		return 0, err
	}
	return bits, nil
}

func (dm *difficultyManager) StageDAAData(
	stagingArea *model.StagingArea,
	blockHash *externalapi.DomainHash,
	isBlockWithTrustedData bool,
) error {
	onEnd := logger.LogAndMeasureExecutionTime(log, "StageDAAData")
	defer onEnd()

	// The DAA score no longer depends on the DAA window (see calculateDaaScoreAndAddedBlocks), so it is
	// staged without building one.
	return dm.stageDAAScoreAndAddedBlocks(stagingArea, blockHash, isBlockWithTrustedData)
}

// RequiredDifficulty returns the difficulty required for some block
func (dm *difficultyManager) RequiredDifficulty(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash) (uint32, error) {
	// Only virtual is known here to have no trusted DAA window of its own; any other block may have one.
	return dm.requiredDifficulty(stagingArea, blockHash, true)
}

// trustedDAAWindowChecker is implemented by the DAG traversal manager; see HasTrustedDAAWindow.
type trustedDAAWindowChecker interface {
	HasTrustedDAAWindow(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash) (bool, error)
}

// canMemoize returns whether blockHash's window is derived from its merge set, which the memo key
// describes: virtual's always is; any other block's is unless it has a trusted DAA window of its own.
func (dm *difficultyManager) canMemoize(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash) (bool, error) {
	// Genesis's window is empty without its GHOSTDAG data being read, which may not be staged yet.
	if blockHash.Equal(dm.genesisHash) {
		return false, nil
	}
	if blockHash.Equal(model.VirtualBlockHash) {
		return true, nil
	}
	checker, ok := dm.dagTraversalManager.(trustedDAAWindowChecker)
	if !ok {
		return false, nil
	}
	hasTrustedWindow, err := checker.HasTrustedDAAWindow(stagingArea, blockHash)
	if err != nil {
		return false, err
	}
	return !hasTrustedWindow, nil
}

// requiredDifficulty returns blockHash's required difficulty, from the memo when useMemo is set and an
// identical window was computed recently. The block's window heap slice is still obtained on a hit: for a
// block other than virtual, BlockWindowHeapSlice stages it, and its children's windows are built from it.
// That is cheap - the selected parent's slice and the merge set pushed into it - unlike the scan of every
// window block that computing the difficulty takes.
func (dm *difficultyManager) requiredDifficulty(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash,
	useMemo bool,
) (uint32, error) {
	var memoKey string
	if useMemo {
		var err error
		useMemo, err = dm.canMemoize(stagingArea, blockHash)
		if err != nil {
			return 0, err
		}
	}
	if useMemo {
		ghostdagData, err := dm.ghostdagStore.Get(dm.databaseContext, stagingArea, blockHash, false)
		if err != nil {
			return 0, err
		}
		memoKey = windowmemo.Key(ghostdagData)
		if bits, ok := dm.requiredDifficulties.Get(memoKey); ok {
			if !blockHash.Equal(model.VirtualBlockHash) {
				_, err := dm.dagTraversalManager.BlockWindowHeapSlice(stagingArea, blockHash, dm.difficultyAdjustmentWindowSize, true)
				if err != nil {
					return 0, err
				}
			}
			return bits, nil
		}
	}

	targetsWindow, err := dm.blockWindow(stagingArea, blockHash, dm.difficultyAdjustmentWindowSize)
	defer targetsWindow.free()
	if err != nil {
		return 0, err
	}
	bits, err := dm.requiredDifficultyFromTargetsWindow(targetsWindow)
	if err != nil {
		return 0, err
	}
	if useMemo {
		dm.requiredDifficulties.Add(memoKey, bits)
	}
	return bits, nil
}

func (dm *difficultyManager) requiredDifficultyFromTargetsWindow(targetsWindow blockWindow) (uint32, error) {
	if dm.disableDifficultyAdjustment {
		return dm.genesisBits, nil
	}

	// in the past this was < 2 as the comment explains, we changed it to under the window size to
	// make the hashrate(which is ~1.5GH/s) constant in the first 2641 blocks so that we won't have a lot of tips

	// We need at least 2 blocks to get a timestamp interval
	// We could instead clamp the timestamp difference to `targetTimePerBlock`,
	// but then everything will cancel out and we'll get the target from the last block, which will be the same as genesis.
	// We add 64 as a safety margin
	if targetsWindow.len() < 2 || targetsWindow.len() < dm.difficultyAdjustmentWindowSize {
		return dm.genesisBits, nil
	}

	windowMinTimestamp, windowMaxTimeStamp, windowMinIndex := targetsWindow.minMaxTimestamps()
	// Remove the last block from the window so to calculate the average target of dag.difficultyAdjustmentWindowSize blocks
	targetsWindow.remove(windowMinIndex)

	targetTimePerBlockMs := dm.targetTimePerBlock.Milliseconds()

	// We need to clamp the timestamp difference to 1 so that we'll never get a 0 target.
	actualTimeSpan := math.MaxInt64(windowMaxTimeStamp-windowMinTimestamp, 1)

	// Clamp the actual span to a bounded multiple of what this window's own size would expect, the
	// same kind of per-adjustment safety valve most PoW retarget algorithms use (e.g. Bitcoin's
	// classic +-4x clamp) to stop a single anomalously large timestamp gap in the window - a real
	// multi-hour node outage, a large reorg, clock skew, anything - from producing a target far
	// beyond what the window's own average target actually implies. Without this, one such gap can
	// push the computed target to powMax outright (observed on mainnet 2026-09-19: a multi-hour
	// outage did exactly this), and recovery is then gated on the window's sampling aging the gap
	// out, which takes on the order of the window size.
	//
	// An earlier version of this comment claimed that aging the gap out "can take far longer than the
	// window size" because a floor-difficulty block contributes less to the window's ranking than the
	// blocks it must displace. That is wrong. The window ranks blocks by DAA score, the size of a
	// block's past, which grows strictly along every DAG edge, so every new block outranks everything
	// in its own past whatever its own difficulty. Displacement is never the thing holding difficulty
	// down.
	//
	// What does hold it down is this formula's own fixed point: the target moves by
	// actualTimeSpan / (targetTimePerBlock * windowSize), which is just the window's mean block time
	// divided by the target block time. While the network produces blocks slower than the target, that
	// ratio stays above 1, the target keeps being revised upward, and once it reaches powMax it stays
	// pinned there - difficulty ratio 1 - no matter how long the node runs. Measured on mainnet
	// 2026-09-20: 0.83 blocks/sec against a 5 blocks/sec target, difficulty 1, ~87000 DAA score past
	// the point where the outage gap had long since left the window. A floor difficulty under those
	// conditions is this algorithm working, not failing to recover; it lifts only when block
	// production actually outpaces targetTimePerBlock.
	//
	// The same bound applies to a span that is too short. The blocks that fill the first window all have
	// genesis's difficulty, whatever their timestamps, and a timestamp only has to pass the past median time.
	// A miner could fill that window with blocks a few milliseconds apart, and the block after it had to be
	// about 11,000 times harder than genesis (measured with a window of 5,280 blocks), which stalls everyone
	// else. With the bound no block is more than timeSpanMultiple times harder than its window's average, so
	// raising the difficulty further takes blocks mined at the higher difficulty, not timestamps. A real rise
	// in hashrate is not held up much: the harder blocks enter the window and the next ones build on them.
	expectedTimeSpanMs := targetTimePerBlockMs * int64(targetsWindow.len())
	const timeSpanMultiple = 4
	if expectedTimeSpanMs > 0 {
		actualTimeSpan = min(actualTimeSpan, expectedTimeSpanMs*timeSpanMultiple)
		actualTimeSpan = max(actualTimeSpan, expectedTimeSpanMs/timeSpanMultiple, 1)
	}

	// Calculate new target difficulty as:
	// averageWindowTarget * (actualTimeSpan / (targetTimePerBlock * windowSize))
	// The result uses integer division which means it will be slightly
	// rounded down.
	div := new(big.Int)
	newTarget := targetsWindow.averageTarget()
	newTarget.
		Mul(newTarget, div.SetInt64(actualTimeSpan)).
		Div(newTarget, div.SetInt64(targetTimePerBlockMs))
	l := max(targetsWindow.len(), 0)
	windowLength, err := strconv.ParseUint(strconv.Itoa(l), 10, 64)
	if err != nil {
		return 0, err
	}
	newTarget.Div(newTarget, div.SetUint64(windowLength))
	// Check that newTarget is not above maximums possible target.
	if newTarget.Cmp(dm.powMax) > 0 {
		return difficulty.BigToCompact(dm.powMax), nil
	}
	newTargetBits := difficulty.BigToCompact(newTarget)

	return newTargetBits, nil
}

func (dm *difficultyManager) stageDAAScoreAndAddedBlocks(stagingArea *model.StagingArea,
	blockHash *externalapi.DomainHash,
	isBlockWithTrustedData bool,
) error {
	onEnd := logger.LogAndMeasureExecutionTime(log, "stageDAAScoreAndAddedBlocks")
	defer onEnd()

	daaScore, addedBlocks, err := dm.calculateDaaScoreAndAddedBlocks(stagingArea, blockHash, isBlockWithTrustedData)
	if err != nil {
		return err
	}

	dm.daaBlocksStore.StageDAAScore(stagingArea, blockHash, daaScore)
	dm.daaBlocksStore.StageBlockDAAAddedBlocks(stagingArea, blockHash, addedBlocks)
	return nil
}

// calculateDaaScoreAndAddedBlocks returns blockHash's DAA score and the blocks it added to it.
//
// The DAA score is the block count of the block's past: its selected parent's score plus its whole merge set,
// blue and red. Every block of past(B) lies in exactly one merge set along B's selected chain, so this is
// |past(B)| (plus genesis's own header score), and it grows strictly along every DAG edge - a block's past
// strictly contains each parent's. It depends on no colouring and on no blue work. The DAGKnight paper (section
// 5.2) names block count as the proxy for absolute time that minting and timelocks use; finality, merge depth
// and pruning measure depth in it too.
//
// kaspad counted only the merge set blocks inside the DAA window, to keep long-withheld blocks out of the
// score. The DAA window now ranks blocks by this score, so that exclusion moved there: a withheld block saw
// little of the DAG, has a low score and stays out of the window, but it is still a block in the past and is
// counted here. The merge set is bounded by MergeSetSizeLimit, below the window size on every network.
func (dm *difficultyManager) calculateDaaScoreAndAddedBlocks(stagingArea *model.StagingArea,
	blockHash *externalapi.DomainHash,
	isBlockWithTrustedData bool,
) (uint64, []*externalapi.DomainHash, error) {
	if blockHash.Equal(dm.genesisHash) {
		genesisHeader, err := dm.headerStore.BlockHeader(dm.databaseContext, stagingArea, dm.genesisHash)
		if err != nil {
			return 0, nil, err
		}
		return genesisHeader.DAAScore(), nil, nil
	}

	ghostdagData, err := dm.ghostdagStore.Get(dm.databaseContext, stagingArea, blockHash, false)
	if database.IsNotFoundError(err) {
		log.Infof("calculateDaaScoreAndAddedBlocks failed to retrieve with %s\n", blockHash)
		return 0, nil, err
	}
	if err != nil {
		return 0, nil, err
	}
	daaAddedBlocks := make([]*externalapi.DomainHash, 0, len(ghostdagData.MergeSetBlues())+len(ghostdagData.MergeSetReds()))
	daaAddedBlocks = append(daaAddedBlocks, ghostdagData.MergeSetBlues()...)
	daaAddedBlocks = append(daaAddedBlocks, ghostdagData.MergeSetReds()...)

	var daaScore uint64
	if isBlockWithTrustedData {
		daaScore, err = dm.daaBlocksStore.DAAScore(dm.databaseContext, stagingArea, blockHash)
		if err != nil {
			return 0, nil, err
		}
	} else {
		selectedParentDAAScore, err := dm.daaBlocksStore.DAAScore(dm.databaseContext, stagingArea, ghostdagData.SelectedParent())
		if err != nil {
			return 0, nil, err
		}
		daaScore = selectedParentDAAScore + uint64(len(daaAddedBlocks))
	}

	return daaScore, daaAddedBlocks, nil
}
