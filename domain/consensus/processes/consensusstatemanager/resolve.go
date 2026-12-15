package consensusstatemanager

import (
	"sort"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/util/staging"
	"github.com/pkg/errors"
)

// resolveCandidateTips returns the DAG tips with every disqualified tip replaced as calculateNewTips replaces it. A tip
// ResolveVirtual disqualifies stays in the stored tips until the next block is added, and it would hide the valid blocks
// below it: virtual's next pending tip would be a lighter one, and the completely resolved path picks virtual's parents
// only from tips no heavier than that. RecomputeVirtual picks virtual's parents from the same set.
func (csm *consensusStateManager) resolveCandidateTips(stagingArea *model.StagingArea) ([]*externalapi.DomainHash, error) {
	tips, err := csm.consensusStateStore.Tips(stagingArea, csm.databaseContext)
	if err != nil {
		return nil, err
	}
	candidates := make([]*externalapi.DomainHash, 0, len(tips))
	var disqualifiedTips []*externalapi.DomainHash
	for _, tip := range tips {
		status, err := csm.blockStatusStore.Get(csm.databaseContext, stagingArea, tip)
		if err != nil && !database.IsNotFoundError(err) {
			return nil, err
		}
		if err == nil && status == externalapi.StatusDisqualifiedFromChain {
			disqualifiedTips = append(disqualifiedTips, tip)
			continue
		}
		candidates = append(candidates, tip) // a tip without a status is left to the callers, as before
	}
	candidates, err = csm.appendAncestorsCoveredOnlyByDisqualified(stagingArea, candidates, disqualifiedTips)
	if err != nil {
		return nil, err
	}
	return csm.dropTipsInPastOfOtherTips(stagingArea, candidates)
}

func (csm *consensusStateManager) tipsInDecreasingDAGKnightOrder(stagingArea *model.StagingArea) ([]*externalapi.DomainHash, error) {
	tips, err := csm.resolveCandidateTips(stagingArea)
	if err != nil {
		return nil, err
	}
	return csm.orderTipsByDAGKnight(stagingArea, tips)
}

func (csm *consensusStateManager) orderTipsByDAGKnight(stagingArea *model.StagingArea, tips []*externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	ordered := make([]*externalapi.DomainHash, 0, len(tips))
	err := csm.visitTipsInDAGKnightOrder(stagingArea, tips, func(tip *externalapi.DomainHash) (bool, error) {
		ordered = append(ordered, tip)
		return false, nil
	})
	if err != nil {
		return nil, err
	}
	return ordered, nil
}

// visitTipsInDAGKnightOrder calls visit on tips in DAGKnight tip order until visit returns true. The order is built one
// pick at a time: the next tip is DAGKnight's chain-parent choice among the remaining tips (chooseAmongVirtualCandidates,
// the choice GHOSTDAG makes for virtual over its parents) and is then removed. Past
// constants.MaxDAGKnightTips picks the remaining tips follow in hash order (a deterministic fallback: each pick costs
// a DAGKnight tournament), and tips without GHOSTDAG data come last. A caller that stops early pays only for the
// picks it looked at; the tips it is shown are the same as orderTipsByDAGKnight's, in the same order.
func (csm *consensusStateManager) visitTipsInDAGKnightOrder(stagingArea *model.StagingArea, tips []*externalapi.DomainHash,
	visit func(tip *externalapi.DomainHash) (stop bool, err error),
) error {
	visitAll := func(hashes []*externalapi.DomainHash) (bool, error) {
		for _, tip := range hashes {
			stop, err := visit(tip)
			if err != nil || stop {
				return stop, err
			}
		}
		return false, nil
	}
	if len(tips) <= 1 {
		_, err := visitAll(tips)
		return err
	}

	withGD := make([]*externalapi.DomainHash, 0, len(tips))
	withoutGD := make([]*externalapi.DomainHash, 0)
	for _, tip := range tips {
		_, err := csm.ghostdagDataStore.Get(csm.databaseContext, stagingArea, tip, false)
		if database.IsNotFoundError(err) {
			withoutGD = append(withoutGD, tip)
			continue
		}
		if err != nil {
			return err
		}
		withGD = append(withGD, tip)
	}

	remaining := withGD
	picks := 0
	for len(remaining) > 1 && picks < constants.MaxDAGKnightTips {
		selectedTip, err := csm.chooseAmongVirtualCandidates(stagingArea, remaining)
		if err != nil {
			return err
		}

		pickedIdx := -1
		for i, tip := range remaining {
			if tip.Equal(selectedTip) {
				pickedIdx = i
				break
			}
		}
		if pickedIdx < 0 {
			return errors.Errorf("DAGKnight picked %s, which is not one of the %d remaining tips", selectedTip, len(remaining))
		}
		picked := remaining[pickedIdx]
		remaining = append(remaining[:pickedIdx:pickedIdx], remaining[pickedIdx+1:]...)
		picks++
		stop, err := visit(picked)
		if err != nil || stop {
			return err
		}
	}

	// Past MaxDAGKnightTips picks - each tip so far was DAGKnight's choice and the caller rejected it - the rest are
	// tried in hash order. Every pick costs a tournament over the remaining tips, and an adversary who can make
	// tips UTXO-invalid could otherwise make the walk quadratic in DAGKnight calls. Hash order is deliberately not
	// a heaviness measure: it carries no fork-choice meaning that could disagree with DAGKnight's.
	sort.Slice(remaining, func(i, j int) bool { return remaining[i].Less(remaining[j]) })
	if stop, err := visitAll(remaining); err != nil || stop {
		return err
	}
	_, err := visitAll(withoutGD)
	return err
}

func (csm *consensusStateManager) orderedCandidateTips(stagingArea *model.StagingArea) ([]*externalapi.DomainHash, error) {
	tips, needsDAGKnightOrder, err := csm.candidateTipsForResolve(stagingArea)
	if err != nil {
		return nil, err
	}
	if needsDAGKnightOrder {
		return csm.orderTipsByDAGKnight(stagingArea, tips)
	}
	return tips, nil
}

// candidateTipsForResolve returns the candidate tips ResolveVirtual walks. They are returned unordered with
// needsDAGKnightOrder set: they are ordered by DAGKnight's OrderDAG over the sub-DAG between them and their latest
// common chain ancestor, which is expensive, so ResolveVirtual orders them only when the order can change its choice.
func (csm *consensusStateManager) candidateTipsForResolve(stagingArea *model.StagingArea) (
	tips []*externalapi.DomainHash, needsDAGKnightOrder bool, err error,
) {
	tips, err = csm.resolveCandidateTips(stagingArea)
	return tips, true, err
}

// tipStatusIfUsable checks finality (using knownFinalityViolatingTips) and returns the tip's
// status and usable=true iff it is StatusUTXOValid or StatusUTXOPendingVerification.
func (csm *consensusStateManager) tipStatusIfUsable(stagingArea *model.StagingArea, tip *externalapi.DomainHash,
	virtualFinalityPoint *externalapi.DomainHash, pruningPoint *externalapi.DomainHash,
) (externalapi.BlockStatus, bool, error) {
	log.Debugf("Resolving tip %s", tip)

	// isViolatingFinality is monotonic - the finality/pruning point it checks against only moves
	// forward, so a tip confirmed violating it once can never pass later - see
	// knownFinalityViolatingTips' own comment.
	if csm.knownFinalityViolatingTips.Contains(tip) {
		log.Debugf("Tip %s is already known to violate finality, skipping the check", tip)
		return externalapi.StatusInvalid, false, nil
	}

	// The virtual finality point and pruning point don't change while scanning tips, so if the
	// caller didn't supply them, compute them once here rather than once per tip inside
	// isViolatingFinality.
	if virtualFinalityPoint == nil || pruningPoint == nil {
		var err2 error
		if virtualFinalityPoint == nil {
			virtualFinalityPoint, err2 = csm.finalityManager.VirtualFinalityPoint(stagingArea)
			if err2 != nil {
				return externalapi.StatusInvalid, false, err2
			}
		}
		if pruningPoint == nil {
			pruningPoint, err2 = csm.pruningStore.PruningPoint(csm.databaseContext, stagingArea)
			if err2 != nil {
				return externalapi.StatusInvalid, false, err2
			}
		}
	}

	isViolatingFinality, shouldNotify, err := csm.isViolatingFinality(stagingArea, tip, virtualFinalityPoint, pruningPoint)
	if err != nil {
		return externalapi.StatusInvalid, false, err
	}

	if isViolatingFinality {
		csm.knownFinalityViolatingTips.Add(tip)
		log.Infof("Tip %s is violating finality", tip)
		if shouldNotify {
			// TODO: Send finality conflict notification
			log.Warnf("Skipping %s tip resolution because it violates finality", tip)
		}
		return externalapi.StatusInvalid, false, nil
	}

	status, err := csm.blockStatusStore.Get(csm.databaseContext, stagingArea, tip)
	log.Debugf("Tip status %s", status)
	if err != nil {
		return externalapi.StatusInvalid, false, err
	}
	usable := status == externalapi.StatusUTXOValid || status == externalapi.StatusUTXOPendingVerification
	return status, usable, nil
}

func (csm *consensusStateManager) findNextPendingTip(stagingArea *model.StagingArea) (*externalapi.DomainHash, externalapi.BlockStatus, error) {
	orderedTips, err := csm.orderedCandidateTips(stagingArea)
	if err != nil {
		return nil, externalapi.StatusInvalid, err
	}

	// The virtual finality point and pruning point don't change while scanning the tips,
	// so compute them once to avoid repeating the same DB reads and DAG traversals per tip.
	virtualFinalityPoint, err := csm.finalityManager.VirtualFinalityPoint(stagingArea)
	if err != nil {
		return nil, externalapi.StatusInvalid, err
	}
	pruningPoint, err := csm.pruningStore.PruningPoint(csm.databaseContext, stagingArea)
	if err != nil {
		return nil, externalapi.StatusInvalid, err
	}

	for _, tip := range orderedTips {
		status, usable, err := csm.tipStatusIfUsable(stagingArea, tip, virtualFinalityPoint, pruningPoint)
		if err != nil {
			return nil, externalapi.StatusInvalid, err
		}
		if usable {
			return tip, status, nil
		}
	}

	return csm.findPendingTipInHeadersChain(stagingArea, orderedTips)
}

func (csm *consensusStateManager) findPendingTipInHeadersChain(stagingArea *model.StagingArea, orderedTips []*externalapi.DomainHash) (*externalapi.DomainHash, externalapi.BlockStatus, error) {
	// If no pending tip found among DAG tips, check the headers selected parent chain.
	// This handles the case where blocks in the selected chain are not yet tips
	// (e.g., during IBD when bodies are being synced and blocks have StatusHeaderOnly).
	log.Debugf("No pending tip found among DAG tips, checking headers selected parent chain")
	headerSelectedTip, err := csm.headersSelectedTipStore.HeadersSelectedTip(csm.databaseContext, stagingArea)
	if err != nil {
		log.Warnf("Failed to get headers selected tip: %v", err)
	} else if headerSelectedTip != nil {
		currentHash := headerSelectedTip
		for {
			status, err := csm.blockStatusStore.Get(csm.databaseContext, stagingArea, currentHash)
			if database.IsNotFoundError(err) {
				log.Debugf("Block %s not found in status store, walking up selected parent chain", currentHash)
				break
			}
			if err != nil {
				log.Warnf("Failed to get status for block %s: %v", currentHash, err)
				break
			}
			if status == externalapi.StatusUTXOValid || status == externalapi.StatusUTXOPendingVerification {
				log.Debugf("Found pending block %s in selected parent chain with status %s", currentHash, status)
				return currentHash, status, nil
			}
			// Continue walking up the selected parent chain
			ghostdagData, err := csm.ghostdagDataStore.Get(csm.databaseContext, stagingArea, currentHash, false)
			if database.IsNotFoundError(err) {
				log.Debugf("GHOSTDAG data not found for %s, walking up", currentHash)
				break
			}
			if err != nil {
				log.Warnf("Failed to get GHOSTDAG data for block %s: %v", currentHash, err)
				break
			}
			nextHash := ghostdagData.SelectedParent()
			if nextHash == nil {
				break
			}
			if nextHash.Equal(csm.genesisHash) {
				// Genesis block should be StatusUTXOValid
				return nextHash, externalapi.StatusUTXOValid, nil
			}
			currentHash = nextHash
		}
	}

	log.Infof("None of the tips were valid or pending, so printing all the statuses")
	for _, tip := range orderedTips {
		status, err := csm.blockStatusStore.Get(csm.databaseContext, stagingArea, tip)
		if err != nil {
			log.Infof("Error happened fetching status: %s", err)
		}
		log.Infof("Status: %s", status)
	}

	return nil, externalapi.StatusInvalid, errors.Errorf(
		"no pending tip: all %d tips are disqualified/invalid", len(orderedTips))
}

// RecomputeVirtual re-picks virtual's parents from the current tips and re-colors virtual from
// scratch, then commits.
//
// Virtual is only ever re-colored as a side effect of a block arriving (AddBlock -> updateVirtual) or
// of an IBD run finishing (resolveVirtual). A node whose DAG has stopped moving therefore keeps
// whatever GHOSTDAG data virtual was last stored with, forever - which is exactly the situation where
// that data is most likely to be the thing that is wrong, and where nothing will ever fix it on its
// own. This gives that repair an explicit trigger.
//
// It deliberately goes through pickVirtualParents rather than reusing virtual's existing parents:
// re-coloring alone would leave a parent set that was chosen under the bad coloring in place, and
// boundedMergeBreakingParents is precisely the filter that needs to run again over the corrected one.
func (csm *consensusStateManager) RecomputeVirtual() error {
	onEnd := logger.LogAndMeasureExecutionTime(log, "csm.RecomputeVirtual")
	defer onEnd()

	readStagingArea := model.NewStagingArea()
	tips, err := csm.resolveCandidateTips(readStagingArea)
	if err != nil {
		return err
	}
	log.Infof("Recomputing virtual from %d tips", len(tips))

	virtualParents, err := csm.pickVirtualParents(readStagingArea, tips)
	if err != nil {
		return err
	}
	log.Infof("Recomputed virtual parents: %d of %d tips selected", len(virtualParents), len(tips))

	updateVirtualStagingArea := model.NewStagingArea()
	_, err = csm.updateVirtualWithParents(updateVirtualStagingArea, virtualParents)
	if err != nil {
		return err
	}

	return staging.CommitAllChanges(csm.databaseContext, updateVirtualStagingArea)
}

func (csm *consensusStateManager) ResolveVirtual(maxBlocksToResolve uint64) (*externalapi.VirtualChangeSet, bool, error) {
	onEnd := logger.LogAndMeasureExecutionTime(log, "csm.ResolveVirtual")
	defer onEnd()

	// We use a read-only staging area for some read-only actions, to avoid
	// confusion with the resolve/updateVirtual staging areas below
	readStagingArea := model.NewStagingArea()

	log.Debugf("Finding virtual selected parent")
	previousVirtualSelectedParent, err := csm.virtualSelectedParent(readStagingArea)
	if err != nil {
		return nil, false, err
	}
	log.Debugf("Previous virtual selected parent %s", previousVirtualSelectedParent)

	// The virtual finality point and pruning point don't change while scanning candidate tips,
	// so compute them once for the whole resolve pass. This avoids repeating the same DB reads
	// and DAG traversals for every tip checked by tipStatusIfUsable.
	virtualFinalityPoint, err := csm.finalityManager.VirtualFinalityPoint(readStagingArea)
	if err != nil {
		return nil, false, err
	}
	pruningPoint, err := csm.pruningStore.PruningPoint(csm.databaseContext, readStagingArea)
	if err != nil {
		return nil, false, err
	}

	log.Debugf("Finding next pending tip")
	candidateTips, needsDAGKnightOrder, err := csm.candidateTipsForResolve(readStagingArea)
	if err != nil {
		return nil, false, err
	}

	var pendingTip *externalapi.DomainHash
	var pendingTipStatus externalapi.BlockStatus
	var sawValidOrPendingTip bool

	// canResolve reports whether ResolveVirtual can act on tip: it is usable (UTXO-valid or pending, and not
	// violating finality). The pending tip is the first usable tip in DAGKnight tip order - a total order on the
	// tips - and the resolve is complete once that tip is UTXO-valid and virtual's selected parent.
	//
	// The pending tip is deliberately not filtered by whether it beats virtual's current selected parent in a
	// pairwise DAGKnight comparison. Pairwise DAGKnight choices are not transitive: three tips can each beat
	// another, and a resolve that moves to whichever tip beats the current selected parent cycles forever.
	// Each round now either makes the first usable tip valid or disqualifies blocks, so the resolve ends.
	canResolve := func(tip *externalapi.DomainHash) (bool, externalapi.BlockStatus, error) {
		status, usable, err := csm.tipStatusIfUsable(readStagingArea, tip, virtualFinalityPoint, pruningPoint)
		if err != nil || !usable {
			return false, status, err
		}
		sawValidOrPendingTip = true
		return true, status, nil
	}

	if !needsDAGKnightOrder {
		for _, tip := range candidateTips {
			ok, status, err := canResolve(tip)
			if err != nil {
				return nil, false, err
			}
			if ok {
				pendingTip, pendingTipStatus = tip, status
				break
			}
		}
	} else {
		// The tips are checked before they are ordered, because the order only matters when more than one tip can be
		// resolved: the walk takes the first of them in DAGKnight order, and with one or none every order gives the
		// same answer. That is the common case, and it skips OrderDAG entirely. With several, the order is built only
		// until the first of them comes up.
		resolvable := make(map[externalapi.DomainHash]externalapi.BlockStatus)
		var onlyResolvable *externalapi.DomainHash
		for _, tip := range candidateTips {
			ok, status, err := canResolve(tip)
			if err != nil {
				return nil, false, err
			}
			if ok {
				resolvable[*tip] = status
				onlyResolvable = tip
			}
		}
		switch len(resolvable) {
		case 0:
		case 1:
			pendingTip, pendingTipStatus = onlyResolvable, resolvable[*onlyResolvable]
		default:
			err = csm.visitTipsInDAGKnightOrder(readStagingArea, candidateTips, func(tip *externalapi.DomainHash) (bool, error) {
				status, ok := resolvable[*tip]
				if ok {
					pendingTip, pendingTipStatus = tip, status
				}
				return ok, nil
			})
			if err != nil {
				return nil, false, err
			}
		}
	}

	if pendingTip == nil {
		if sawValidOrPendingTip {
			return nil, true, nil
		} else {
			pendingTip, pendingTipStatus, err = csm.findPendingTipInHeadersChain(readStagingArea, candidateTips)
			if err != nil {
				return nil, false, err
			}
		}
	}

	if pendingTip == nil {
		log.Warnf("None of the DAG tips are valid, because of %s", pendingTipStatus)
		return nil, false, nil
	}
	log.Debugf("Previous pending tip %s", pendingTip)

	if pendingTipStatus == externalapi.StatusUTXOValid && previousVirtualSelectedParent.Equal(pendingTip) {
		// Check if headers selected tip is beyond the pending tip.
		// If so, there are header-only blocks in the selected chain that need resolution.
		headerSelectedTip, err := csm.headersSelectedTipStore.HeadersSelectedTip(csm.databaseContext, readStagingArea)
		if err != nil {
			log.Warnf("Failed to check headers selected tip for early exit: %v", err)
			// Continue with resolution to be safe
		} else if headerSelectedTip != nil && !headerSelectedTip.Equal(pendingTip) {
			// Headers selected tip is different from pending tip - blocks need resolution
			log.Debugf("Headers selected tip %s differs from pending tip %s, continuing resolution", headerSelectedTip, pendingTip)
		} else {
			// No need to resolve - virtual is already at the headers selected tip
			return nil, true, nil
		}
	}
	log.Debugf("Pending tip was UTXO Valid and they were same, but headers tip differs or resolution needed")

	// Resolve a chunk from the pending chain
	resolveStagingArea := model.NewStagingArea()
	unverifiedBlocks, err := csm.getUnverifiedChainBlocks(resolveStagingArea, pendingTip)
	if err != nil {
		return nil, false, err
	}

	// Initially set the resolve processing point to the pending tip
	processingPoint := pendingTip
	log.Debugf("Processing point %s", processingPoint)

	// Too many blocks to verify, so we only process a chunk and return
	if maxBlocksToResolve != 0 && uint64(len(unverifiedBlocks)) > maxBlocksToResolve {
		processingPointIndex := uint64(len(unverifiedBlocks)) - maxBlocksToResolve
		processingPoint = unverifiedBlocks[processingPointIndex]
		isNewVirtualSelectedParent, err := csm.isNewSelectedTip(readStagingArea, processingPoint, previousVirtualSelectedParent)
		if err != nil {
			return nil, false, err
		}

		// We must find a processing point which wins previous virtual selected parent
		// even if we process more than `maxBlocksToResolve` for that.
		// Otherwise, internal UTXO diff logic gets all messed up
		for !isNewVirtualSelectedParent {
			if processingPointIndex == 0 {
				// No block of the pending chain wins the previous selected parent pairwise, though the pending tip
				// comes first in DAGKnight tip order (pairwise DAGKnight choices need not agree with the order).
				// Resolve the whole unverified chain in one step rather than keep virtual off the chain the order
				// prefers.
				log.Debugf("No block of the pending chain of %s wins previous selected parent %s pairwise. "+
					"Processing the entire unverified chain.", pendingTip, previousVirtualSelectedParent)
				processingPoint = pendingTip
				break
			}
			processingPointIndex--
			processingPoint = unverifiedBlocks[processingPointIndex]
			isNewVirtualSelectedParent, err = csm.isNewSelectedTip(readStagingArea, processingPoint, previousVirtualSelectedParent)
			if err != nil {
				return nil, false, err
			}
		}
		log.Debugf("Has more than %d blocks to resolve. Setting the resolve processing point to %s", maxBlocksToResolve, processingPoint)
	}

	// Keep the whole resolve chunk in a single staging area so late-IBD resolution
	// avoids repeated database commits for every intermediate block. This preserves
	// the same UTXO diff and status semantics while reducing I/O overhead.
	processingPointStatus, reversalData, err := csm.ResolveBlockStatus(
		resolveStagingArea, processingPoint, false)
	if err != nil {
		return nil, false, err
	}

	err = staging.CommitAllChanges(csm.databaseContext, resolveStagingArea)
	if err != nil {
		return nil, false, err
	}

	if processingPointStatus == externalapi.StatusUTXOValid && reversalData != nil {
		err = csm.ReverseUTXODiffs(processingPoint, reversalData)
		if err != nil {
			return nil, false, err
		}
	}

	isActualTip := processingPoint.Equal(pendingTip)
	isCompletelyResolved := isActualTip && processingPointStatus == externalapi.StatusUTXOValid

	updateVirtualStagingArea := model.NewStagingArea()

	virtualParents := []*externalapi.DomainHash{processingPoint}
	// If `isCompletelyResolved`, set virtual correctly with all tips which have less blue work than pending
	if isCompletelyResolved {
		candidateTips, err := csm.resolveCandidateTips(readStagingArea)
		if err != nil {
			return nil, false, err
		}
		// Store the candidate tips, so the tips no longer hold a disqualified tip that hides the valid blocks below it:
		// the consensus-level ResolveVirtual checks the stored tips for a usable one once resolving is done, and with a
		// disqualified tip on top of the only chain there would be none.
		storedTips, err := csm.consensusStateStore.Tips(readStagingArea, csm.databaseContext)
		if err != nil {
			return nil, false, err
		}
		if !sameParentSet(storedTips, candidateTips) {
			csm.consensusStateStore.StageTips(updateVirtualStagingArea, candidateTips)
		}
		// The pending tip is the first usable tip in DAGKnight order, so no usable tip outranks it.
		// pickVirtualParentsWithSelectedParent keeps it virtual's selected parent: it drops any parent DAGKnight
		// would choose over it.
		log.Debugf("Picking virtual parents from candidate tips len: %d", len(candidateTips))

		virtualParents, err = csm.pickVirtualParentsWithSelectedParent(readStagingArea, pendingTip, candidateTips)
		if err != nil {
			return nil, false, err
		}
		log.Debugf("Picked virtual parents: %s", virtualParents)
	}
	virtualUTXODiff, err := csm.updateVirtualWithParents(updateVirtualStagingArea, virtualParents)
	if err != nil {
		return nil, false, err
	}

	err = staging.CommitAllChanges(csm.databaseContext, updateVirtualStagingArea)
	if err != nil {
		return nil, false, err
	}

	selectedParentChainChanges, err := csm.dagTraversalManager.
		CalculateChainPath(updateVirtualStagingArea, previousVirtualSelectedParent, processingPoint)
	if err != nil {
		return nil, false, err
	}

	virtualParentsOutcome, err := csm.dagTopologyManager.Parents(updateVirtualStagingArea, model.VirtualBlockHash)
	if err != nil {
		return nil, false, err
	}

	// Add other stores if needed

	return &externalapi.VirtualChangeSet{
		VirtualSelectedParentChainChanges: selectedParentChainChanges,
		VirtualUTXODiff:                   virtualUTXODiff,
		VirtualParents:                    virtualParentsOutcome,
	}, isCompletelyResolved, nil
}
