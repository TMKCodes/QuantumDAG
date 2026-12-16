package dagtraversalmanager

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database"
)

// DAABlockWindow returns highHash's DAA window, which is served to IBD peers as trusted data.
func (dtm *dagTraversalManager) DAABlockWindow(stagingArea *model.StagingArea, highHash *externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	windowSize := dtm.difficultyAdjustmentWindowSize

	// QDAG-204: serve the SAME window difficulty is computed from, trusted part included.
	//
	// This was deliberately left truncated by the first QDAG-204 change, and that turned out to be the
	// half that mattered on a real network. Serving a truncated window made the fix work for exactly
	// one hop: a node syncing from a genesis-synced peer got a full window, but a node syncing from a
	// headers-proof peer got that peer's truncated one, and computed genesis difficulty regardless of
	// how correctly it read what it was given. Most peers on a live network were themselves
	// headers-proof synced, so the truncation propagated hop to hop.
	//
	// Serving the full window is only safe together with consensus.trustedWindowGHOSTDAGData, which
	// finds each trusted-window block by hash. Without it, the served list's indices no longer line
	// up with the stored window's, and serving returns another block's GHOSTDAG data or runs off the
	// end - the failure that sank the original patch.
	windowHeapSlice, err := dtm.BlockWindowHeapSlice(stagingArea, highHash, windowSize, true)
	if err != nil {
		return nil, err
	}
	window := make([]*externalapi.DomainHash, len(windowHeapSlice))
	for i, pair := range windowHeapSlice {
		window[i] = pair.Hash
	}
	return window, nil
}

// BlockWindowHeapSlice returns the cached or computed heap slice for the given block window: the
// windowSize blocks of highHash's past with the highest DAA score, ties to the larger hash.
//
// The DAA window used to be the blocks with the most blue work. Blue work follows the colouring and,
// with DAGKnight choosing chain parents by rank, is not monotone across DAG edges. DAA score is the
// block count of a block's past: colour-free, strictly monotone along every edge, and low for a block
// that was withheld and merged late, which therefore stays out of the window as it did under blue
// work. Built from the selected parent's window, it is that window plus the selected parent and the
// merge set, trimmed back to windowSize. The returned slice must be treated as read-only by callers.
func (dtm *dagTraversalManager) BlockWindowHeapSlice(stagingArea *model.StagingArea, highHash *externalapi.DomainHash,
	windowSize int, includeTrustedWindow bool,
) ([]*externalapi.BlockGHOSTDAGDataHashPair, error) {
	// Fast path: if the heap slice is already cached in the staging-area-aware
	// store, return it directly without cloning or extracting a hash-only view.
	cachedSlice, err := dtm.windowHeapSliceStore.Get(stagingArea, highHash, windowSize, includeTrustedWindow)
	if err == nil {
		return cachedSlice, nil
	}
	if !database.IsNotFoundError(err) {
		return nil, err
	}

	// Slow path: full computation (cache miss)
	windowHeap, err := dtm.calculateBlockWindowHeap(stagingArea, highHash, windowSize, includeTrustedWindow)
	if err != nil {
		return nil, err
	}

	if !highHash.Equal(model.VirtualBlockHash) {
		dtm.windowHeapSliceStore.Stage(stagingArea, highHash, windowSize, includeTrustedWindow, windowHeap.impl.slice)
	}

	return windowHeap.impl.slice, nil
}

// BlockWindow returns a blockWindow of the given size that contains the blocks of highHash's past
// with the highest DAA score (ties to the larger hash), the sorting is unspecified.
// If the number of blocks in the past of startingNode is less then windowSize,
func (dtm *dagTraversalManager) BlockWindow(stagingArea *model.StagingArea, highHash *externalapi.DomainHash,
	windowSize int,
) ([]*externalapi.DomainHash, error) {
	// includeTrustedWindow is false here on purpose. BlockWindow's remaining callers must not walk
	// into a pruned block's trusted window:
	//   - pastMedianTimeManager, which feeds validateMedianTime - a check that IS enabled, unlike the
	//     difficulty one, so widening its window would change which blocks this node accepts.
	//   - pruningManager.blocksToKeep. It decides which blocks' bodies, multisets and UTXO diffs
	//     survive pruning. It does not need to retain the trusted-window blocks: pruning never
	//     deletes headers or GHOSTDAG data (see pruningManager.deleteBlock) and the trusted-window
	//     store has no delete at all, so everything serving reads for those blocks survives anyway.
	//
	// The difficulty window and the served window (DAABlockWindow) both ask for the trusted window
	// directly - they must be the same window, or a node serves one thing and computes from another.
	windowHeapSlice, err := dtm.BlockWindowHeapSlice(stagingArea, highHash, windowSize, false)
	if err != nil {
		return nil, err
	}

	window := make([]*externalapi.DomainHash, len(windowHeapSlice))
	for i, b := range windowHeapSlice {
		window[i] = b.Hash
	}

	return window, nil
}

func (dtm *dagTraversalManager) calculateBlockWindowHeap(stagingArea *model.StagingArea,
	highHash *externalapi.DomainHash, windowSize int, includeTrustedWindow bool,
) (*sizedUpBlockHeap, error) {
	if highHash.Equal(dtm.genesisHash) {
		return dtm.newSizedUpHeap(stagingArea, windowSize), nil
	}
	if windowSize == 0 {
		return dtm.newSizedUpHeap(stagingArea, windowSize), nil
	}

	current := highHash
	currentGHOSTDAGData, err := dtm.ghostdagDataStore.Get(dtm.databaseContext, stagingArea, highHash, false)
	if database.IsNotFoundError(err) {
		log.Infof("calculateBlockWindowHeap failed to retrieve with %s\n", highHash)
		return nil, err
	}
	if err != nil {
		return nil, err
	}

	// If the block has a trusted DAA window attached, we just take it as is and don't use cache of selected parent to
	// build the window. This is because tryPushMergeSet might not be able to find all the GHOSTDAG data that is
	// associated with the block merge set.
	_, err = dtm.daaWindowStore.DAAWindowBlock(dtm.databaseContext, stagingArea, current, 0)
	isNonTrustedBlock := database.IsNotFoundError(err)
	if !isNonTrustedBlock && err != nil {
		return nil, err
	}

	if isNonTrustedBlock && currentGHOSTDAGData.SelectedParent() != nil {
		windowHeap, ok, err := dtm.windowHeapFromCachedSelectedParent(stagingArea, currentGHOSTDAGData, windowSize, includeTrustedWindow)
		if err != nil {
			return nil, err
		}
		if ok {
			return windowHeap, nil
		}

		windowHeap, ok, err = dtm.windowHeapThroughSelectedParent(stagingArea, currentGHOSTDAGData, windowSize, includeTrustedWindow)
		if err != nil {
			return nil, err
		}
		if ok {
			return windowHeap, nil
		}
	}

	windowHeap := dtm.newSizedUpHeap(stagingArea, windowSize)
	// Walk down the chain until you finish or find a trusted block and then take complete the rest
	// of the window with the trusted window.
	for {
		selectedParent := currentGHOSTDAGData.SelectedParent()
		if selectedParent.Equal(nil) {
			break
		}
		if selectedParent.Equal(dtm.genesisHash) {
			break
		}

		// QDAG-204. The virtual-genesis marker is what a pruned selected parent is replaced with by
		// validateAndInsertBlockWithTrustedData, so the pruning point is precisely the block whose
		// selected parent is this marker AND whose window exists only as trusted data.
		//
		// Breaking here - before the daaWindowStore lookup below - means the walk stops one
		// statement before the data it came for, and the pruning point's window comes back empty.
		// BlockWindowHeapSlice then caches that, every child builds from its selected parent's
		// cached slice, and a freshly synced node mines at genesis difficulty until a full window of
		// new blocks accumulates.
		//
		// The difficulty window and the served window (DAABlockWindow) walk through into the trusted
		// window; BlockWindow's remaining callers stop here. Serving the trusted window is only safe
		// because consensus.trustedWindowGHOSTDAGData finds each of its blocks by hash, in the window
		// of the same anchor this walk takes it from - see that function for why reading by index was
		// what sank the original fix.
		if !includeTrustedWindow && selectedParent.Equal(model.VirtualGenesisBlockHash) {
			break
		}

		_, err := dtm.daaWindowStore.DAAWindowBlock(dtm.databaseContext, stagingArea, current, 0)
		currentIsNonTrustedBlock := database.IsNotFoundError(err)
		if !currentIsNonTrustedBlock && err != nil {
			return nil, err
		}

		if !currentIsNonTrustedBlock {
			for i := uint64(0); ; i++ {
				daaBlock, err := dtm.daaWindowStore.DAAWindowBlock(dtm.databaseContext, stagingArea, current, i)
				if database.IsNotFoundError(err) {
					break
				}
				if err != nil {
					return nil, err
				}

				_, err = windowHeap.tryPushWithGHOSTDAGData(daaBlock.Hash, daaBlock.GHOSTDAGData)
				if err != nil {
					return nil, err
				}

				// Right now we go over all of the window of `current` and filter blocks on the fly.
				// We can optimize it if we make sure that daaWindowStore stores sorted windows, and
				// then return from this function once one block was not added to the heap.
			}
			break
		}

		// The guard the break above used to provide, kept where it is still needed: the marker is
		// not a real block, so looking up its GHOSTDAG data would fail. Reached only when
		// includeTrustedWindow is set and this block carried no trusted window after all.
		if selectedParent.Equal(model.VirtualGenesisBlockHash) {
			break
		}

		selectedParentGHOSTDAGData, err := dtm.ghostdagDataStore.Get(
			dtm.databaseContext, stagingArea, selectedParent, false)
		if err != nil {
			return nil, err
		}

		done, err := dtm.tryPushMergeSet(windowHeap, currentGHOSTDAGData, selectedParentGHOSTDAGData)
		if err != nil {
			return nil, err
		}
		if done {
			break
		}

		current = selectedParent
		currentGHOSTDAGData = selectedParentGHOSTDAGData
	}

	return windowHeap, nil
}

// windowHeapFromCachedSelectedParent builds the window of the block with ghostdagData from its selected
// parent's cached window slice and its merge set, when that slice is cached. The block's past is its
// selected parent's past and its merge set, so its window - the top of its past by DAA score - is the top
// of the selected parent's window and its merge set.
func (dtm *dagTraversalManager) windowHeapFromCachedSelectedParent(stagingArea *model.StagingArea,
	ghostdagData *externalapi.BlockGHOSTDAGData, windowSize int, includeTrustedWindow bool,
) (*sizedUpBlockHeap, bool, error) {
	selectedParent := ghostdagData.SelectedParent()
	windowHeapSlice, err := dtm.windowHeapSliceStore.Get(stagingArea, selectedParent, windowSize, includeTrustedWindow)
	if database.IsNotFoundError(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}

	windowHeap := dtm.newSizedUpHeapFromSlice(stagingArea, windowHeapSlice)
	if !selectedParent.Equal(dtm.genesisHash) {
		selectedParentGHOSTDAGData, err := dtm.ghostdagDataStore.Get(dtm.databaseContext, stagingArea, selectedParent, false)
		if err != nil {
			return nil, false, err
		}

		_, err = dtm.tryPushMergeSet(windowHeap, ghostdagData, selectedParentGHOSTDAGData)
		if err != nil {
			return nil, false, err
		}
	}
	return windowHeap, true, nil
}

// windowHeapThroughSelectedParent handles a selected parent whose window slice is not cached but whose own
// selected parent's is: it builds the selected parent's window from that one, stages it, and extends it
// with the block's merge set. Without it such a block's window was rebuilt by walking down the selected
// chain until the window filled - thousands of blocks at 10 blocks per second. During IBD that was every
// body: the headers synced before the bodies churn the slice cache, and virtual's own window is never
// cached, so each new virtual found its selected parent uncached and walked. With it, each step caches the
// slice the next one extends.
func (dtm *dagTraversalManager) windowHeapThroughSelectedParent(stagingArea *model.StagingArea,
	ghostdagData *externalapi.BlockGHOSTDAGData, windowSize int, includeTrustedWindow bool,
) (*sizedUpBlockHeap, bool, error) {
	selectedParent := ghostdagData.SelectedParent()
	if selectedParent.Equal(dtm.genesisHash) || selectedParent.Equal(model.VirtualGenesisBlockHash) {
		return nil, false, nil
	}

	// A selected parent with a trusted window of its own has that window instead of the derived one.
	_, err := dtm.daaWindowStore.DAAWindowBlock(dtm.databaseContext, stagingArea, selectedParent, 0)
	if err == nil {
		return nil, false, nil
	}
	if !database.IsNotFoundError(err) {
		return nil, false, err
	}

	selectedParentGHOSTDAGData, err := dtm.ghostdagDataStore.Get(dtm.databaseContext, stagingArea, selectedParent, false)
	if err != nil {
		return nil, false, err
	}
	if selectedParentGHOSTDAGData.SelectedParent() == nil {
		return nil, false, nil
	}
	selectedParentWindowHeap, ok, err := dtm.windowHeapFromCachedSelectedParent(
		stagingArea, selectedParentGHOSTDAGData, windowSize, includeTrustedWindow)
	if err != nil || !ok {
		return nil, false, err
	}
	dtm.windowHeapSliceStore.Stage(stagingArea, selectedParent, windowSize, includeTrustedWindow, selectedParentWindowHeap.impl.slice)

	windowHeap := dtm.newSizedUpHeapFromSlice(stagingArea, selectedParentWindowHeap.impl.slice)
	_, err = dtm.tryPushMergeSet(windowHeap, ghostdagData, selectedParentGHOSTDAGData)
	if err != nil {
		return nil, false, err
	}
	return windowHeap, true, nil
}

func (dtm *dagTraversalManager) tryPushMergeSet(windowHeap *sizedUpBlockHeap, currentGHOSTDAGData, selectedParentGHOSTDAGData *externalapi.BlockGHOSTDAGData) (bool, error) {
	added, err := windowHeap.tryPushWithGHOSTDAGData(currentGHOSTDAGData.SelectedParent(), selectedParentGHOSTDAGData)
	if err != nil {
		return false, err
	}

	// Now we go over the merge set, every member of it. The merge set is in DAGKnight's hash-based
	// topological order, not in DAA score order, so a member that misses the window says nothing
	// about the ones after it. It must be tried even when the selected parent did not make the
	// window: DAGKnight chooses the selected parent by rank, not by DAA score, so a merge-set
	// member can outrank both the selected parent and the window's current minimum, and skipping
	// it would compute the difficulty from the wrong window (QDAG-007).
	// Skip the SP in the blue merge set because we already tried adding it above.
	for _, mergeSetBlue := range currentGHOSTDAGData.MergeSetBlues()[1:] {
		_, err := windowHeap.tryPush(mergeSetBlue)
		if err != nil {
			return false, err
		}
	}

	for _, mergeSetRed := range currentGHOSTDAGData.MergeSetReds() {
		_, err := windowHeap.tryPush(mergeSetRed)
		if err != nil {
			return false, err
		}
	}

	// If the window is full and the selected parent ranks below its minimum, the walk is done: DAA
	// score grows strictly along every DAG edge, so every block in the selected parent's past - the
	// rest of the walk - has a lower DAA score still and cannot enter the window either.
	return !added, nil
}

// HasTrustedDAAWindow returns whether blockHash has a DAA window of its own in the trusted data store,
// which calculateBlockWindowHeap then uses instead of deriving the window from the block's merge set.
func (dtm *dagTraversalManager) HasTrustedDAAWindow(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash) (bool, error) {
	_, err := dtm.daaWindowStore.DAAWindowBlock(dtm.databaseContext, stagingArea, blockHash, 0)
	if database.IsNotFoundError(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
