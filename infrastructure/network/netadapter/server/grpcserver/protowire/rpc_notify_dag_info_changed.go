package protowire

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func (x *QDAGMessage_NotifyDagInfoChangedRequest) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.NotifyDagInfoChangedRequest == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_NotifyDagInfoChangedRequest is nil")
	}
	return &appmessage.NotifyDagInfoChangedRequestMessage{}, nil
}

func (x *QDAGMessage_NotifyDagInfoChangedRequest) fromAppMessage(_ *appmessage.NotifyDagInfoChangedRequestMessage) error {
	x.NotifyDagInfoChangedRequest = &NotifyDagInfoChangedRequestMessage{}
	return nil
}

func (x *QDAGMessage_NotifyDagInfoChangedResponse) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.NotifyDagInfoChangedResponse == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_NotifyDagInfoChangedResponse is nil")
	}
	response := x.NotifyDagInfoChangedResponse
	rpcErr, err := response.Error.toAppMessage()
	// Error is an optional field
	if err != nil && !errors.Is(err, errorNil) {
		return nil, err
	}
	return &appmessage.NotifyDagInfoChangedResponseMessage{
		Error: rpcErr,
	}, nil
}

func (x *QDAGMessage_NotifyDagInfoChangedResponse) fromAppMessage(message *appmessage.NotifyDagInfoChangedResponseMessage) error {
	var rpcErr *RPCError
	if message.Error != nil {
		rpcErr = &RPCError{Message: message.Error.Message}
	}
	x.NotifyDagInfoChangedResponse = &NotifyDagInfoChangedResponseMessage{
		Error: rpcErr,
	}
	return nil
}

func (x *QDAGMessage_DagInfoChangedNotification) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.DagInfoChangedNotification == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_DagInfoChangedNotification is nil")
	}
	notification := x.DagInfoChangedNotification
	dagInfo, err := notification.DagInfo.toAppMessage()
	if err != nil {
		return nil, err
	}
	return &appmessage.DagInfoChangedNotificationMessage{
		DAGInfo:                        dagInfo.(*appmessage.GetBlockDAGInfoResponseMessage),
		VirtualSelectedParentBlueScore: notification.VirtualSelectedParentBlueScore,
		HasCirculatingSompi:            notification.HasCirculatingSompi,
		CirculatingSompi:               notification.CirculatingSompi,
	}, nil
}

func (x *QDAGMessage_DagInfoChangedNotification) fromAppMessage(message *appmessage.DagInfoChangedNotificationMessage) error {
	dagInfo := &QDAGMessage_GetBlockDagInfoResponse{}
	if err := dagInfo.fromAppMessage(message.DAGInfo); err != nil {
		return err
	}
	x.DagInfoChangedNotification = &DagInfoChangedNotificationMessage{
		DagInfo:                        dagInfo.GetBlockDagInfoResponse,
		VirtualSelectedParentBlueScore: message.VirtualSelectedParentBlueScore,
		HasCirculatingSompi:            message.HasCirculatingSompi,
		CirculatingSompi:               message.CirculatingSompi,
	}
	return nil
}
