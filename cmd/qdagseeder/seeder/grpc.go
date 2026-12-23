package seeder

import (
	"context"
	"net"
	"time"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/dnsseed/pb"
	"github.com/pkg/errors"
	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"
)

const (
	// maxGRPCPeers is how many nodes one gRPC answer holds.
	maxGRPCPeers = 100
	// maxGRPCRequestSize is far above a real request, which is a subnetwork ID and a flag.
	maxGRPCRequestSize = 4 * 1024
	// maxGRPCConnectionAge closes connections that clients leave open. A node asks once and disconnects.
	maxGRPCConnectionAge = time.Minute
)

type peerService struct {
	pb.UnimplementedPeerServiceServer
	book *addressBook
}

// GetPeersList answers with nodes chosen at random.
func (s *peerService) GetPeersList(_ context.Context, request *pb.GetPeersListRequest) (*pb.GetPeersListResponse, error) {
	response := &pb.GetPeersListResponse{}
	if len(request.SubnetworkID) != 0 && !request.IncludeAllSubnetworks {
		// Every node the crawler finds is a full node; no network enables subnetworks.
		return response, nil
	}
	now := time.Now()
	for _, ip := range pick(s.book.good(now, true, true), maxGRPCPeers) {
		response.Addresses = append(response.Addresses, &pb.NetAddress{
			Timestamp: now.UnixMilli(), IP: ip.AsSlice(), Port: uint32(s.book.defaultPort),
		})
	}
	return response, nil
}

func (s *Seeder) startGRPC(listen string) error {
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return errors.Wrap(err, "could not listen for gRPC")
	}
	s.grpcAddr = listener.Addr()
	s.grpcServer = grpc.NewServer(
		grpc.MaxRecvMsgSize(maxGRPCRequestSize),
		grpc.MaxConcurrentStreams(4),
		grpc.ConnectionTimeout(10*time.Second),
		grpc.KeepaliveParams(keepalive.ServerParameters{
			MaxConnectionAge: maxGRPCConnectionAge, MaxConnectionAgeGrace: 10 * time.Second,
		}))
	pb.RegisterPeerServiceServer(s.grpcServer, &peerService{book: s.book})
	s.run("grpc", func() {
		if err := s.grpcServer.Serve(listener); err != nil && s.ctx.Err() == nil {
			s.log.Errorf("The gRPC server stopped: %s", err)
		}
	})
	return nil
}
