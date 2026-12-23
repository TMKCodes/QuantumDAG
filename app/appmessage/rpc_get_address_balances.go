package appmessage

// GetAddressBalancesRequestMessage is an appmessage corresponding to
// its respective RPC message
type GetAddressBalancesRequestMessage struct {
	baseMessage
	Offset uint32
	Limit  uint32
}

// Command returns the protocol command string for the message
func (msg *GetAddressBalancesRequestMessage) Command() MessageCommand {
	return CmdGetAddressBalancesRequestMessage
}

// GetAddressBalancesResponseMessage is an appmessage corresponding to
// its respective RPC message
type GetAddressBalancesResponseMessage struct {
	baseMessage
	Entries          []*RPCAddressBalance
	AddressCount     uint64
	CirculatingSompi uint64
	Types            []*RPCAddressTypeSummary
	Timestamp        int64

	Error *RPCError
}

// Command returns the protocol command string for the message
func (msg *GetAddressBalancesResponseMessage) Command() MessageCommand {
	return CmdGetAddressBalancesResponseMessage
}

// RPCAddressBalance is what one script holds. Address is empty when the script has none.
type RPCAddressBalance struct {
	Address         string
	ScriptPublicKey *RPCScriptPublicKey
	Balance         uint64
	UTXOCount       uint64
}

// RPCAddressTypeSummary adds up the addresses of one kind of script
type RPCAddressTypeSummary struct {
	ScriptPublicKeyType string
	AddressCount        uint64
	Balance             uint64
}
