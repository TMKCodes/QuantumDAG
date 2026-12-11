package client

import (
	"context"
	"time"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/server"
	"github.com/pkg/errors"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	pb "github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/pb"
)

// Connect connects to qdagwalletd with a 2-second timeout.
// Fully compatible with gRPC Go v1.68+ and Go 1.24.
func Connect(address string) (pb.QdagwalletdClient, func(), error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	client, err := grpc.NewClient(
		address,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(
			grpc.MaxCallRecvMsgSize(server.MaxDaemonMsgSize),
		),
	)
	if err != nil {
		return nil, nil, errors.Wrap(err, "failed to initialize gRPC client")
	}

	// Force connection attempt with a no-op health check
	_ = client.Invoke(ctx, "/grpc.health.v1.Health/Check", &struct{}{}, &struct{}{})

	if ctx.Err() != nil {
		client.Close() // ignore error — we're failing anyway
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, nil, errors.New("qdagwallet daemon is not running — start it with `qdagwallet start-daemon`")
		}
		return nil, nil, errors.Wrap(ctx.Err(), "connection timeout")
	}

	return pb.NewQdagwalletdClient(client), func() {
		_ = client.Close() // ignore error in cleanup
	}, nil
}
