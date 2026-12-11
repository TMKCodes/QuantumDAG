package difficultymanager

import (
	"math/big"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/util/difficulty"
	"github.com/pkg/errors"
)

func (dm *difficultyManager) EstimateNetworkHashesPerSecond(startHash *externalapi.DomainHash, windowSize int) (uint64, error) {
	onEnd := logger.LogAndMeasureExecutionTime(log, "EstimateNetworkHashesPerSecond")
	defer onEnd()

	stagingArea := model.NewStagingArea()
	return dm.estimateNetworkHashesPerSecond(stagingArea, startHash, windowSize)
}

func (dm *difficultyManager) estimateNetworkHashesPerSecond(stagingArea *model.StagingArea,
	startHash *externalapi.DomainHash, windowSize int,
) (uint64, error) {
	const minWindowSize = 1000
	if windowSize < minWindowSize {
		return 0, errors.Errorf("windowSize must be equal to or greater than %d", minWindowSize)
	}

	blockWindow, err := dm.blockWindow(stagingArea, startHash, windowSize)
	defer blockWindow.free()
	if err != nil {
		return 0, err
	}
	defer blockWindow.free()

	// return 0 if no blocks had been mined yet
	if len(blockWindow.pairs) == 0 {
		return 0, nil
	}

	minWindowTimestamp, maxWindowTimestamp, _ := blockWindow.minMaxTimestamps()
	if minWindowTimestamp == maxWindowTimestamp {
		return 0, errors.Errorf("min window timestamp is equal to the max window timestamp")
	}

	// The work done over the window's time span: the summed work of its blocks, each from its own bits. Blue
	// work would count only the blues of one chain's view, and its spread across the window is not that work
	// once DAGKnight, not blue work, picks chain parents. The oldest block's own work was done before the span
	// starts, so it is left out.
	work := new(big.Int)
	for i, block := range blockWindow.blocks {
		if i == blockWindow.minTimestampIndex {
			continue
		}
		work.Add(work, difficulty.CalcWork(block.bits))
	}

	windowsDiff := (maxWindowTimestamp - minWindowTimestamp) / 1000 // Divided by 1000 to convert milliseconds to seconds
	if windowsDiff == 0 {
		return 0, nil
	}

	nominator := work
	denominator := big.NewInt(windowsDiff)
	networkHashesPerSecondBigInt := new(big.Int).Div(nominator, denominator)
	return networkHashesPerSecondBigInt.Uint64(), nil
}
