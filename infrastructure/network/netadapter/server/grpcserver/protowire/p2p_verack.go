package protowire

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func (x *QDAGMessage_Verack) toAppMessage() (appmessage.Message, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_Verack is nil")
	}
	return &appmessage.MsgVerAck{}, nil
}

func (x *QDAGMessage_Verack) fromAppMessage(_ *appmessage.MsgVerAck) error {
	return nil
}
