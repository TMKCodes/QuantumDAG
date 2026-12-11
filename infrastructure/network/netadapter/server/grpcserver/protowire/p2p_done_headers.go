package protowire

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func (x *QDAGMessage_DoneHeaders) toAppMessage() (appmessage.Message, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_DoneHeaders is nil")
	}
	return &appmessage.MsgDoneHeaders{}, nil
}

func (x *QDAGMessage_DoneHeaders) fromAppMessage(_ *appmessage.MsgDoneHeaders) error {
	return nil
}
