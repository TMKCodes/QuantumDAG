package server

import (
	"context"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/pb"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/util"
)

func (s *server) GetExternalSpendableUTXOs(ctx context.Context, request *pb.GetExternalSpendableUTXOsRequest) (*pb.GetExternalSpendableUTXOsResponse, error) {
	address, err := util.DecodeAddress(request.Address, s.params.Prefix)
	if err != nil {
		return nil, err
	}
	// Wait for the shared DAG-info route before taking s.lock, as GetBalance does. A DAA score read before
	// the coins only leaves out coins that matured in between.
	dagInfoCtx, cancel := context.WithTimeout(ctx, maxAddressListingRPCTimeout)
	defer cancel()
	dagInfo, err := s.getBlockDAGInfo(dagInfoCtx)
	if err != nil {
		return nil, err
	}

	s.lock.RLock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "external_spendable_utxos.GetExternalSpendableUTXOs.s.lock.RLock")
	defer _lockTiming1()
	defer s.lock.RUnlock()

	externalUTXOs, err := s.rpcClient.GetUTXOsByAddresses([]string{request.Address}, 0)
	if err != nil {
		return nil, err
	}
	selectedUTXOs := s.selectExternalSpendableUTXOs(externalUTXOs, address, dagInfo.VirtualDAAScore)
	return &pb.GetExternalSpendableUTXOsResponse{
		Entries: selectedUTXOs,
	}, nil
}

func (s *server) selectExternalSpendableUTXOs(externalUTXOs *appmessage.GetUTXOsByAddressesResponseMessage, address util.Address,
	daaScore uint64,
) []*pb.UtxosByAddressesEntry {
	_, nativeMLDSA44 := address.(*util.AddressPublicKeyHashMLDSA44)
	trackedAddress := s.addressSet[address.String()]
	if (nativeMLDSA44 || (trackedAddress != nil && trackedAddress.mldsa44)) &&
		!libqdagwallet.MLDSA44Active(s.params, daaScore) {
		return nil
	}

	maturity := s.coinbaseMaturity

	// we do not make because we do not know size, because of unspendable utxos
	var selectedExternalUtxos []*pb.UtxosByAddressesEntry

	for _, entry := range externalUTXOs.Entries {
		if !isExternalUTXOSpendable(entry, daaScore, maturity) {
			continue
		}
		selectedExternalUtxos = append(selectedExternalUtxos, libqdagwallet.AppMessageUTXOToQdagwalletdUTXO(entry))
	}

	return selectedExternalUtxos
}

// isExternalUTXOSpendable applies the wallet's age rule (isInputSafelyAged) to a coin of an address the
// wallet does not hold the keys of, and skips coinbase outputs worth no more than their fee.
func isExternalUTXOSpendable(entry *appmessage.UTXOsByAddressesEntry, virtualDAAScore uint64, coinbaseMaturity uint64) bool {
	if entry.UTXOEntry.IsCoinbase && entry.UTXOEntry.Amount <= feePerInput {
		return false
	}
	return isInputSafelyAged(entry.UTXOEntry.BlockDAAScore, entry.UTXOEntry.IsCoinbase, coinbaseMaturity, virtualDAAScore)
}
