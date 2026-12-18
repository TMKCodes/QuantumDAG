package testapi

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// TestConsensusStateManager  adds to the main ConsensusStateManager methods required by tests
type TestConsensusStateManager interface {
	model.ConsensusStateManager
	AddUTXOToMultiset(multiset model.Multiset, entry externalapi.UTXOEntry,
		outpoint *externalapi.DomainOutpoint) error
	ResolveBlockStatusTest(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash,
		useSeparateStagingAreaPerBlock bool) (externalapi.BlockStatus, error)
	// SetVirtualStateReuse turns on or off resolving a block that has virtual's past by taking over
	// virtual's stored UTXO state. It is on by default.
	SetVirtualStateReuse(enabled bool)
	// VirtualStateReuses counts the blocks resolved that way.
	VirtualStateReuses() int64
}
