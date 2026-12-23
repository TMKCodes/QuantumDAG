package protowire

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func (x *QDAGMessage_GetAddressBalancesRequest) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetAddressBalancesRequest == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetAddressBalancesRequest is nil")
	}
	request := x.GetAddressBalancesRequest
	return &appmessage.GetAddressBalancesRequestMessage{
		Offset: request.Offset,
		Limit:  request.Limit,
	}, nil
}

func (x *QDAGMessage_GetAddressBalancesRequest) fromAppMessage(message *appmessage.GetAddressBalancesRequestMessage) error {
	x.GetAddressBalancesRequest = &GetAddressBalancesRequestMessage{
		Offset: message.Offset,
		Limit:  message.Limit,
	}
	return nil
}

func (x *QDAGMessage_GetAddressBalancesResponse) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetAddressBalancesResponse == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetAddressBalancesResponse is nil")
	}
	response := x.GetAddressBalancesResponse
	rpcErr, err := response.Error.toAppMessage()
	// Error is an optional field
	if err != nil && !errors.Is(err, errorNil) {
		return nil, err
	}
	entries, err := appMessagesOf(response.Entries, (*RpcAddressBalance).toAppMessage)
	if err != nil {
		return nil, err
	}
	types, err := appMessagesOf(response.Types, (*RpcAddressTypeSummary).toAppMessage)
	if err != nil {
		return nil, err
	}
	return &appmessage.GetAddressBalancesResponseMessage{
		Entries:          entries,
		AddressCount:     response.AddressCount,
		CirculatingSompi: response.CirculatingSompi,
		Types:            types,
		Timestamp:        response.Timestamp,
		Error:            rpcErr,
	}, nil
}

func (x *QDAGMessage_GetAddressBalancesResponse) fromAppMessage(message *appmessage.GetAddressBalancesResponseMessage) error {
	var rpcErr *RPCError
	if message.Error != nil {
		rpcErr = &RPCError{Message: message.Error.Message}
	}
	entries := make([]*RpcAddressBalance, len(message.Entries))
	for i, value := range message.Entries {
		entries[i] = &RpcAddressBalance{}
		entries[i].fromAppMessage(value)
	}
	types := make([]*RpcAddressTypeSummary, len(message.Types))
	for i, value := range message.Types {
		types[i] = &RpcAddressTypeSummary{}
		types[i].fromAppMessage(value)
	}
	x.GetAddressBalancesResponse = &GetAddressBalancesResponseMessage{
		Entries:          entries,
		AddressCount:     message.AddressCount,
		CirculatingSompi: message.CirculatingSompi,
		Types:            types,
		Timestamp:        message.Timestamp,
		Error:            rpcErr,
	}
	return nil
}

func (x *RpcAddressBalance) toAppMessage() (*appmessage.RPCAddressBalance, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "RpcAddressBalance is nil")
	}
	scriptPublicKey, err := x.ScriptPublicKey.toAppMessage()
	if err != nil {
		return nil, err
	}
	return &appmessage.RPCAddressBalance{
		Address: x.Address, ScriptPublicKey: scriptPublicKey, Balance: x.Balance, UTXOCount: x.UtxoCount,
	}, nil
}

func (x *RpcAddressBalance) fromAppMessage(message *appmessage.RPCAddressBalance) {
	scriptPublicKey := &RpcScriptPublicKey{}
	scriptPublicKey.fromAppMessage(message.ScriptPublicKey)
	*x = RpcAddressBalance{
		Address: message.Address, ScriptPublicKey: scriptPublicKey, Balance: message.Balance, UtxoCount: message.UTXOCount,
	}
}

func (x *RpcAddressTypeSummary) toAppMessage() (*appmessage.RPCAddressTypeSummary, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "RpcAddressTypeSummary is nil")
	}
	return &appmessage.RPCAddressTypeSummary{
		ScriptPublicKeyType: x.ScriptPublicKeyType, AddressCount: x.AddressCount, Balance: x.Balance,
	}, nil
}

func (x *RpcAddressTypeSummary) fromAppMessage(message *appmessage.RPCAddressTypeSummary) {
	*x = RpcAddressTypeSummary{
		ScriptPublicKeyType: message.ScriptPublicKeyType, AddressCount: message.AddressCount, Balance: message.Balance,
	}
}
