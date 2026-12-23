package explorer

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/server/grpcserver/protowire"
	"google.golang.org/protobuf/proto"
)

func newStaging() *model.StagingArea { return model.NewStagingArea() }

// overTheWire returns the message as the other side of a connection gets it.
func overTheWire(t *testing.T, message appmessage.Message) appmessage.Message {
	t.Helper()
	sent, err := protowire.FromAppMessage(message)
	if err != nil {
		t.Fatalf("FromAppMessage: %+v", err)
	}
	data, err := proto.Marshal(sent)
	if err != nil {
		t.Fatalf("Marshal: %+v", err)
	}
	received := &protowire.QDAGMessage{}
	if err := proto.Unmarshal(data, received); err != nil {
		t.Fatalf("Unmarshal: %+v", err)
	}
	result, err := received.ToAppMessage()
	if err != nil {
		t.Fatalf("ToAppMessage: %+v", err)
	}
	return result
}
