package model

import "github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"

// DAABlocksStore represents a store of ???
type DAABlocksStore interface {
	StageDAAScore(stagingArea *StagingArea, blockHash *externalapi.DomainHash, daaScore uint64)
	StageBlockDAAAddedBlocks(stagingArea *StagingArea, blockHash *externalapi.DomainHash, addedBlocks []*externalapi.DomainHash)
	IsStaged(stagingArea *StagingArea) bool
	UnstageAll(stagingArea *StagingArea)
	DAAAddedBlocks(dbContext DBReader, stagingArea *StagingArea, blockHash *externalapi.DomainHash) ([]*externalapi.DomainHash, error)
	DAAScore(dbContext DBReader, stagingArea *StagingArea, blockHash *externalapi.DomainHash) (uint64, error)
	// CachedDAAScore returns blockHash's committed DAA score if the store's cache holds it, and never
	// reads the database or fills the cache. It is safe to call without the consensus lock.
	CachedDAAScore(blockHash *externalapi.DomainHash) (uint64, bool)
	Delete(stagingArea *StagingArea, blockHash *externalapi.DomainHash)
	CacheLen() int
}
