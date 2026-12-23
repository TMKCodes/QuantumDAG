package rpcclient

import "github.com/QuantumDAG/QDAG/v2/app/appmessage"

// GetBlocksByBlueScore sends an RPC request respective to the function's name and returns the RPC server's response
func (c *RPCClient) GetBlocksByBlueScore(request *appmessage.GetBlocksByBlueScoreRequestMessage) (*appmessage.GetBlocksByBlueScoreResponseMessage, error) {
	err := c.outgoingRoute().Enqueue(request)
	if err != nil {
		return nil, err
	}
	response, err := c.route(appmessage.CmdGetBlocksByBlueScoreResponseMessage).DequeueWithTimeout(c.getTimeout())
	if err != nil {
		return nil, err
	}
	typedResponse := response.(*appmessage.GetBlocksByBlueScoreResponseMessage)
	if typedResponse.Error != nil {
		return nil, c.convertRPCError(typedResponse.Error)
	}
	return typedResponse, nil
}
