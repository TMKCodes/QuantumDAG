package appmessage

// NotifyDagInfoChangedRequestMessage is an appmessage corresponding to
// its respective RPC message
type NotifyDagInfoChangedRequestMessage struct {
	baseMessage
}

// Command returns the protocol command string for the message
func (msg *NotifyDagInfoChangedRequestMessage) Command() MessageCommand {
	return CmdNotifyDagInfoChangedRequestMessage
}

// NotifyDagInfoChangedResponseMessage is an appmessage corresponding to
// its respective RPC message
type NotifyDagInfoChangedResponseMessage struct {
	baseMessage

	Error *RPCError
}

// Command returns the protocol command string for the message
func (msg *NotifyDagInfoChangedResponseMessage) Command() MessageCommand {
	return CmdNotifyDagInfoChangedResponseMessage
}

// DagInfoChangedNotificationMessage is an appmessage corresponding to
// its respective RPC message
type DagInfoChangedNotificationMessage struct {
	baseMessage
	DAGInfo                        *GetBlockDAGInfoResponseMessage
	VirtualSelectedParentBlueScore uint64
	HasCirculatingSompi            bool
	CirculatingSompi               uint64
}

// Command returns the protocol command string for the message
func (msg *DagInfoChangedNotificationMessage) Command() MessageCommand {
	return CmdDagInfoChangedNotificationMessage
}
