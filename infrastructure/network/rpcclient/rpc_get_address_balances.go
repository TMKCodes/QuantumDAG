package rpcclient

import "github.com/QuantumDAG/QDAG/v2/app/appmessage"

// GetAddressBalances sends an RPC request respective to the function's name and returns the RPC server's response
func (c *RPCClient) GetAddressBalances(offset uint32, limit uint32) (*appmessage.GetAddressBalancesResponseMessage, error) {
	err := c.outgoingRoute().Enqueue(&appmessage.GetAddressBalancesRequestMessage{Offset: offset, Limit: limit})
	if err != nil {
		return nil, err
	}
	response, err := c.route(appmessage.CmdGetAddressBalancesResponseMessage).DequeueWithTimeout(c.getTimeout())
	if err != nil {
		return nil, err
	}
	typedResponse := response.(*appmessage.GetAddressBalancesResponseMessage)
	if typedResponse.Error != nil {
		return nil, c.convertRPCError(typedResponse.Error)
	}
	return typedResponse, nil
}
