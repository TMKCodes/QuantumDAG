package server

import (
	"context"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/pb"
	"github.com/QuantumDAG/QDAG/v2/version"
)

func (s *server) GetVersion(_ context.Context, _ *pb.GetVersionRequest) (*pb.GetVersionResponse, error) {
	s.lock.RLock()
	defer s.lock.RUnlock()

	return &pb.GetVersionResponse{
		Version: version.Version(),
	}, nil
}
