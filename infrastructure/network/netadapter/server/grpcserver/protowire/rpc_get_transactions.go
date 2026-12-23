package protowire

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func (x *QDAGMessage_GetTransactionsRequest) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetTransactionsRequest == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetTransactionsRequest is nil")
	}
	request := x.GetTransactionsRequest
	return &appmessage.GetTransactionsRequestMessage{
		TransactionIDs:   request.TransactionIds,
		Addresses:        request.Addresses,
		StartHash:        request.StartHash,
		Limit:            request.Limit,
		ExcludeCoinbases: request.ExcludeCoinbases,
	}, nil
}

func (x *QDAGMessage_GetTransactionsRequest) fromAppMessage(message *appmessage.GetTransactionsRequestMessage) error {
	x.GetTransactionsRequest = &GetTransactionsRequestMessage{
		TransactionIds:   message.TransactionIDs,
		Addresses:        message.Addresses,
		StartHash:        message.StartHash,
		Limit:            message.Limit,
		ExcludeCoinbases: message.ExcludeCoinbases,
	}
	return nil
}

func (x *QDAGMessage_GetTransactionsResponse) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetTransactionsResponse == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetTransactionsResponse is nil")
	}
	response := x.GetTransactionsResponse
	rpcErr, err := response.Error.toAppMessage()
	// Error is an optional field
	if err != nil && !errors.Is(err, errorNil) {
		return nil, err
	}
	entries, err := appMessagesOf(response.Entries, (*RpcTransactionEntry).toAppMessage)
	if err != nil {
		return nil, err
	}
	return &appmessage.GetTransactionsResponseMessage{
		Entries:       entries,
		NextStartHash: response.NextStartHash,
		Error:         rpcErr,
	}, nil
}

func (x *QDAGMessage_GetTransactionsResponse) fromAppMessage(message *appmessage.GetTransactionsResponseMessage) error {
	var rpcErr *RPCError
	if message.Error != nil {
		rpcErr = &RPCError{Message: message.Error.Message}
	}
	entries := make([]*RpcTransactionEntry, len(message.Entries))
	for i, value := range message.Entries {
		entries[i] = &RpcTransactionEntry{}
		entries[i].fromAppMessage(value)
	}
	x.GetTransactionsResponse = &GetTransactionsResponseMessage{
		Entries:       entries,
		NextStartHash: message.NextStartHash,
		Error:         rpcErr,
	}
	return nil
}

func (x *RpcTransactionEntry) toAppMessage() (*appmessage.RPCTransactionEntry, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "RpcTransactionEntry is nil")
	}
	transaction, err := x.Transaction.toAppMessage()
	if err != nil {
		return nil, err
	}
	spentCoins, err := appMessagesOf(x.SpentCoins, (*RpcSpentCoin).toAppMessage)
	if err != nil {
		return nil, err
	}
	return &appmessage.RPCTransactionEntry{
		Transaction:             transaction,
		IsInMempool:             x.IsInMempool,
		Fee:                     x.Fee,
		IsCoinbase:              x.IsCoinbase,
		AcceptingBlockHash:      x.AcceptingBlockHash,
		AcceptingBlockBlueScore: x.AcceptingBlockBlueScore,
		AcceptingBlockTimestamp: x.AcceptingBlockTimestamp,
		Confirmations:           x.Confirmations,
		SpentCoins:              spentCoins,
	}, nil
}

func (x *RpcTransactionEntry) fromAppMessage(message *appmessage.RPCTransactionEntry) {
	transaction := &RpcTransaction{}
	transaction.fromAppMessage(message.Transaction)
	spentCoins := make([]*RpcSpentCoin, len(message.SpentCoins))
	for i, spentCoin := range message.SpentCoins {
		utxoEntry := &RpcUtxoEntry{}
		utxoEntry.fromAppMessage(spentCoin.UTXOEntry)
		spentCoins[i] = &RpcSpentCoin{UtxoEntry: utxoEntry, Address: spentCoin.Address}
	}
	*x = RpcTransactionEntry{
		Transaction:             transaction,
		IsInMempool:             message.IsInMempool,
		Fee:                     message.Fee,
		IsCoinbase:              message.IsCoinbase,
		AcceptingBlockHash:      message.AcceptingBlockHash,
		AcceptingBlockBlueScore: message.AcceptingBlockBlueScore,
		AcceptingBlockTimestamp: message.AcceptingBlockTimestamp,
		Confirmations:           message.Confirmations,
		SpentCoins:              spentCoins,
	}
}

func (x *RpcSpentCoin) toAppMessage() (*appmessage.RPCSpentCoin, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "RpcSpentCoin is nil")
	}
	utxoEntry, err := x.UtxoEntry.toAppMessage()
	if err != nil {
		return nil, err
	}
	return &appmessage.RPCSpentCoin{UTXOEntry: utxoEntry, Address: x.Address}, nil
}
