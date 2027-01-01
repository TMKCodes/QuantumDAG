package rpchandlers

import (
	"github.com/QuantumDAG/QDAG/app/appmessage"
	"github.com/QuantumDAG/QDAG/app/rpc/rpccontext"
	"github.com/QuantumDAG/QDAG/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/infrastructure/network/netadapter/router"
	"github.com/pkg/errors"
)

const (
	defaultPruningPointUTXOsLimit = 1000
	maxPruningPointUTXOsLimit     = 10_000
)

// HandleGetPruningPointUTXOs handles the respectively named RPC command
func HandleGetPruningPointUTXOs(context *rpccontext.Context, _ *router.Router, request appmessage.Message) (appmessage.Message, error) {
	getPruningPointUTXOsRequest := request.(*appmessage.GetPruningPointUTXOsRequestMessage)
	errorResponse := func(format string, args ...any) (appmessage.Message, error) {
		return &appmessage.GetPruningPointUTXOsResponseMessage{Error: appmessage.RPCErrorf(format, args...)}, nil
	}

	pruningPoint, err := externalapi.NewDomainHashFromString(getPruningPointUTXOsRequest.PruningPointHash)
	if err != nil {
		return errorResponse("Could not parse pruningPointHash: %s", err)
	}
	var fromOutpoint *externalapi.DomainOutpoint
	if getPruningPointUTXOsRequest.FromOutpoint != nil {
		fromOutpoint, err = appmessage.RPCOutpointToDomainOutpoint(getPruningPointUTXOsRequest.FromOutpoint)
		if err != nil {
			return errorResponse("Could not parse fromOutpoint: %s", err)
		}
	}
	limit := int(min(getPruningPointUTXOsRequest.Limit, maxPruningPointUTXOsLimit))
	if limit == 0 {
		limit = defaultPruningPointUTXOsLimit
	}

	pairs, err := context.Domain.Consensus().GetPruningPointUTXOs(pruningPoint, fromOutpoint, limit)
	if errors.Is(err, ruleerrors.ErrWrongPruningPointHash) {
		return &appmessage.GetPruningPointUTXOsResponseMessage{PruningPointChanged: true}, nil
	}
	if err != nil {
		return errorResponse("Could not read the UTXO set of pruning point %s: %s", pruningPoint, err)
	}
	return &appmessage.GetPruningPointUTXOsResponseMessage{
		Entries: appmessage.DomainOutpointAndUTXOEntryPairsToOutpointAndUTXOEntryPairs(pairs),
		IsLast:  len(pairs) < limit,
	}, nil
}
