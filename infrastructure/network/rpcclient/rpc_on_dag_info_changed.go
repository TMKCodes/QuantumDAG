package rpcclient

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
)

// RegisterForDagInfoChangedNotifications sends an RPC request respective to the function's
// name and returns the RPC server's response. Additionally, it starts listening for the appropriate notification
// using the given handler function
// A later call replaces the handler, and the client registers again after a reconnect.
func (c *RPCClient) RegisterForDagInfoChangedNotifications(
	onDagInfoChanged func(notification *appmessage.DagInfoChangedNotificationMessage),
) error {
	return c.registerForNotifications(appmessage.CmdNotifyDagInfoChangedRequestMessage,
		appmessage.CmdNotifyDagInfoChangedResponseMessage, func(router *rpcRouter) error {
			err := router.outgoingRoute().Enqueue(&appmessage.NotifyDagInfoChangedRequestMessage{})
			if err != nil {
				return err
			}
			response, err := router.routes[appmessage.CmdNotifyDagInfoChangedResponseMessage].DequeueWithTimeout(c.getTimeout())
			if err != nil {
				return err
			}
			notifyDagInfoChangedResponse := response.(*appmessage.NotifyDagInfoChangedResponseMessage)
			if notifyDagInfoChangedResponse.Error != nil {
				return c.convertRPCError(notifyDagInfoChangedResponse.Error)
			}
			return nil
		}, notificationHandlers{
			appmessage.CmdDagInfoChangedNotificationMessage: func(notification appmessage.Message) {
				onDagInfoChanged(notification.(*appmessage.DagInfoChangedNotificationMessage))
			},
		})
}
