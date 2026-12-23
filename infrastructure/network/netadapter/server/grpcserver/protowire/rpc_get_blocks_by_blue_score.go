package protowire

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func (x *QDAGMessage_GetBlocksByBlueScoreRequest) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetBlocksByBlueScoreRequest == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetBlocksByBlueScoreRequest is nil")
	}
	request := x.GetBlocksByBlueScoreRequest
	return &appmessage.GetBlocksByBlueScoreRequestMessage{
		FromBlueScore:       request.FromBlueScore,
		ToBlueScore:         request.ToBlueScore,
		IncludeTransactions: request.IncludeTransactions,
	}, nil
}

func (x *QDAGMessage_GetBlocksByBlueScoreRequest) fromAppMessage(message *appmessage.GetBlocksByBlueScoreRequestMessage) error {
	x.GetBlocksByBlueScoreRequest = &GetBlocksByBlueScoreRequestMessage{
		FromBlueScore:       message.FromBlueScore,
		ToBlueScore:         message.ToBlueScore,
		IncludeTransactions: message.IncludeTransactions,
	}
	return nil
}

func (x *QDAGMessage_GetBlocksByBlueScoreResponse) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetBlocksByBlueScoreResponse == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetBlocksByBlueScoreResponse is nil")
	}
	response := x.GetBlocksByBlueScoreResponse
	rpcErr, err := response.Error.toAppMessage()
	// Error is an optional field
	if err != nil && !errors.Is(err, errorNil) {
		return nil, err
	}
	blocks, err := appMessagesOf(response.Blocks, (*RpcBlock).toAppMessage)
	if err != nil {
		return nil, err
	}
	return &appmessage.GetBlocksByBlueScoreResponseMessage{
		Blocks:        blocks,
		NextBlueScore: response.NextBlueScore,
		Error:         rpcErr,
	}, nil
}

func (x *QDAGMessage_GetBlocksByBlueScoreResponse) fromAppMessage(message *appmessage.GetBlocksByBlueScoreResponseMessage) error {
	var rpcErr *RPCError
	if message.Error != nil {
		rpcErr = &RPCError{Message: message.Error.Message}
	}
	blocks := make([]*RpcBlock, len(message.Blocks))
	for i, value := range message.Blocks {
		blocks[i] = &RpcBlock{}
		if err := blocks[i].fromAppMessage(value); err != nil {
			return err
		}
	}
	x.GetBlocksByBlueScoreResponse = &GetBlocksByBlueScoreResponseMessage{
		Blocks:        blocks,
		NextBlueScore: message.NextBlueScore,
		Error:         rpcErr,
	}
	return nil
}
