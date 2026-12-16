package server

import (
	"context"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/pb"
)

func (s *server) Sign(_ context.Context, request *pb.SignRequest) (*pb.SignResponse, error) {
	s.lock.Lock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "sign.Sign.s.lock.Lock")
	defer _lockTiming1()
	defer s.lock.Unlock()

	signedTransactions, err := s.signTransactions(request.UnsignedTransactions, request.Password)
	if err != nil {
		return nil, err
	}
	return &pb.SignResponse{SignedTransactions: signedTransactions}, nil
}

func (s *server) signTransactions(unsignedTransactions [][]byte, password string) ([][]byte, error) {
	mnemonics, importedKeys, err := s.keysFile.DecryptSigningKeys(s.params, password)
	if err != nil {
		return nil, err
	}
	signedTransactions := make([][]byte, len(unsignedTransactions))
	for i, unsignedTransaction := range unsignedTransactions {
		signedTransaction, err := libqdagwallet.SignWithImportedKeys(s.params, mnemonics, importedKeys, unsignedTransaction, s.keysFile.ECDSA)
		if err != nil {
			return nil, err
		}
		signedTransactions[i] = signedTransaction
	}
	return signedTransactions, nil
}
