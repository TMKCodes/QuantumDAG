package ghostdagmanager

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/pkg/errors"
)

// ChooseSelectedParent returns the block DAGKnight selects as chain tip among blockHashes: the chain
// parent a block with exactly these parents would get (dagKnightChainParent). Every fork choice in the
// node - virtual's selected parent, the headers selected tip, a new tip replacing the selected one, the
// pruning proof's selected tip per level - goes through here, so it agrees with the selected parents
// GHOSTDAG stores. A block that is an ancestor of another of blockHashes is never chosen.
func (gm *ghostdagManager) ChooseSelectedParent(stagingArea *model.StagingArea, blockHashes ...*externalapi.DomainHash) (*externalapi.DomainHash, error) {
	if len(blockHashes) == 0 {
		return nil, errors.Errorf("no block hashes provided")
	}
	for _, blockHash := range blockHashes {
		if blockHash == nil {
			return nil, errors.Errorf("blockHash in blockHashes is nil")
		}
	}
	selected, _, err := gm.dagKnightChainParent(stagingArea, blockHashes)
	if err != nil {
		return nil, err
	}
	return selected, nil
}

// Less orders blocks by blue work, then hash. It is GHOSTDAG's order, used to pick the blocks of the
// DAA window by blue work. It is NOT a topological order: with DAGKnight choosing chain parents, a
// block can have less blue work than one of its parents.
func (gm *ghostdagManager) Less(blockHashA *externalapi.DomainHash, ghostdagDataA *externalapi.BlockGHOSTDAGData,
	blockHashB *externalapi.DomainHash, ghostdagDataB *externalapi.BlockGHOSTDAGData,
) bool {
	switch ghostdagDataA.BlueWork().Cmp(ghostdagDataB.BlueWork()) {
	case -1:
		return true
	case 1:
		return false
	case 0:
		return blockHashA.Less(blockHashB)
	default:
		panic("big.Int.Cmp is defined to always return -1/1/0 and nothing else")
	}
}

func (gm *ghostdagManager) LessByBlueScore(blockHashA *externalapi.DomainHash, ghostdagDataA *externalapi.BlockGHOSTDAGData,
	blockHashB *externalapi.DomainHash, ghostdagDataB *externalapi.BlockGHOSTDAGData,
) bool {
	return ghostdagDataA.BlueScore() < ghostdagDataB.BlueScore()
}
