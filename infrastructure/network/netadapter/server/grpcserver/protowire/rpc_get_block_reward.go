package protowire

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func (x *QDAGMessage_GetBlockRewardRequest) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetBlockRewardRequest == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetBlockRewardRequest is nil")
	}
	return &appmessage.GetBlockRewardRequestMessage{}, nil
}

func (x *QDAGMessage_GetBlockRewardRequest) fromAppMessage(_ *appmessage.GetBlockRewardRequestMessage) error {
	x.GetBlockRewardRequest = &GetBlockRewardRequestMessage{}
	return nil
}

func (x *QDAGMessage_GetBlockRewardResponse) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetBlockRewardResponse == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetBlockRewardResponse is nil")
	}
	response := x.GetBlockRewardResponse
	rpcErr, err := response.Error.toAppMessage()
	// Error is an optional field
	if err != nil && !errors.Is(err, errorNil) {
		return nil, err
	}
	return &appmessage.GetBlockRewardResponseMessage{
		BlockReward:         response.BlockReward,
		VirtualDAAScore:     response.VirtualDaaScore,
		NextRewardDAAScore:  response.NextRewardDaaScore,
		NextBlockReward:     response.NextBlockReward,
		NextRewardTimestamp: response.NextRewardTimestamp,
		Error:               rpcErr,
	}, nil
}

func (x *QDAGMessage_GetBlockRewardResponse) fromAppMessage(message *appmessage.GetBlockRewardResponseMessage) error {
	var rpcErr *RPCError
	if message.Error != nil {
		rpcErr = &RPCError{Message: message.Error.Message}
	}
	x.GetBlockRewardResponse = &GetBlockRewardResponseMessage{
		BlockReward:         message.BlockReward,
		VirtualDaaScore:     message.VirtualDAAScore,
		NextRewardDaaScore:  message.NextRewardDAAScore,
		NextBlockReward:     message.NextBlockReward,
		NextRewardTimestamp: message.NextRewardTimestamp,
		Error:               rpcErr,
	}
	return nil
}
