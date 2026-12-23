package rpcclient

import "github.com/QuantumDAG/QDAG/v2/app/appmessage"

// GetBlockReward sends an RPC request respective to the function's name and returns the RPC server's response
func (c *RPCClient) GetBlockReward() (*appmessage.GetBlockRewardResponseMessage, error) {
	err := c.outgoingRoute().Enqueue(&appmessage.GetBlockRewardRequestMessage{})
	if err != nil {
		return nil, err
	}
	response, err := c.route(appmessage.CmdGetBlockRewardResponseMessage).DequeueWithTimeout(c.getTimeout())
	if err != nil {
		return nil, err
	}
	typedResponse := response.(*appmessage.GetBlockRewardResponseMessage)
	if typedResponse.Error != nil {
		return nil, c.convertRPCError(typedResponse.Error)
	}
	return typedResponse, nil
}
