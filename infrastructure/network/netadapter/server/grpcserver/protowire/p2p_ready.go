package protowire

import (
	"github.com/QuantumDAG/GDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func (x *GDAGMessage_Ready) toAppMessage() (appmessage.Message, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "GDAGMessage_Ready is nil")
	}
	return &appmessage.MsgReady{}, nil
}

func (x *GDAGMessage_Ready) fromAppMessage(_ *appmessage.MsgReady) error {
	return nil
}
