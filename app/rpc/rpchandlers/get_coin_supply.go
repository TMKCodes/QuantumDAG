package rpchandlers

import (
	"github.com/QuantumDAG/QDAG/app/appmessage"
	"github.com/QuantumDAG/QDAG/app/rpc/rpccontext"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/domain/utxoindex"
	"github.com/QuantumDAG/QDAG/infrastructure/network/netadapter/router"
	"github.com/pkg/errors"
)

// HandleGetCoinSupply handles the respectively named RPC command
func HandleGetCoinSupply(context *rpccontext.Context, _ *router.Router, _ appmessage.Message) (appmessage.Message, error) {
	if !context.Config.UTXOIndex {
		errorMessage := &appmessage.GetCoinSupplyResponseMessage{}
		errorMessage.Error = appmessage.RPCErrorf("Method unavailable when qdag is run without --utxoindex")
		return errorMessage, nil
	}

	circulatingSompiSupply, err := context.UTXOIndex.GetCirculatingSompiSupply()
	if err != nil {
		if errors.Is(err, utxoindex.ErrUTXOIndexSyncing) {
			errorMessage := &appmessage.GetCoinSupplyResponseMessage{}
			errorMessage.Error = appmessage.RPCErrorf("UTXO index is resyncing after a pruning-point update; retry shortly")
			return errorMessage, nil
		}
		return nil, err
	}

	response := appmessage.NewGetCoinSupplyResponseMessage(
		constants.MaxSompi,
		circulatingSompiSupply,
	)

	return response, nil
}
