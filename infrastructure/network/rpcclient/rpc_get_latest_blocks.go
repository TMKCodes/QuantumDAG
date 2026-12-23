package rpcclient

import "github.com/QuantumDAG/QDAG/v2/app/appmessage"

// GetLatestBlocks sends an RPC request respective to the function's name and returns the RPC server's response
func (c *RPCClient) GetLatestBlocks(limit uint32, includeTransactions bool) (*appmessage.GetLatestBlocksResponseMessage, error) {
	err := c.outgoingRoute().Enqueue(&appmessage.GetLatestBlocksRequestMessage{Limit: limit, IncludeTransactions: includeTransactions})
	if err != nil {
		return nil, err
	}
	response, err := c.route(appmessage.CmdGetLatestBlocksResponseMessage).DequeueWithTimeout(c.getTimeout())
	if err != nil {
		return nil, err
	}
	typedResponse := response.(*appmessage.GetLatestBlocksResponseMessage)
	if typedResponse.Error != nil {
		return nil, c.convertRPCError(typedResponse.Error)
	}
	return typedResponse, nil
}
