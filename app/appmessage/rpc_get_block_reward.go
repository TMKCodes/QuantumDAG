package appmessage

// GetBlockRewardRequestMessage is an appmessage corresponding to
// its respective RPC message
type GetBlockRewardRequestMessage struct {
	baseMessage
}

// Command returns the protocol command string for the message
func (msg *GetBlockRewardRequestMessage) Command() MessageCommand {
	return CmdGetBlockRewardRequestMessage
}

// GetBlockRewardResponseMessage is an appmessage corresponding to
// its respective RPC message
type GetBlockRewardResponseMessage struct {
	baseMessage
	BlockReward         uint64
	VirtualDAAScore     uint64
	NextRewardDAAScore  uint64
	NextBlockReward     uint64
	NextRewardTimestamp int64

	Error *RPCError
}

// Command returns the protocol command string for the message
func (msg *GetBlockRewardResponseMessage) Command() MessageCommand {
	return CmdGetBlockRewardResponseMessage
}
