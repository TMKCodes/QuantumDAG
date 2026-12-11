package rpchandlers

import (
	"github.com/QuantumDAG/GDAG/v2/app/appmessage"
	"github.com/QuantumDAG/GDAG/v2/app/rpc/rpccontext"
	"github.com/QuantumDAG/GDAG/v2/infrastructure/network/netadapter/router"
)

// HandleNotifyNewBlockTemplate handles the respectively named RPC command
func HandleNotifyNewBlockTemplate(context *rpccontext.Context, router *router.Router, _ appmessage.Message) (appmessage.Message, error) {
	listener, err := context.NotificationManager.Listener(router)
	if err != nil {
		return nil, err
	}
	listener.PropagateNewBlockTemplateNotifications()

	response := appmessage.NewNotifyNewBlockTemplateResponseMessage()
	return response, nil
}
