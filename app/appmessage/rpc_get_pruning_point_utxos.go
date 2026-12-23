package appmessage

// GetPruningPointUTXOsRequestMessage is an appmessage corresponding to
// its respective RPC message
type GetPruningPointUTXOsRequestMessage struct {
	baseMessage
	PruningPointHash string
	// FromOutpoint is the last outpoint of the previous page, or nil for the first page
	FromOutpoint *RPCOutpoint
	Limit        uint32
}

// Command returns the protocol command string for the message
func (msg *GetPruningPointUTXOsRequestMessage) Command() MessageCommand {
	return CmdGetPruningPointUTXOsRequestMessage
}

// NewGetPruningPointUTXOsRequestMessage returns a instance of the message
func NewGetPruningPointUTXOsRequestMessage(pruningPointHash string, fromOutpoint *RPCOutpoint, limit uint32) *GetPruningPointUTXOsRequestMessage {
	return &GetPruningPointUTXOsRequestMessage{PruningPointHash: pruningPointHash, FromOutpoint: fromOutpoint, Limit: limit}
}

// GetPruningPointUTXOsResponseMessage is an appmessage corresponding to
// its respective RPC message
type GetPruningPointUTXOsResponseMessage struct {
	baseMessage
	Entries             []*OutpointAndUTXOEntryPair
	PruningPointChanged bool
	IsLast              bool

	Error *RPCError
}

// Command returns the protocol command string for the message
func (msg *GetPruningPointUTXOsResponseMessage) Command() MessageCommand {
	return CmdGetPruningPointUTXOsResponseMessage
}
