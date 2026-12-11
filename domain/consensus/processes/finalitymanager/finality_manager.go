package finalitymanager

import (
	"errors"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/daascore"
)

type finalityManager struct {
	databaseContext         model.DBReader
	dagTopologyManager      model.DAGTopologyManager
	finalityStore           model.FinalityStore
	ghostdagDataStore       model.GHOSTDAGDataStore
	pruningStore            model.PruningStore
	headersSelectedTipStore model.HeaderSelectedTipStore
	daaBlocksStore          model.DAABlocksStore
	genesisHash             *externalapi.DomainHash
	finalityDepth           uint64
}

// New instantiates a new FinalityManager
func New(databaseContext model.DBReader,
	dagTopologyManager model.DAGTopologyManager,
	finalityStore model.FinalityStore,
	ghostdagDataStore model.GHOSTDAGDataStore,
	pruningStore model.PruningStore,
	headersSelectedTipStore model.HeaderSelectedTipStore,
	daaBlocksStore model.DAABlocksStore,
	genesisHash *externalapi.DomainHash,
	finalityDepth uint64,
) model.FinalityManager {
	return &finalityManager{
		databaseContext:         databaseContext,
		genesisHash:             genesisHash,
		dagTopologyManager:      dagTopologyManager,
		finalityStore:           finalityStore,
		ghostdagDataStore:       ghostdagDataStore,
		pruningStore:            pruningStore,
		headersSelectedTipStore: headersSelectedTipStore,
		daaBlocksStore:          daaBlocksStore,
		finalityDepth:           finalityDepth,
	}
}

func (fm *finalityManager) VirtualFinalityPoint(stagingArea *model.StagingArea) (*externalapi.DomainHash, error) {
	log.Tracef("virtualFinalityPoint start")
	defer log.Tracef("virtualFinalityPoint end")

	virtualFinalityPoint, err := fm.calculateFinalityPoint(stagingArea, model.VirtualBlockHash, false)
	if err != nil {
		return nil, err
	}
	log.Debugf("The current virtual finality block is: %s", virtualFinalityPoint)

	return virtualFinalityPoint, nil
}

func (fm *finalityManager) FinalityPoint(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash, isBlockWithTrustedData bool) (*externalapi.DomainHash, error) {
	log.Tracef("FinalityPoint start")
	defer log.Tracef("FinalityPoint end")
	if blockHash.Equal(model.VirtualBlockHash) {
		return fm.VirtualFinalityPoint(stagingArea)
	}
	finalityPoint, err := fm.finalityStore.FinalityPoint(fm.databaseContext, stagingArea, blockHash)
	if err != nil {
		log.Debugf("%s finality point not found in store - calculating", blockHash)
		if errors.Is(err, database.ErrNotFound) {
			return fm.calculateAndStageFinalityPoint(stagingArea, blockHash, isBlockWithTrustedData)
		}
		return nil, err
	}
	return finalityPoint, nil
}

func (fm *finalityManager) calculateAndStageFinalityPoint(
	stagingArea *model.StagingArea, blockHash *externalapi.DomainHash, isBlockWithTrustedData bool,
) (*externalapi.DomainHash, error) {
	finalityPoint, err := fm.calculateFinalityPoint(stagingArea, blockHash, isBlockWithTrustedData)
	if err != nil {
		return nil, err
	}
	fm.finalityStore.StageFinalityPoint(stagingArea, blockHash, finalityPoint)
	return finalityPoint, nil
}

func (fm *finalityManager) calculateFinalityPoint(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash, isBlockWithTrustedData bool) (
	*externalapi.DomainHash, error,
) {
	log.Tracef("calculateFinalityPoint start")
	defer log.Tracef("calculateFinalityPoint end")

	if isBlockWithTrustedData {
		return model.VirtualGenesisBlockHash, nil
	}

	ghostdagData, err := fm.ghostdagDataStore.Get(fm.databaseContext, stagingArea, blockHash, false)
	// if database.IsNotFoundError(err) {
	// log.Infof("calculateFinalityPoint failed to retrieve with %s\n", blockHash)
	// 	return nil, err
	// }
	if err != nil {
		return nil, err
	}

	// Finality depth is measured in DAA score, the block count of the past, not in blue score (see
	// daascore.Of).
	daaScore, err := daascore.Of(fm.databaseContext, stagingArea, fm.daaBlocksStore, blockHash, ghostdagData)
	if err != nil {
		return nil, err
	}
	finalityDepth := fm.finalityDepth
	if daaScore < finalityDepth {
		log.Debugf("%s DAA score lower then finality depth - returning genesis as finality point", blockHash)
		return fm.genesisHash, nil
	}

	pruningPoint, err := fm.pruningStore.PruningPoint(fm.databaseContext, stagingArea)
	if err != nil {
		return nil, err
	}
	pruningPointDAAScore, err := fm.daaBlocksStore.DAAScore(fm.databaseContext, stagingArea, pruningPoint)
	if database.IsNotFoundError(err) {
		log.Infof("calculateFinalityPoint failed to retrieve with %s\n", pruningPoint)
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	if daaScore < pruningPointDAAScore+finalityDepth {
		log.Debugf("%s DAA score less than finality distance over pruning point - returning virtual genesis as finality point", blockHash)
		return model.VirtualGenesisBlockHash, nil
	}
	isPruningPointOnChain, err := fm.dagTopologyManager.IsInSelectedParentChainOf(stagingArea, pruningPoint, blockHash)
	if err != nil {
		return nil, err
	}
	if !isPruningPointOnChain {
		log.Debugf("pruning point not in selected chain of %s - returning virtual genesis as finality point", blockHash)
		return model.VirtualGenesisBlockHash, nil
	}

	selectedParent := ghostdagData.SelectedParent()
	if selectedParent.Equal(fm.genesisHash) {
		return fm.genesisHash, nil
	}

	current, err := fm.finalityStore.FinalityPoint(fm.databaseContext, stagingArea, ghostdagData.SelectedParent())
	if err != nil {
		return nil, err
	}
	// In this case we expect the pruning point or a block above it to be the finality point.
	// Note that above we already verified the chain and distance conditions for this
	if current.Equal(model.VirtualGenesisBlockHash) {
		current = pruningPoint
	}

	requiredDAAScore := daaScore - finalityDepth
	log.Debugf("%s's finality point is the chain block having the highest DAA score lower then %d", blockHash, requiredDAAScore)

	var next *externalapi.DomainHash
	for {
		next, err = fm.dagTopologyManager.ChildInSelectedParentChainOf(stagingArea, current, blockHash)
		if err != nil {
			return nil, err
		}
		// A DAA score adds the whole merge set, so a merge set larger than the finality depth puts the
		// required score above the selected parent's. The selected parent is then the newest chain block
		// below it; the walk must not step onto the block itself, whose DAA data may not exist yet.
		if next.Equal(blockHash) {
			log.Debugf("%s's finality point is its selected parent %s", blockHash, current)
			return current, nil
		}
		nextDAAScore, err := fm.daaBlocksStore.DAAScore(fm.databaseContext, stagingArea, next)
		if err != nil {
			return nil, err
		}
		if nextDAAScore >= requiredDAAScore {
			log.Debugf("%s's finality point is %s", blockHash, current)
			return current, nil
		}

		current = next
	}
}
