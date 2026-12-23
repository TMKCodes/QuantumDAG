package appmessage

// GetLatestBlocksRequestMessage is an appmessage corresponding to
// its respective RPC message
type GetLatestBlocksRequestMessage struct {
	baseMessage
	Limit               uint32
	IncludeTransactions bool
}

// Command returns the protocol command string for the message
func (msg *GetLatestBlocksRequestMessage) Command() MessageCommand {
	return CmdGetLatestBlocksRequestMessage
}

// GetLatestBlocksResponseMessage is an appmessage corresponding to
// its respective RPC message
type GetLatestBlocksResponseMessage struct {
	baseMessage
	Blocks []*RPCBlock

	Error *RPCError
}

// Command returns the protocol command string for the message
func (msg *GetLatestBlocksResponseMessage) Command() MessageCommand {
	return CmdGetLatestBlocksResponseMessage
}
