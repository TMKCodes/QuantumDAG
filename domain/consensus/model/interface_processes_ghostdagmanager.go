package model

import "github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"

// GHOSTDAGManager resolves and manages GHOSTDAG block data
type GHOSTDAGManager interface {
	GHOSTDAG(stagingArea *StagingArea, blockHash *externalapi.DomainHash) error
	ChooseSelectedParent(stagingArea *StagingArea, blockHashes ...*externalapi.DomainHash) (*externalapi.DomainHash, error)
	Less(blockHashA *externalapi.DomainHash, ghostdagDataA *externalapi.BlockGHOSTDAGData,
		blockHashB *externalapi.DomainHash, ghostdagDataB *externalapi.BlockGHOSTDAGData) bool
	GetSortedMergeSet(stagingArea *StagingArea, current *externalapi.DomainHash) ([]*externalapi.DomainHash, error)
	OrderDAG(stagingArea *StagingArea, G []*externalapi.DomainHash) (*externalapi.DomainHash, []*externalapi.DomainHash, error)
	SetDAGTraversalManager(dagTraversalManager DAGTraversalManager)
	// ClearWindowTopologyCache drops any cached DAGKnight rank-window topologies. It is called at the
	// start of each virtual resolution so the cache is scoped to a single resolution and can never hold
	// topology built over a previous (possibly reorged) staging state.
	ClearWindowTopologyCache()
}
