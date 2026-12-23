package rpchandlers

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/app/rpc/rpccontext"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
)

// HandleGetCurrentNetwork handles the respectively named RPC command
func HandleGetCurrentNetwork(context *rpccontext.Context, _ *router.Router, _ appmessage.Message) (appmessage.Message, error) {
	params := context.Config.ActiveNetParams
	currentNetwork := params.Net.String()
	if params.Definition != nil {
		// The magic number of a network that is not built in has no name.
		currentNetwork = params.Name
	}
	response := appmessage.NewGetCurrentNetworkResponseMessage(currentNetwork)
	return response, nil
}
