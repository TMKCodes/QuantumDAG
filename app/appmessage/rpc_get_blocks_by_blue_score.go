package appmessage

// GetBlocksByBlueScoreRequestMessage is an appmessage corresponding to
// its respective RPC message
type GetBlocksByBlueScoreRequestMessage struct {
	baseMessage
	FromBlueScore       uint64
	ToBlueScore         uint64
	IncludeTransactions bool
}

// Command returns the protocol command string for the message
func (msg *GetBlocksByBlueScoreRequestMessage) Command() MessageCommand {
	return CmdGetBlocksByBlueScoreRequestMessage
}

// GetBlocksByBlueScoreResponseMessage is an appmessage corresponding to
// its respective RPC message
type GetBlocksByBlueScoreResponseMessage struct {
	baseMessage
	Blocks        []*RPCBlock
	NextBlueScore uint64

	Error *RPCError
}

// Command returns the protocol command string for the message
func (msg *GetBlocksByBlueScoreResponseMessage) Command() MessageCommand {
	return CmdGetBlocksByBlueScoreResponseMessage
}
