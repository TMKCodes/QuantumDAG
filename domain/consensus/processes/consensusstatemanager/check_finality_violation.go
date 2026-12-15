package consensusstatemanager

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

func (csm *consensusStateManager) isViolatingFinality(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash,
	virtualFinalityPoint *externalapi.DomainHash, pruningPoint *externalapi.DomainHash,
) (isViolatingFinality bool, shouldSendNotification bool, err error) {
	log.Tracef("isViolatingFinality start for block %s", blockHash)
	defer log.Tracef("isViolatingFinality end for block %s", blockHash)

	if blockHash.Equal(csm.genesisHash) {
		log.Debugf("Block %s is the genesis block, "+
			"and does not violate finality by definition", blockHash)
		return false, false, nil
	}

	// The virtual finality point and pruning point are the same for every tip checked
	// during a single resolve pass, so callers that scan many tips (tipStatusIfUsable in
	// ResolveVirtual and findNextPendingTip) compute them once and pass them in to avoid
	// repeating the same DB reads and DAG traversals per tip. Nil means "compute here",
	// which is fine for single-call sites like AddBlock.
	if virtualFinalityPoint == nil {
		virtualFinalityPoint, err = csm.finalityManager.VirtualFinalityPoint(stagingArea)
		if err != nil {
			return false, false, err
		}
	}
	log.Debugf("The virtual finality point is: %s", virtualFinalityPoint)

	if pruningPoint == nil {
		pruningPoint, err = csm.pruningStore.PruningPoint(csm.databaseContext, stagingArea)
		if err != nil {
			return false, false, err
		}
	}
	log.Debugf("The pruning point is: %s", pruningPoint)

	var finalityPoint *externalapi.DomainHash
	isFinalityPointInPastOfPruningPoint, err := csm.dagTopologyManager.IsAncestorOf(stagingArea, virtualFinalityPoint, pruningPoint)
	if err != nil {
		return false, false, err
	}

	if !isFinalityPointInPastOfPruningPoint {
		finalityPoint = virtualFinalityPoint
	} else {
		log.Debugf("The virtual finality point is %s in the past of the pruning point, so finality is validated "+
			"using the pruning point", virtualFinalityPoint)
		finalityPoint = pruningPoint
	}

	isInSelectedParentChainOfFinalityPoint, err := csm.dagTopologyManager.IsInSelectedParentChainOf(stagingArea, finalityPoint, blockHash)
	if err != nil {
		return false, false, err
	}

	if !isInSelectedParentChainOfFinalityPoint {
		if !isFinalityPointInPastOfPruningPoint {
			return true, true, nil
		}
		// On IBD it's pretty normal to get blocks in the anticone of the pruning
		// point, so we don't notify on cases when the pruning point is in the future
		// of the finality point.
		log.Debugf("Block %s violates finality, but qdag is currently doing IBD, so this is normal", blockHash)
		return true, false, nil
	}
	log.Debugf("Block %s does not violate finality", blockHash)

	return false, false, nil
}
