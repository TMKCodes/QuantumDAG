package rpchandlers

import (
	"encoding/hex"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/app/rpc/rpccontext"
	"github.com/QuantumDAG/QDAG/v2/domain/utxoindex"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
	"github.com/pkg/errors"
)

const (
	defaultAddressBalancesLimit = 100
	maxAddressBalancesLimit     = 10_000
)

// HandleGetAddressBalances handles the respectively named RPC command
func HandleGetAddressBalances(context *rpccontext.Context, _ *router.Router, request appmessage.Message) (appmessage.Message, error) {
	getAddressBalancesRequest := request.(*appmessage.GetAddressBalancesRequestMessage)
	errorResponse := func(format string, args ...any) (appmessage.Message, error) {
		return &appmessage.GetAddressBalancesResponseMessage{Error: appmessage.RPCErrorf(format, args...)}, nil
	}
	if !context.Config.UTXOIndex {
		return errorResponse("Method unavailable when qdag is run without --utxoindex")
	}

	all, err := context.AddressBalances()
	switch {
	case errors.Is(err, utxoindex.ErrUTXOIndexSyncing):
		return errorResponse("UTXO index is resyncing after a pruning-point update; retry shortly")
	case errors.Is(err, utxoindex.ErrBalancesAborted):
		return errorResponse("The node is shutting down")
	case err != nil:
		return nil, err
	}

	limit := getAddressBalancesRequest.Limit
	if limit == 0 {
		limit = defaultAddressBalancesLimit
	}
	start := min(uint64(getAddressBalancesRequest.Offset), uint64(len(all.Balances)))
	end := min(start+uint64(min(limit, maxAddressBalancesLimit)), uint64(len(all.Balances)))
	response := &appmessage.GetAddressBalancesResponseMessage{
		Entries:          make([]*appmessage.RPCAddressBalance, 0, end-start),
		AddressCount:     uint64(len(all.Balances)),
		CirculatingSompi: all.CirculatingSompi,
		Types:            all.Types,
		Timestamp:        all.Time.UnixMilli(),
	}
	for _, balance := range all.Balances[start:end] {
		response.Entries = append(response.Entries, &appmessage.RPCAddressBalance{
			Address: addressOfScript(context, balance.ScriptPublicKey),
			ScriptPublicKey: &appmessage.RPCScriptPublicKey{
				Version: balance.ScriptPublicKey.Version, Script: hex.EncodeToString(balance.ScriptPublicKey.Script),
			},
			Balance:   balance.Balance,
			UTXOCount: balance.UTXOCount,
		})
	}
	return response, nil
}
