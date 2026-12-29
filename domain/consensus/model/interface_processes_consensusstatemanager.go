package model

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// ConsensusStateManager manages the node's consensus state
type ConsensusStateManager interface {
	AddBlock(stagingArea *StagingArea, blockHash *externalapi.DomainHash, updateVirtual bool) (*externalapi.SelectedChainPath, externalapi.UTXODiff, *UTXODiffReversalData, error)
	PopulateTransactionWithUTXOEntries(stagingArea *StagingArea, transaction *externalapi.DomainTransaction) error
	// PopulateTransactionWithUTXOEntriesAtGeneration is PopulateTransactionWithUTXOEntries without the
	// consensus lock. It returns false, and leaves the transaction as it was, if virtual's UTXO set is not
	// or did not stay at the given generation.
	PopulateTransactionWithUTXOEntriesAtGeneration(transaction *externalapi.DomainTransaction, generation uint64) (bool, error)
	ImportPruningPointUTXOSet(stagingArea *StagingArea, newPruningPoint *externalapi.DomainHash) error
	ImportPruningPoints(stagingArea *StagingArea, pruningPoints []externalapi.BlockHeader) error
	RestorePastUTXOSetIterator(stagingArea *StagingArea, blockHash *externalapi.DomainHash) (externalapi.ReadOnlyUTXOSetIterator, error)
	CalculatePastUTXOAndAcceptanceData(stagingArea *StagingArea, blockHash *externalapi.DomainHash) (externalapi.UTXODiff, externalapi.AcceptanceData, Multiset, error)
	GetVirtualSelectedParentChainFromBlock(stagingArea *StagingArea, blockHash *externalapi.DomainHash) (*externalapi.SelectedChainPath, error)
	RecoverUTXOIfRequired() error
	ReverseUTXODiffs(tipHash *externalapi.DomainHash, reversalData *UTXODiffReversalData) error
	ResolveVirtual(maxBlocksToResolve uint64) (*externalapi.VirtualChangeSet, bool, error)
	// RecomputeVirtual re-picks virtual's parents from the current tips and re-colors virtual from
	// scratch.
	RecomputeVirtual() error
	ValidateUTXODiffChildChains() error
	// UTXOSetHealth reports whether this node's pruning point UTXO baseline hashes to the commitment
	// in the pruning point's own header - i.e. whether the node's UTXO set can be trusted to agree
	// with the network's.
	UTXOSetHealth(stagingArea *StagingArea) *externalapi.UTXOSetHealth
	ResolveBlockStatus(stagingArea *StagingArea, blockHash *externalapi.DomainHash, useSeparateStagingAreaPerBlock bool) (externalapi.BlockStatus, *UTXODiffReversalData, error)
	// ResolveBlockStatusCacheLen returns the number of entries in the ResolveBlockStatus cache
	ResolveBlockStatusCacheLen() int
	// ReproduceDisqualification re-resolves blockHash (already StatusDisqualifiedFromChain from a
	// previous run) against its selectedParentHash (StatusUTXOValid) directly, bypassing the normal
	// cascade path so the original verifyUTXO failure - and its diagnostics - fire again.
	ReproduceDisqualification(blockHash, selectedParentHash *externalapi.DomainHash) error
}
