package protowire

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func (x *QDAGMessage_Ready) toAppMessage() (appmessage.Message, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_Ready is nil")
	}
	return &appmessage.MsgReady{}, nil
}

func (x *QDAGMessage_Ready) fromAppMessage(_ *appmessage.MsgReady) error {
	return nil
}
