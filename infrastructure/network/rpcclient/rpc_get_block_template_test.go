package rpcclient

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/pkg/errors"
)

func TestGetBlockTemplateRPCErrorIdentifiesIBD(t *testing.T) {
	err := getBlockTemplateRPCError(appmessage.RPCErrorf("%s", appmessage.RejectReasonIsInIBD.String()))
	if !errors.Is(err, ErrNodeIsInIBD) {
		t.Fatalf("got %v, want ErrNodeIsInIBD", err)
	}

	err = getBlockTemplateRPCError(appmessage.RPCErrorf("some other error"))
	if errors.Is(err, ErrNodeIsInIBD) || !errors.Is(err, ErrRPC) {
		t.Fatalf("got %v, want a generic RPC error", err)
	}
}
