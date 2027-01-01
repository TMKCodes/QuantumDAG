package rpchandlers

import (
	"github.com/QuantumDAG/QDAG/app/appmessage"
	"github.com/QuantumDAG/QDAG/app/rpc/rpccontext"
	"github.com/QuantumDAG/QDAG/infrastructure/network/netadapter/router"
)

// HandleNotifyDagInfoChanged handles the respectively named RPC command
func HandleNotifyDagInfoChanged(context *rpccontext.Context, router *router.Router, _ appmessage.Message) (appmessage.Message, error) {
	listener, err := context.NotificationManager.Listener(router)
	if err != nil {
		return nil, err
	}
	listener.PropagateDagInfoChangedNotifications()

	return &appmessage.NotifyDagInfoChangedResponseMessage{}, nil
}
