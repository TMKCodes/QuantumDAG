package ghostdagmanager

import (
	"math"
	"math/big"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/util/difficulty"
	"github.com/pkg/errors"
)

type blockGHOSTDAGData struct {
	blueScore          uint64
	blueWork           *big.Int
	dynamicK           externalapi.KType
	selectedParent     *externalapi.DomainHash
	mergeSetBlues      []*externalapi.DomainHash
	mergeSetReds       []*externalapi.DomainHash
	bluesAnticoneSizes map[externalapi.DomainHash]externalapi.KType
}

func (bg *blockGHOSTDAGData) toModel() *externalapi.BlockGHOSTDAGData {
	ghostdagData := externalapi.NewBlockGHOSTDAGData(bg.blueScore, bg.blueWork, bg.selectedParent, bg.mergeSetBlues, bg.mergeSetReds, bg.bluesAnticoneSizes, bg.dynamicK)
	return ghostdagData
}

// GHOSTDAG computes a block's BlockGHOSTDAGData from its parents under DAGKnight, the successor to
// GHOSTDAG:
//
//   - DAGKnight picks the selected parent: the chain parent Algorithm 2 selects among the block's
//     parents (dagKnightChainParent), the lowest rank with the paper's tie-breaking. Blue work plays no
//     part, unless the conflict is too deep for the rank window (deepConflictChainParent). The rank
//     that decided it is stored in the DynamicK field.
//   - The merge set (past(block) \ past[selected parent]) is visited in DAGKnight's hash-based
//     bottom-up topological order (Algorithm 2 line 15).
//   - It is colored blue/red with k = the block's own rank (the configured K only when the rank
//     saturated): a candidate is blue iff the merge set holds fewer than k+1 blues, its blue anticone
//     has at most k blocks, and no blue in that anticone already has k or more blues in its own. The
//     blue set and anticone sizes inherited down the selected chain were accepted under the ancestors'
//     own k, so the result is not a k-cluster for any single k; a blue whose anticone already exceeds
//     this block's k simply makes the candidate red. The DAGKnight paper defines no stored per-block
//     colouring (its K-Colouring recolors a whole past with one k, which QDAG does only inside the rank
//     window); this is GHOSTDAG's colouring (https://eprint.iacr.org/2018/104.pdf) driven by the rank.
//   - Blue score and blue work follow from the colouring. Neither decides parent selection, the DAA,
//     finality, merge depth or pruning, which measure in DAA score. Blue work is the deep-conflict
//     measure (deepConflictChainParent, pruning-proof comparison, headers-proof IBD trigger), and
//     the colouring decides which merged reds bounded merge depth must see kosherized.
//
// The blue anticone sizes are tracked incrementally: BluesAnticoneSizes holds, per block, the sizes it
// changed, and the size of a blue in a block's view is the first entry found walking down its chain.
func (gm *ghostdagManager) GHOSTDAG(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash) error {
	newBlockData := &blockGHOSTDAGData{
		blueWork:           new(big.Int),
		mergeSetBlues:      make([]*externalapi.DomainHash, 0),
		mergeSetReds:       make([]*externalapi.DomainHash, 0),
		bluesAnticoneSizes: make(map[externalapi.DomainHash]externalapi.KType),
	}

	blockParents, err := gm.dagTopologyManager.Parents(stagingArea, blockHash)
	if err != nil {
		return err
	}

	isGenesis := len(blockParents) == 0
	var selectedParent *externalapi.DomainHash
	var rank int
	if !isGenesis {
		selectedParent, rank, err = gm.dagKnightChainParent(stagingArea, blockParents)
		if err != nil {
			return err
		}
		if selectedParent == nil {
			return errors.Errorf("dagKnightChainParent returned nil")
		}
		// The DAGKnight rank of the conflict between the parents, 0 if they did not conflict. Algorithm 5
		// reads it back as rank_G(C) (see rank in dagknight.go), only to compare it with a k that never
		// exceeds the rank window, so saturating at KType's maximum changes no comparison.
		newBlockData.dynamicK = externalapi.KType(min(rank, math.MaxUint8))
	}
	// The block is colored with the rank that chose its chain parent. A saturated rank means the conflict
	// did not fit the rank window and its rank is unknown; the configured K stands in for it.
	k := gm.k
	if !isGenesis && rank < int(math.MaxUint8) {
		k = externalapi.KType(rank)
	}

	if !isGenesis {
		newBlockData.selectedParent = selectedParent
		newBlockData.mergeSetBlues = append(newBlockData.mergeSetBlues, selectedParent)
		newBlockData.bluesAnticoneSizes[*selectedParent] = 0
	}

	mergeSetWithoutSelectedParent, err := gm.mergeSetWithoutSelectedParent(
		stagingArea, newBlockData.selectedParent, blockParents, k)
	if err != nil {
		return err
	}

	for _, blueCandidate := range mergeSetWithoutSelectedParent {
		isBlue, candidateAnticoneSize, candidateBluesAnticoneSizes, err := gm.checkBlueCandidate(
			stagingArea, newBlockData.toModel(), blueCandidate, k)
		if err != nil {
			return err
		}

		if isBlue {
			// No k-cluster violation found, we can now set the candidate block as blue
			newBlockData.mergeSetBlues = append(newBlockData.mergeSetBlues, blueCandidate)
			newBlockData.bluesAnticoneSizes[*blueCandidate] = candidateAnticoneSize
			for blue, blueAnticoneSize := range candidateBluesAnticoneSizes {
				newBlockData.bluesAnticoneSizes[blue] = blueAnticoneSize + 1
			}
		} else {
			newBlockData.mergeSetReds = append(newBlockData.mergeSetReds, blueCandidate)
		}
	}
	// log.Debugf("Mergeset blues %d, reds %d", len(newBlockData.mergeSetBlues), len(newBlockData.mergeSetReds))

	if !isGenesis {
		selectedParentGHOSTDAGData, err := gm.ghostdagDataStore.Get(gm.databaseContext, stagingArea, newBlockData.selectedParent, false)
		if database.IsNotFoundError(err) {
			log.Debugf("GHOSTDAG failed to retrieve with %s\n", newBlockData.selectedParent)
			return err
		}
		if err != nil {
			return err
		}
		newBlockData.blueScore = selectedParentGHOSTDAGData.BlueScore() + uint64(len(newBlockData.mergeSetBlues))
		// We inherit the bluework from the selected parent
		newBlockData.blueWork.Set(selectedParentGHOSTDAGData.BlueWork())
		// Then we add up all the *work*(not blueWork) that all of newBlock merge set blues and selected parent did
		for _, blue := range newBlockData.mergeSetBlues {
			// We don't count the work of the virtual genesis
			if blue.Equal(model.VirtualGenesisBlockHash) {
				continue
			}

			header, err := gm.headerStore.BlockHeader(gm.databaseContext, stagingArea, blue)
			if err != nil {
				return err
			}
			newBlockData.blueWork.Add(newBlockData.blueWork, difficulty.CalcWork(header.Bits()))
		}
	} else {
		// Genesis's blue score is defined to be 0.
		newBlockData.blueScore = 0
		newBlockData.blueWork.SetUint64(0)
	}

	gm.ghostdagDataStore.Stage(stagingArea, blockHash, newBlockData.toModel(), false)

	return nil
}

type chainBlockData struct {
	hash      *externalapi.DomainHash
	blockData *externalapi.BlockGHOSTDAGData
}

func (gm *ghostdagManager) checkBlueCandidate(stagingArea *model.StagingArea, newBlockData *externalapi.BlockGHOSTDAGData,
	blueCandidate *externalapi.DomainHash, k externalapi.KType) (isBlue bool, candidateAnticoneSize externalapi.KType,
	candidateBluesAnticoneSizes map[externalapi.DomainHash]externalapi.KType, err error,
) {
	// The maximum length of node.blues can be K+1 because
	// it contains the selected parent.
	if externalapi.KType(len(newBlockData.MergeSetBlues())) == k+1 {
		return false, 0, nil, nil
	}

	candidateBluesAnticoneSizes = make(map[externalapi.DomainHash]externalapi.KType, k)

	// Iterate over all blocks in the blue set of newNode that are not in the past
	// of blueCandidate, and check for each one of them if blueCandidate potentially
	// enlarges their blue anticone to be over K, or that they enlarge the blue anticone
	// of blueCandidate to be over K.
	//
	// The walk starts at the new block itself (hash nil), not at its selected parent. The new block's
	// own merge set blues - its selected parent and every candidate already accepted - are blues in
	// the candidate's anticone like any other, and they are exactly the ones that compete with it most
	// directly. Starting one chain block lower skipped all of them, so a candidate never counted the
	// selected parent or its fellow merge set blues, and the stored sizes never grew for them either:
	// the k-cluster bound only held against blues merged by OLDER chain blocks.
	blueCandidateCheckStart := time.Now()
	chainBlock := chainBlockData{
		blockData: newBlockData,
	}
	for {
		isBlue, isRed, err := gm.checkBlueCandidateWithChainBlock(stagingArea, newBlockData, chainBlock, blueCandidate,
			candidateBluesAnticoneSizes, &candidateAnticoneSize, k)
		if err != nil {
			return false, 0, nil, err
		}

		if isBlue {
			break
		}

		if isRed {
			return false, 0, nil, nil
		}

		selectedParentGHOSTDAGData, err := gm.ghostdagDataStore.Get(gm.databaseContext, stagingArea, chainBlock.blockData.SelectedParent(), false)
		if err != nil {
			return false, 0, nil, err
		}

		chainBlock = chainBlockData{hash: chainBlock.blockData.SelectedParent(),
			blockData: selectedParentGHOSTDAGData,
		}
	}
	log.Debugf("CheckBlueCandidate took %v", time.Since(blueCandidateCheckStart))

	return true, candidateAnticoneSize, candidateBluesAnticoneSizes, nil
}

func (gm *ghostdagManager) checkBlueCandidateWithChainBlock(stagingArea *model.StagingArea,
	newBlockData *externalapi.BlockGHOSTDAGData, chainBlock chainBlockData, blueCandidate *externalapi.DomainHash,
	candidateBluesAnticoneSizes map[externalapi.DomainHash]externalapi.KType,
	candidateAnticoneSize *externalapi.KType, k externalapi.KType,
) (isBlue, isRed bool, err error) {
	// If blueCandidate is in the future of chainBlock, it means
	// that all remaining blues are in the past of chainBlock and thus
	// in the past of blueCandidate. In this case we know for sure that
	// the anticone of blueCandidate will not exceed K, and we can mark
	// it as blue.
	//
	// The new block is always in the future of blueCandidate, so there's
	// no point in checking it.

	// We check if chainBlock is not the new block by checking if it has a hash.
	if chainBlock.hash != nil {
		isAncestorOfTimer := time.Now()
		isAncestorOfBlueCandidate, err := gm.dagTopologyManager.IsAncestorOf(stagingArea, chainBlock.hash, blueCandidate)
		log.Debugf("IsAncestorOf took %v", time.Since(isAncestorOfTimer))
		if err != nil {
			return false, false, err
		}
		if isAncestorOfBlueCandidate {
			return true, false, nil
		}
	}
	log.Debugf("Len %d of MergeSetBlues", len(chainBlock.blockData.MergeSetBlues()))
	for _, block := range chainBlock.blockData.MergeSetBlues() {
		// Skip blocks that exist in the past of blueCandidate.
		isAncestorOfTimer := time.Now()
		isAncestorOfBlueCandidate, err := gm.dagTopologyManager.IsAncestorOf(stagingArea, block, blueCandidate)
		log.Debugf("IsAncestorOf in MergeSetBlues loop took %v, with result %t", time.Since(isAncestorOfTimer), isAncestorOfBlueCandidate)
		if err != nil {
			return false, false, err
		}

		if isAncestorOfBlueCandidate {
			continue
		}

		// The size must be read from the new block's worldview, not chainBlock's. chainBlock recorded the
		// size as it was when chainBlock was colored; every blue merged since - by the chain blocks
		// between chainBlock and the new block, and by the new block so far - may have grown it, and
		// newBlockData's walk down the chain picks up the latest value. (A chain block's selected parent
		// in particular is stored with size 0 in that chain block and nowhere else above it unless a
		// later block grew it, so the stale read always saw 0 for it.)
		blueAnticoneSize := time.Now()
		candidateBluesAnticoneSizes[*block], err = gm.blueAnticoneSize(stagingArea, block, newBlockData)
		log.Debugf("blueAnticoneSize in MergeSetBlues loop took %v, with result %d", time.Since(blueAnticoneSize), candidateBluesAnticoneSizes[*block])
		if err != nil {
			return false, false, err
		}
		*candidateAnticoneSize++

		if *candidateAnticoneSize > k {
			// k-cluster violation: The candidate's blue anticone exceeded k
			return false, true, nil
		}

		// A block in the candidate's blue anticone already has k or more blues in its own anticone, so
		// accepting the candidate would push it past this block's k: the candidate is red.
		//
		// "or more" is not a sanity failure. Each block is colored with its own k, the DAGKnight rank
		// of its parents' conflict, while the blue set and the anticone sizes it inherits down its
		// selected chain were accepted under its ancestors' k, which may have been larger. Under a
		// single fixed K a size above K could not occur, and this returned an error that aborted
		// GHOSTDAG for a valid block.
		if candidateBluesAnticoneSizes[*block] >= k {
			return false, true, nil
		}
	}

	return false, false, nil
}

// blueAnticoneSize returns the blue anticone size of 'block' from the worldview of 'context'.
// Expects 'block' to be in the blue set of 'context'.
//
// It walks context's selected-parent chain to the first chain block that records a size for block.
// checkBlueCandidateWithChainBlock only asks about a merge set blue of a chain block it has already
// reached, and GHOSTDAG records a size for every merge set blue it accepts, so the walk always ends
// at that chain block at the latest. Not finding the size is therefore an error, as in kaspad. It used
// to give up after 4*byte(k) steps (byte arithmetic, so the bound wrapped for k >= 64) or at genesis
// and answer 0, which silently understated the size and let the k-cluster bound be exceeded.
func (gm *ghostdagManager) blueAnticoneSize(stagingArea *model.StagingArea,
	block *externalapi.DomainHash, context *externalapi.BlockGHOSTDAGData) (externalapi.KType, error) {

	for current := context; current != nil; {
		if blueAnticoneSize, ok := current.BluesAnticoneSizes()[*block]; ok {
			return blueAnticoneSize, nil
		}
		selectedParent := current.SelectedParent()
		if selectedParent == nil || selectedParent.Equal(model.VirtualGenesisBlockHash) {
			break
		}

		var err error
		current, err = gm.ghostdagDataStore.Get(gm.databaseContext, stagingArea, selectedParent, false)
		if err != nil {
			return 0, err
		}
	}
	return 0, errors.Errorf("block %s is not in blue set of the given context", block)
}
