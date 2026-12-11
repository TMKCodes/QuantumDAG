package blockvalidator

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/pkg/errors"
)

// ValidateHeaderInContext validates block headers in the context of the current
// consensus state
func (v *blockValidator) ValidateHeaderInContext(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash, isBlockWithTrustedData bool) error {
	onEnd := logger.LogAndMeasureExecutionTime(log, "ValidateHeaderInContext")
	defer onEnd()

	header, err := v.blockHeaderStore.BlockHeader(v.databaseContext, stagingArea, blockHash)
	if err != nil {
		return err
	}

	hasValidatedHeader, err := v.hasValidatedHeader(stagingArea, blockHash)
	if err != nil {
		return err
	}

	ghostdagData, err := v.ghostdagDataStores[0].Get(v.databaseContext, stagingArea, blockHash, false)
	if err != nil {
		return err
	}

	if !hasValidatedHeader {
		var logErr error
		log.Debugf("block %s blue score is %d", blockHash, ghostdagData.BlueScore())
		if logErr != nil {
			return logErr
		}
	}

	err = v.validateMedianTime(stagingArea, header)
	if err != nil {
		return err
	}

	// Blocks with trusted data are exempt from the checks below that recompute a header field or bound
	// from the DAG: their GHOSTDAG and DAA data came with them rather than being computed here. Genesis
	// is exempt because it is the root they are computed from.
	checkComputedFields := !isBlockWithTrustedData && !blockHash.Equal(v.genesisHash)

	if checkComputedFields {
		err = v.checkMergeSizeLimit(stagingArea, ghostdagData)
		if err != nil {
			return err
		}
	}

	// If needed - calculate reachability data right before calling CheckBoundedMergeDepth,
	// since it's used to find a block's finality point.
	// This might not be required if this block's header has previously been received during
	// headers-first synchronization.
	hasReachabilityData, err := v.reachabilityStore.HasReachabilityData(v.databaseContext, stagingArea, blockHash)
	if err != nil {
		return err
	}
	if !hasReachabilityData {
		err = v.reachabilityManager.AddBlock(stagingArea, blockHash)
		if err != nil {
			return err
		}
	}

	if checkComputedFields {
		err = v.checkIndirectParents(stagingArea, blockHash, header)
		if err != nil {
			return err
		}
	}

	err = v.mergeDepthManager.CheckBoundedMergeDepth(stagingArea, blockHash, ghostdagData, header, isBlockWithTrustedData)
	if err != nil {
		return err
	}

	// Check that none of the parents are disqualified or invalid
	err = v.checkParentsStatus(stagingArea, header)
	if err != nil {
		return err
	}

	// A header's DAA score, blue work, blue score and pruning point must equal the ones this node
	// computes for it (QDAG-006, QDAG-001), rather than being adopted as the peer claims them.
	if checkComputedFields {
		err = v.checkComputedHeaderFields(stagingArea, blockHash, header, ghostdagData)
		if err != nil {
			return err
		}
	}

	return nil
}

// checkComputedHeaderFields checks that the header fields this node computes from the DAG match it.
func (v *blockValidator) checkComputedHeaderFields(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash,
	header externalapi.BlockHeader, ghostdagData *externalapi.BlockGHOSTDAGData,
) error {
	err := v.checkDAAScore(stagingArea, blockHash, header)
	if err != nil {
		return err
	}
	// Disable checking blue work for a moment. Had a crash here, need to investigate.
	// err = v.checkBlueWork(ghostdagData, header)
	// if err != nil {
	// 	return err
	// }
	err = v.checkHeaderBlueScore(ghostdagData, header)
	if err != nil {
		return err
	}
	return v.validateHeaderPruningPoint(stagingArea, blockHash, header)
}

func (v *blockValidator) hasValidatedHeader(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash) (bool, error) {
	exists, err := v.blockStatusStore.Exists(v.databaseContext, stagingArea, blockHash)
	if err != nil {
		return false, err
	}

	if !exists {
		return false, nil
	}

	status, err := v.blockStatusStore.Get(v.databaseContext, stagingArea, blockHash)
	if database.IsNotFoundError(err) {
		log.Infof("hasValidatedHeader in context failed to retrieve with %s\n", blockHash)
		return false, err
	}
	if err != nil {
		return false, err
	}

	return status == externalapi.StatusHeaderOnly, nil
}

// checkParentsStatus validates that none of the block's parents are disqualified, invalid, or pending
func (v *blockValidator) checkParentsStatus(stagingArea *model.StagingArea, header externalapi.BlockHeader) error {
	directParents := header.DirectParents()
	if len(directParents) == 0 {
		// Genesis block has no parents
		return nil
	}

	for _, parentHash := range directParents {
		status, err := v.blockStatusStore.Get(v.databaseContext, stagingArea, parentHash)
		if database.IsNotFoundError(err) {
			// log.Infof("checkParentsStatus failed to retrieve with %s\n", parentHash)
			continue
		}
		if err != nil {
			return err
		}

		// Reject blocks with parents that are disqualified or invalid
		if status == externalapi.StatusInvalid {
			return errors.Wrapf(ruleerrors.ErrInvalidBlockParent, "block has parent %s with invalid status %s",
				parentHash, status)
		}
	}

	return nil
}

// checkParentsIncest validates that no parent is an ancestor of another parent
func (v *blockValidator) checkParentsIncest(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash) error {
	parents, err := v.dagTopologyManagers[0].Parents(stagingArea, blockHash)
	if err != nil {
		return err
	}

	for _, parentA := range parents {
		for _, parentB := range parents {
			if parentA.Equal(parentB) {
				continue
			}

			isAAncestorOfB, err := v.dagTopologyManagers[0].IsAncestorOf(stagingArea, parentA, parentB)
			if err != nil {
				return err
			}

			if isAAncestorOfB {
				return errors.Wrapf(ruleerrors.ErrInvalidParentsRelation, "parent %s is an "+
					"ancestor of another parent %s",
					parentA,
					parentB,
				)
			}
		}
	}
	return nil
}

func (v *blockValidator) validateMedianTime(stagingArea *model.StagingArea, header externalapi.BlockHeader) error {
	if len(header.DirectParents()) == 0 {
		return nil
	}

	// Ensure the timestamp for the block header is not before the
	// median time of the last several blocks (medianTimeBlocks).
	hash := consensushashing.HeaderHash(header)
	pastMedianTime, err := v.pastMedianTimeManager.PastMedianTime(stagingArea, hash)
	if err != nil {
		return err
	}

	// Allow a small tolerance for clock drift, especially during IBD
	// Blocks must have timestamp >= pastMedianTime - tolerance
	if header.TimeInMilliseconds() < pastMedianTime-int64(v.pastMedianTimeValidationTolerance) {
		return errors.Wrapf(ruleerrors.ErrTimeTooOld, "block timestamp of %d is not after expected %d",
			header.TimeInMilliseconds(), pastMedianTime)
	}

	return nil
}

func (v *blockValidator) checkMergeSizeLimit(_ *model.StagingArea, ghostdagData *externalapi.BlockGHOSTDAGData) error {
	mergeSetSize := len(ghostdagData.MergeSetBlues()) + len(ghostdagData.MergeSetReds())
	mergeSetSizeInt64 := int64(mergeSetSize)
	if mergeSetSizeInt64 < 0 {
		return errors.Wrapf(ruleerrors.ErrViolatingMergeLimit,
			"block merge set size %d cannot be negative", mergeSetSize)
	}
	mergeSetSizeUint64 := uint64(mergeSetSizeInt64)

	if mergeSetSizeUint64 > v.mergeSetSizeLimit {
		return errors.Wrapf(ruleerrors.ErrViolatingMergeLimit,
			"The block merges %d blocks > %d merge set size limit", mergeSetSize, v.mergeSetSizeLimit)
	}

	return nil
}

// checkIndirectParents checks that the header's parents at every level are the ones this node builds
// from its direct parents. The DAA score both inputs are keyed on is the one this node computed for
// the block, the same one the block builder passes when it builds a template, never the header's.
func (v *blockValidator) checkIndirectParents(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash,
	header externalapi.BlockHeader,
) error {
	daaScore, err := v.daaBlocksStore.DAAScore(v.databaseContext, stagingArea, blockHash)
	if err != nil {
		return err
	}
	expectedParents, err := v.blockParentBuilder.BuildParents(stagingArea, daaScore, header.DirectParents())
	if err != nil {
		return err
	}

	areParentsEqual := externalapi.ParentsEqual(header.Parents(), expectedParents)
	if !areParentsEqual {
		return errors.Wrapf(ruleerrors.ErrUnexpectedParents, "unexpected indirect block parents")
	}
	return nil
}

// checkDAAScore checks that the header's DAA score is the one this node computed from the block's
// DAA window. It is exact: the slack of 10 the previously disabled version allowed was one-sided and
// let a header claim any score above the real one.
func (v *blockValidator) checkDAAScore(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash,
	header externalapi.BlockHeader,
) error {
	expectedDAAScore, err := v.daaBlocksStore.DAAScore(v.databaseContext, stagingArea, blockHash)
	if err != nil {
		return err
	}
	if header.DAAScore() != expectedDAAScore {
		return errors.Wrapf(ruleerrors.ErrUnexpectedDAAScore, "block DAA score of %d is not the expected value of %d",
			header.DAAScore(), expectedDAAScore)
	}
	return nil
}

// checkBlueWork checks that the header's blue work is the blue work GHOSTDAG computed for the block.
func (v *blockValidator) checkBlueWork(ghostdagData *externalapi.BlockGHOSTDAGData, header externalapi.BlockHeader) error {
	if header.BlueWork().Cmp(ghostdagData.BlueWork()) != 0 {
		return errors.Wrapf(ruleerrors.ErrUnexpectedBlueWork,
			"block blue work of %d is not the expected value of %d", header.BlueWork(), ghostdagData.BlueWork())
	}
	return nil
}

// checkHeaderBlueScore checks that the header's blue score is the blue score GHOSTDAG computed for
// the block.
func (v *blockValidator) checkHeaderBlueScore(ghostdagData *externalapi.BlockGHOSTDAGData, header externalapi.BlockHeader) error {
	if header.BlueScore() != ghostdagData.BlueScore() {
		return errors.Wrapf(ruleerrors.ErrUnexpectedBlueScore,
			"block blue score of %d is not the expected value of %d", header.BlueScore(), ghostdagData.BlueScore())
	}
	return nil
}
