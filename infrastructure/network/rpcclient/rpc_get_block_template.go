package rpcclient

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

// ErrNodeIsInIBD is returned when the node refuses a template request during IBD.
var ErrNodeIsInIBD = errors.New(appmessage.RejectReasonIsInIBD.String())

// GetBlockTemplate sends an RPC request respective to the function's name and returns the RPC server's response
func (c *RPCClient) GetBlockTemplate(miningAddress, extraData string) (*appmessage.GetBlockTemplateResponseMessage, error) {
	err := c.outgoingRoute().Enqueue(appmessage.NewGetBlockTemplateRequestMessage(miningAddress, extraData))
	if err != nil {
		return nil, err
	}
	response, err := c.route(appmessage.CmdGetBlockTemplateResponseMessage).DequeueWithTimeout(c.getTimeout())
	if err != nil {
		return nil, err
	}
	getBlockTemplateResponse := response.(*appmessage.GetBlockTemplateResponseMessage)
	if getBlockTemplateResponse.Error != nil {
		return nil, getBlockTemplateRPCError(getBlockTemplateResponse.Error)
	}
	return getBlockTemplateResponse, nil
}

func getBlockTemplateRPCError(rpcError *appmessage.RPCError) error {
	if rpcError.Message == ErrNodeIsInIBD.Error() {
		return ErrNodeIsInIBD
	}
	return errors.Wrap(ErrRPC, rpcError.Message)
}
