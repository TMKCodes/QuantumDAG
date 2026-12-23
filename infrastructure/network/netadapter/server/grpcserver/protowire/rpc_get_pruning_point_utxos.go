package protowire

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func (x *QDAGMessage_GetPruningPointUtxosRequest) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetPruningPointUtxosRequest == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetPruningPointUtxosRequest is nil")
	}
	request := x.GetPruningPointUtxosRequest
	var fromOutpoint *appmessage.RPCOutpoint
	if request.FromOutpoint != nil {
		var err error
		fromOutpoint, err = request.FromOutpoint.toAppMessage()
		if err != nil {
			return nil, err
		}
	}
	return appmessage.NewGetPruningPointUTXOsRequestMessage(request.PruningPointHash, fromOutpoint, request.Limit), nil
}

func (x *QDAGMessage_GetPruningPointUtxosRequest) fromAppMessage(message *appmessage.GetPruningPointUTXOsRequestMessage) error {
	x.GetPruningPointUtxosRequest = &GetPruningPointUtxosRequestMessage{
		PruningPointHash: message.PruningPointHash,
		Limit:            message.Limit,
	}
	if message.FromOutpoint != nil {
		x.GetPruningPointUtxosRequest.FromOutpoint = &RpcOutpoint{}
		x.GetPruningPointUtxosRequest.FromOutpoint.fromAppMessage(message.FromOutpoint)
	}
	return nil
}

func (x *QDAGMessage_GetPruningPointUtxosResponse) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetPruningPointUtxosResponse == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetPruningPointUtxosResponse is nil")
	}
	response := x.GetPruningPointUtxosResponse
	rpcErr, err := response.Error.toAppMessage()
	// Error is an optional field
	if err != nil && !errors.Is(err, errorNil) {
		return nil, err
	}
	entries := make([]*appmessage.OutpointAndUTXOEntryPair, len(response.Entries))
	for i, entry := range response.Entries {
		entries[i], err = entry.toAppMessage()
		if err != nil {
			return nil, err
		}
	}
	return &appmessage.GetPruningPointUTXOsResponseMessage{
		Entries:             entries,
		PruningPointChanged: response.PruningPointChanged,
		IsLast:              response.IsLast,
		Error:               rpcErr,
	}, nil
}

func (x *QDAGMessage_GetPruningPointUtxosResponse) fromAppMessage(message *appmessage.GetPruningPointUTXOsResponseMessage) error {
	var rpcErr *RPCError
	if message.Error != nil {
		rpcErr = &RPCError{Message: message.Error.Message}
	}
	entries := make([]*OutpointAndUtxoEntryPair, len(message.Entries))
	for i, entry := range message.Entries {
		entries[i] = &OutpointAndUtxoEntryPair{
			Outpoint: &Outpoint{
				TransactionId: domainTransactionIDToProto(&entry.Outpoint.TxID),
				Index:         entry.Outpoint.Index,
			},
			UtxoEntry: appMessageUTXOEntryToProto(entry.UTXOEntry),
		}
	}
	x.GetPruningPointUtxosResponse = &GetPruningPointUtxosResponseMessage{
		Entries:             entries,
		PruningPointChanged: message.PruningPointChanged,
		IsLast:              message.IsLast,
		Error:               rpcErr,
	}
	return nil
}
