package pastmediantimemanager

import (
	"sort"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/sorters"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/windowmemo"
	"github.com/pkg/errors"
)

// pastMedianTimeManager provides a method to resolve the
// past median time of a block
type pastMedianTimeManager struct {
	timestampDeviationTolerance int

	databaseContext model.DBReader

	dagTraversalManager model.DAGTraversalManager

	blockHeaderStore  model.BlockHeaderStore
	ghostdagDataStore model.GHOSTDAGDataStore

	genesisHash *externalapi.DomainHash

	virtualPastMedianTimeCache int64
	// pastMedianTimes remembers the past median time of recent windows; see package windowmemo. The
	// same window used to be scanned and sorted for a validated block, for virtual and for each block
	// template's prospective block.
	pastMedianTimes *windowmemo.Memo[int64]
}

// New instantiates a new PastMedianTimeManager
func New(timestampDeviationTolerance int,
	databaseContext model.DBReader,
	dagTraversalManager model.DAGTraversalManager,
	blockHeaderStore model.BlockHeaderStore,
	ghostdagDataStore model.GHOSTDAGDataStore,
	genesisHash *externalapi.DomainHash,
) model.PastMedianTimeManager {
	return &pastMedianTimeManager{
		timestampDeviationTolerance: timestampDeviationTolerance,
		databaseContext:             databaseContext,

		dagTraversalManager: dagTraversalManager,

		blockHeaderStore:  blockHeaderStore,
		ghostdagDataStore: ghostdagDataStore,
		genesisHash:       genesisHash,
		pastMedianTimes:   windowmemo.New[int64](1024),
	}
}

// PastMedianTime returns the past median time for some block
func (pmtm *pastMedianTimeManager) PastMedianTime(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash) (int64, error) {
	if blockHash == model.VirtualBlockHash && pmtm.virtualPastMedianTimeCache != 0 {
		return pmtm.virtualPastMedianTimeCache, nil
	}
	memoKey, err := pmtm.memoKey(stagingArea, blockHash)
	if err != nil {
		return 0, err
	}
	if memoKey != "" {
		if pastMedianTime, ok := pmtm.pastMedianTimes.Get(memoKey); ok {
			// BlockWindow stages a block's window slice, which its children's windows are built from, so
			// it is still obtained; only the scan and sort of its timestamps is skipped.
			if blockHash != model.VirtualBlockHash {
				_, err := pmtm.dagTraversalManager.BlockWindow(stagingArea, blockHash, pmtm.windowSize())
				if err != nil {
					return 0, err
				}
			}
			if blockHash == model.VirtualBlockHash {
				pmtm.virtualPastMedianTimeCache = pastMedianTime
			}
			return pastMedianTime, nil
		}
	}

	window, err := pmtm.dagTraversalManager.BlockWindow(stagingArea, blockHash, pmtm.windowSize())
	if err != nil {
		return 0, err
	}
	if len(window) == 0 {
		header, err := pmtm.blockHeaderStore.BlockHeader(pmtm.databaseContext, stagingArea, pmtm.genesisHash)
		if err != nil {
			return 0, err
		}
		return header.TimeInMilliseconds(), nil
	}

	pastMedianTime, err := pmtm.windowMedianTimestamp(stagingArea, window)
	if err != nil {
		return 0, err
	}

	if blockHash == model.VirtualBlockHash {
		pmtm.virtualPastMedianTimeCache = pastMedianTime
	}
	if memoKey != "" {
		pmtm.pastMedianTimes.Add(memoKey, pastMedianTime)
	}

	return pastMedianTime, nil
}

func (pmtm *pastMedianTimeManager) windowSize() int {
	return 2*pmtm.timestampDeviationTolerance - 1
}

// trustedDAAWindowChecker is implemented by the DAG traversal manager; see HasTrustedDAAWindow.
type trustedDAAWindowChecker interface {
	HasTrustedDAAWindow(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash) (bool, error)
}

// memoKey returns blockHash's window memo key, or "" when its window is not derived from its merge set -
// it has a trusted DAA window of its own - or cannot be told to be. Genesis is left out: its window is
// empty without its GHOSTDAG data being read, which may not be staged yet.
func (pmtm *pastMedianTimeManager) memoKey(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash) (string, error) {
	if blockHash.Equal(pmtm.genesisHash) {
		return "", nil
	}
	if !blockHash.Equal(model.VirtualBlockHash) {
		checker, ok := pmtm.dagTraversalManager.(trustedDAAWindowChecker)
		if !ok {
			return "", nil
		}
		hasTrustedWindow, err := checker.HasTrustedDAAWindow(stagingArea, blockHash)
		if err != nil {
			return "", err
		}
		if hasTrustedWindow {
			return "", nil
		}
	}
	ghostdagData, err := pmtm.ghostdagDataStore.Get(pmtm.databaseContext, stagingArea, blockHash, false)
	if err != nil {
		return "", err
	}
	return windowmemo.Key(ghostdagData), nil
}

func (pmtm *pastMedianTimeManager) windowMedianTimestamp(
	stagingArea *model.StagingArea, window []*externalapi.DomainHash,
) (int64, error) {
	if len(window) == 0 {
		return 0, errors.New("Cannot calculate median timestamp for an empty block window")
	}

	timestamps := make([]int64, len(window))
	for i, blockHash := range window {
		blockHeader, err := pmtm.blockHeaderStore.BlockHeader(pmtm.databaseContext, stagingArea, blockHash)
		if err != nil {
			return 0, err
		}
		timestamps[i] = blockHeader.TimeInMilliseconds()
	}

	sort.Sort(sorters.Int64Slice(timestamps))

	return timestamps[len(timestamps)/2], nil
}

func (pmtm *pastMedianTimeManager) InvalidateVirtualPastMedianTimeCache() {
	pmtm.virtualPastMedianTimeCache = 0
}
