package server

import (
	"context"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/pb"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
)

func (s *server) Shutdown(_ context.Context, _ *pb.ShutdownRequest) (*pb.ShutdownResponse, error) {
	s.lock.Lock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "shutdown.Shutdown.s.lock.Lock")
	defer _lockTiming1()
	defer s.lock.Unlock()
	// Calls are serialized by s.lock and this is the only place that closes s.shutdown, so checking first
	// is enough. Closing unconditionally panicked on a repeated request, and the gRPC server does not
	// recover handler panics.
	select {
	case <-s.shutdown:
	default:
		close(s.shutdown)
	}
	return &pb.ShutdownResponse{}, nil
}
