package protowire

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func (x *QDAGMessage_GetLatestBlocksRequest) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetLatestBlocksRequest == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetLatestBlocksRequest is nil")
	}
	request := x.GetLatestBlocksRequest
	return &appmessage.GetLatestBlocksRequestMessage{
		Limit:               request.Limit,
		IncludeTransactions: request.IncludeTransactions,
	}, nil
}

func (x *QDAGMessage_GetLatestBlocksRequest) fromAppMessage(message *appmessage.GetLatestBlocksRequestMessage) error {
	x.GetLatestBlocksRequest = &GetLatestBlocksRequestMessage{
		Limit:               message.Limit,
		IncludeTransactions: message.IncludeTransactions,
	}
	return nil
}

func (x *QDAGMessage_GetLatestBlocksResponse) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetLatestBlocksResponse == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetLatestBlocksResponse is nil")
	}
	response := x.GetLatestBlocksResponse
	rpcErr, err := response.Error.toAppMessage()
	// Error is an optional field
	if err != nil && !errors.Is(err, errorNil) {
		return nil, err
	}
	blocks, err := appMessagesOf(response.Blocks, (*RpcBlock).toAppMessage)
	if err != nil {
		return nil, err
	}
	return &appmessage.GetLatestBlocksResponseMessage{
		Blocks: blocks,
		Error:  rpcErr,
	}, nil
}

func (x *QDAGMessage_GetLatestBlocksResponse) fromAppMessage(message *appmessage.GetLatestBlocksResponseMessage) error {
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
	x.GetLatestBlocksResponse = &GetLatestBlocksResponseMessage{
		Blocks: blocks,
		Error:  rpcErr,
	}
	return nil
}

// appMessagesOf converts the elements of a repeated field.
func appMessagesOf[From, To any](messages []From, convert func(From) (To, error)) ([]To, error) {
	converted := make([]To, len(messages))
	for i, message := range messages {
		var err error
		converted[i], err = convert(message)
		if err != nil {
			return nil, err
		}
	}
	return converted, nil
}
