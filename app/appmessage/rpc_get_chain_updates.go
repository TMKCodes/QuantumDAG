package appmessage

import "github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"

// GetChainUpdatesRequestMessage is an appmessage corresponding to
// its respective RPC message
type GetChainUpdatesRequestMessage struct {
	baseMessage
	StartHash string
	Limit     uint32
}

// Command returns the protocol command string for the message
func (msg *GetChainUpdatesRequestMessage) Command() MessageCommand {
	return CmdGetChainUpdatesRequestMessage
}

// NewGetChainUpdatesRequestMessage returns a instance of the message
func NewGetChainUpdatesRequestMessage(startHash string, limit uint32) *GetChainUpdatesRequestMessage {
	return &GetChainUpdatesRequestMessage{StartHash: startHash, Limit: limit}
}

// GetChainUpdatesResponseMessage is an appmessage corresponding to
// its respective RPC message
type GetChainUpdatesResponseMessage struct {
	baseMessage
	StartHash               string
	StartHashUnknown        bool
	RemovedChainBlockHashes []string
	Added                   []*ChainUpdate
	IsAtTip                 bool
	PruningPointHash        string

	Error *RPCError
}

// Command returns the protocol command string for the message
func (msg *GetChainUpdatesResponseMessage) Command() MessageCommand {
	return CmdGetChainUpdatesResponseMessage
}

// ChainUpdate is one chain block and the blocks it merged
type ChainUpdate struct {
	Hash         *externalapi.DomainHash
	Header       *MsgBlockHeader
	MergedBlocks []*ChainUpdateMergedBlock
}

// ChainUpdateMergedBlock is a block and what the chain block that merged it made of its transactions
type ChainUpdateMergedBlock struct {
	Hash  *externalapi.DomainHash
	Block *MsgBlock
	IsRed bool
	// SelectedParentHash is nil for genesis
	SelectedParentHash    *externalapi.DomainHash
	MergeSetBlues         []*externalapi.DomainHash
	MergeSetReds          []*externalapi.DomainHash
	TransactionAcceptance []*ChainUpdateTransactionAcceptance
}

// ChainUpdateTransactionAcceptance tells whether a transaction was accepted, and which coins it spent if it was
type ChainUpdateTransactionAcceptance struct {
	IsAccepted bool
	Fee        uint64
	// InputUTXOEntries has a nil entry for a coin the chain's UTXO set does not hold
	InputUTXOEntries []*UTXOEntry
}
