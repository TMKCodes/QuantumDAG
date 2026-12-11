package server

import (
	"context"

	"github.com/QuantumDAG/GDAG/v2/cmd/gdagwallet/daemon/pb"
	"github.com/QuantumDAG/GDAG/v2/version"
)

func (s *server) GetVersion(_ context.Context, _ *pb.GetVersionRequest) (*pb.GetVersionResponse, error) {
	s.lock.RLock()
	defer s.lock.RUnlock()

	return &pb.GetVersionResponse{
		Version: version.Version(),
	}, nil
}
