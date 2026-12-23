package rpcclient

import "github.com/QuantumDAG/QDAG/v2/app/appmessage"

// GetChainUpdates sends an RPC request respective to the function's name and returns the RPC server's response
func (c *RPCClient) GetChainUpdates(startHash string, limit uint32) (*appmessage.GetChainUpdatesResponseMessage, error) {
	err := c.outgoingRoute().Enqueue(appmessage.NewGetChainUpdatesRequestMessage(startHash, limit))
	if err != nil {
		return nil, err
	}
	response, err := c.route(appmessage.CmdGetChainUpdatesResponseMessage).DequeueWithTimeout(c.getTimeout())
	if err != nil {
		return nil, err
	}
	typedResponse := response.(*appmessage.GetChainUpdatesResponseMessage)
	if typedResponse.Error != nil {
		return nil, c.convertRPCError(typedResponse.Error)
	}
	return typedResponse, nil
}
