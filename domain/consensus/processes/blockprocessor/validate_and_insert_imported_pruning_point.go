package blockprocessor

import (
	"github.com/HoosatNetwork/HTND/v2/domain/consensus/model"
	"github.com/HoosatNetwork/HTND/v2/domain/consensus/model/externalapi"
	"github.com/HoosatNetwork/HTND/v2/domain/consensus/ruleerrors"
	"github.com/pkg/errors"
)

func (bp *blockProcessor) validateAndInsertImportedPruningPoint(
	stagingArea *model.StagingArea, newPruningPointHash *externalapi.DomainHash,
) error {
	log.Info("Checking that the given pruning point is the expected pruning point")

	err := bp.validateImportedPruningPointChain(stagingArea, newPruningPointHash)
	if err != nil {
		return err
	}

	log.Infof("Updating consensus state manager according to the new pruning point %s", newPruningPointHash)
	err = bp.consensusStateManager.ImportPruningPointUTXOSet(stagingArea, newPruningPointHash)
	if err != nil {
		return err
	}

	err = bp.updateVirtualAcceptanceDataAfterImportingPruningPoint(stagingArea)
	if err != nil {
		return err
	}

	return nil
}

// validateImportedPruningPointChain runs HTN-006's two checks on a pruning point imported during IBD:
//
//   - IsValidPruningPoint: that the pruning point the peer gave us is the one our own headers imply.
//     Without it, IBD adopts whatever pruning point the peer names.
//   - ArePruningPointsInValidChain: that the newest end of the pruning point list matches what the
//     headers commit to: the headers above the pruning point commit to it, and the pruning point
//     its own header commits to is stored just below it. Without it, a peer can supply a list for an
//     unrelated chain.
func (bp *blockProcessor) validateImportedPruningPointChain(
	stagingArea *model.StagingArea, newPruningPointHash *externalapi.DomainHash,
) error {
	isValidPruningPoint, err := bp.pruningManager.IsValidPruningPoint(stagingArea, newPruningPointHash)
	if err != nil {
		return err
	}
	if !isValidPruningPoint {
		return errors.Wrapf(ruleerrors.ErrUnexpectedPruningPoint,
			"%s is not a valid pruning point", newPruningPointHash)
	}

	arePruningPointsInValidChain, err := bp.pruningManager.ArePruningPointsInValidChain(stagingArea)
	if err != nil {
		return err
	}
	if !arePruningPointsInValidChain {
		return errors.Wrapf(ruleerrors.ErrInvalidPruningPointsChain,
			"the pruning point list does not match the pruning point headers' commitments")
	}

	return nil
}
