package model

import "github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"

// GHOSTDAGManager resolves and manages GHOSTDAG block data
type GHOSTDAGManager interface {
	GHOSTDAG(stagingArea *StagingArea, blockHash *externalapi.DomainHash) error
	ChooseSelectedParent(stagingArea *StagingArea, blockHashes ...*externalapi.DomainHash) (*externalapi.DomainHash, error)
	// ChooseSelectedParentCached is ChooseSelectedParent, keeping the choice among committed blocks from one block
	// insertion to the next.
	ChooseSelectedParentCached(stagingArea *StagingArea, blockHashes ...*externalapi.DomainHash) (*externalapi.DomainHash, error)
	Less(blockHashA *externalapi.DomainHash, ghostdagDataA *externalapi.BlockGHOSTDAGData,
		blockHashB *externalapi.DomainHash, ghostdagDataB *externalapi.BlockGHOSTDAGData) bool
	GetSortedMergeSet(stagingArea *StagingArea, current *externalapi.DomainHash) ([]*externalapi.DomainHash, error)
	OrderDAG(stagingArea *StagingArea, G []*externalapi.DomainHash) (*externalapi.DomainHash, []*externalapi.DomainHash, error)
	SetDAGTraversalManager(dagTraversalManager DAGTraversalManager)
	// ClearWindowTopologyCache drops any cached DAGKnight rank-window topologies. It is called at the
	// start of each virtual resolution so the cache is scoped to a single resolution and can never hold
	// topology built over a previous (possibly reorged) staging state.
	ClearWindowTopologyCache()
	// ClearPersistentLCACache drops the cached latest common chain ancestors of committed blocks, and the cached
	// choices among them. Those
	// assume a committed block's selected parent never changes; inserting a block with trusted data replaces
	// the GHOSTDAG data of header-only proof blocks, so it must be called around such an insertion.
	ClearPersistentLCACache()
}
