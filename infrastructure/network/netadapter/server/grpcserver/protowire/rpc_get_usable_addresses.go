package protowire

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func (x *QDAGMessage_GetUsableAddressesRequest) toAppMessage() (appmessage.Message, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetBalanceByAddressRequest is nil")
	}
	return x.GetUsableAddressesRequest.toAppMessage()
}

func (x *QDAGMessage_GetUsableAddressesRequest) fromAppMessage(message *appmessage.GetUsableAddressesRequestMessage) error {
	x.GetUsableAddressesRequest = &GetUsableAddressesRequestMessage{
		Addresses: message.Addresses,
	}
	return nil
}

func (x *GetUsableAddressesRequestMessage) toAppMessage() (appmessage.Message, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "GetBalanceByAddressRequest is nil")
	}
	return &appmessage.GetUsableAddressesRequestMessage{
		Addresses: x.Addresses,
	}, nil
}

func (x *QDAGMessage_GetUsableAddressesResponse) toAppMessage() (appmessage.Message, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "GetBalanceByAddressResponse is nil")
	}
	return x.GetUsableAddressesResponse.toAppMessage()
}

func (x *QDAGMessage_GetUsableAddressesResponse) fromAppMessage(message *appmessage.GetUsableAddressesResponseMessage) error {
	var err *RPCError
	if message.Error != nil {
		err = &RPCError{Message: message.Error.Message}
	}
	x.GetUsableAddressesResponse = &GetUsableAddressesResponseMessage{
		Addresses: message.Addresses,
		Error:     err,
	}
	return nil
}

func (x *GetUsableAddressesResponseMessage) toAppMessage() (appmessage.Message, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "GetUsableAddressesResponseMessage is nil")
	}
	rpcErr, err := x.Error.toAppMessage()
	// Error is an optional field
	if err != nil && !errors.Is(err, errorNil) {
		return nil, err
	}

	return &appmessage.GetUsableAddressesResponseMessage{
		Addresses: x.Addresses,
		Error:     rpcErr,
	}, nil
}
