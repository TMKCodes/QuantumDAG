package rpchandlers

import (
	"github.com/QuantumDAG/GDAG/v2/app/appmessage"
	"github.com/QuantumDAG/GDAG/v2/app/rpc/rpccontext"
	"github.com/QuantumDAG/GDAG/v2/infrastructure/network/netadapter/router"
)

// HandleGetHeaders handles the respectively named RPC command
func HandleGetHeaders(_ *rpccontext.Context, _ *router.Router, _ appmessage.Message) (appmessage.Message, error) {
	response := &appmessage.GetHeadersResponseMessage{}
	response.Error = appmessage.RPCErrorf("not implemented")
	return response, nil
}
