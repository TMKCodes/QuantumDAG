package rpcclient

import "github.com/QuantumDAG/QDAG/v2/app/appmessage"

// GetTransactions sends an RPC request respective to the function's name and returns the RPC server's response
func (c *RPCClient) GetTransactions(request *appmessage.GetTransactionsRequestMessage) (*appmessage.GetTransactionsResponseMessage, error) {
	err := c.outgoingRoute().Enqueue(request)
	if err != nil {
		return nil, err
	}
	response, err := c.route(appmessage.CmdGetTransactionsResponseMessage).DequeueWithTimeout(c.getTimeout())
	if err != nil {
		return nil, err
	}
	typedResponse := response.(*appmessage.GetTransactionsResponseMessage)
	if typedResponse.Error != nil {
		return nil, c.convertRPCError(typedResponse.Error)
	}
	return typedResponse, nil
}
