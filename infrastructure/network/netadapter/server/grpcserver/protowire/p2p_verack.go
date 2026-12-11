package protowire

import (
	"github.com/QuantumDAG/GDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func (x *GDAGMessage_Verack) toAppMessage() (appmessage.Message, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "GDAGMessage_Verack is nil")
	}
	return &appmessage.MsgVerAck{}, nil
}

func (x *GDAGMessage_Verack) fromAppMessage(_ *appmessage.MsgVerAck) error {
	return nil
}
