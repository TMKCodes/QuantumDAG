// Package daascore reads a block's DAA score, the depth measure finality, merge depth and pruning use.
package daascore

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// Of returns blockHash's DAA score: the block count of its past (see difficultymanager's
// calculateDaaScoreAndAddedBlocks). It is colour-free and grows strictly along every DAG edge, which is why
// it replaced blue score as the depth measure: blue score counts only the blues of the colouring DAGKnight's
// rank produces, and DAGKnight, not blue score, decides the chain.
//
// Virtual is recolored (GHOSTDAG) before its DAA data is staged - boundedMergeBreakingParents asks for
// virtual's merge depth root right after - so virtual's score is derived from the GHOSTDAG data it has now:
// its selected parent's score plus its merge set. That is the same formula, and for any other block it
// equals the stored score.
func Of(dbContext model.DBReader, stagingArea *model.StagingArea, daaBlocksStore model.DAABlocksStore,
	blockHash *externalapi.DomainHash, ghostdagData *externalapi.BlockGHOSTDAGData,
) (uint64, error) {
	if !blockHash.Equal(model.VirtualBlockHash) {
		return daaBlocksStore.DAAScore(dbContext, stagingArea, blockHash)
	}
	selectedParentDAAScore, err := daaBlocksStore.DAAScore(dbContext, stagingArea, ghostdagData.SelectedParent())
	if err != nil {
		return 0, err
	}
	return selectedParentDAAScore + uint64(len(ghostdagData.MergeSetBlues())+len(ghostdagData.MergeSetReds())), nil
}
