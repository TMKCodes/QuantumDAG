package pruningmanager

import (
	"github.com/QuantumDAG/QDAG/domain/consensus/datastructures/pruningstore"
	"github.com/QuantumDAG/QDAG/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/domain/consensus/model/externalapi"
)

// PlanHistoryDeletionBelow returns the order in which a history deletion job for deletionPoint deletes blocks.
func PlanHistoryDeletionBelow(manager model.PruningManager, deletionPoint *externalapi.DomainHash) (
	[]*externalapi.DomainHash, error) {
	return manager.(*pruningManager).planHistoryDeletion(model.NewStagingArea(),
		&pruningstore.HistoryDeletionJob{DeletionPoint: deletionPoint})
}
