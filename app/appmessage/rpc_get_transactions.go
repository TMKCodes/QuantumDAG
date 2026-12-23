package appmessage

// GetTransactionsRequestMessage is an appmessage corresponding to
// its respective RPC message
type GetTransactionsRequestMessage struct {
	baseMessage
	TransactionIDs   []string
	Addresses        []string
	StartHash        string
	Limit            uint32
	ExcludeCoinbases bool
}

// Command returns the protocol command string for the message
func (msg *GetTransactionsRequestMessage) Command() MessageCommand {
	return CmdGetTransactionsRequestMessage
}

// GetTransactionsResponseMessage is an appmessage corresponding to
// its respective RPC message
type GetTransactionsResponseMessage struct {
	baseMessage
	Entries       []*RPCTransactionEntry
	NextStartHash string

	Error *RPCError
}

// Command returns the protocol command string for the message
func (msg *GetTransactionsResponseMessage) Command() MessageCommand {
	return CmdGetTransactionsResponseMessage
}

// RPCTransactionEntry is a transaction and what became of it
type RPCTransactionEntry struct {
	Transaction             *RPCTransaction
	IsInMempool             bool
	Fee                     uint64
	IsCoinbase              bool
	AcceptingBlockHash      string
	AcceptingBlockBlueScore uint64
	AcceptingBlockTimestamp int64
	Confirmations           uint64
	SpentCoins              []*RPCSpentCoin
}

// RPCSpentCoin is a coin a transaction spent. Address is empty when its script has none.
type RPCSpentCoin struct {
	UTXOEntry *RPCUTXOEntry
	Address   string
}
