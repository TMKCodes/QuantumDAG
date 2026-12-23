package rpcclient

import "github.com/QuantumDAG/QDAG/v2/app/appmessage"

// GetPruningPointUTXOs sends an RPC request respective to the function's name and returns the RPC server's response
func (c *RPCClient) GetPruningPointUTXOs(pruningPointHash string, fromOutpoint *appmessage.RPCOutpoint, limit uint32) (*appmessage.GetPruningPointUTXOsResponseMessage, error) {
	err := c.outgoingRoute().Enqueue(appmessage.NewGetPruningPointUTXOsRequestMessage(pruningPointHash, fromOutpoint, limit))
	if err != nil {
		return nil, err
	}
	response, err := c.route(appmessage.CmdGetPruningPointUTXOsResponseMessage).DequeueWithTimeout(c.getTimeout())
	if err != nil {
		return nil, err
	}
	typedResponse := response.(*appmessage.GetPruningPointUTXOsResponseMessage)
	if typedResponse.Error != nil {
		return nil, c.convertRPCError(typedResponse.Error)
	}
	return typedResponse, nil
}
