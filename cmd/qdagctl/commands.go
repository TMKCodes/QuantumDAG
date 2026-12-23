package main

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/server/grpcserver/protowire"
)

var commandTypes = []reflect.Type{
	reflect.TypeFor[protowire.QDAGMessage_AddPeerRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetConnectedPeerInfoRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetPeerAddressesRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetCurrentNetworkRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetInfoRequest](),

	reflect.TypeFor[protowire.QDAGMessage_GetBlockRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetBlockByTransactionIdRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetTransactionStatusRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetBlocksRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetHeadersRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetBlockCountRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetBlockDagInfoRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetSelectedTipHashRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetVirtualSelectedParentBlueScoreRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetVirtualSelectedParentChainFromBlockRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetChainUpdatesRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetLatestBlocksRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetBlocksByBlueScoreRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetTransactionsRequest](),
	reflect.TypeFor[protowire.QDAGMessage_ResolveFinalityConflictRequest](),
	reflect.TypeFor[protowire.QDAGMessage_EstimateNetworkHashesPerSecondRequest](),

	reflect.TypeFor[protowire.QDAGMessage_GetBlockTemplateRequest](),
	reflect.TypeFor[protowire.QDAGMessage_SubmitBlockRequest](),

	reflect.TypeFor[protowire.QDAGMessage_GetMempoolEntryRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetMempoolEntriesRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetMempoolEntriesByAddressesRequest](),

	reflect.TypeFor[protowire.QDAGMessage_SubmitTransactionRequest](),

	reflect.TypeFor[protowire.QDAGMessage_GetUtxosByAddressesRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetWalletUtxosRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetBalanceByAddressRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetCoinSupplyRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetAddressBalancesRequest](),
	reflect.TypeFor[protowire.QDAGMessage_GetBlockRewardRequest](),

	reflect.TypeFor[protowire.QDAGMessage_BanRequest](),
	reflect.TypeFor[protowire.QDAGMessage_UnbanRequest](),
}

type commandDescription struct {
	name       string
	parameters []*parameterDescription
	typeof     reflect.Type
}

type parameterDescription struct {
	name   string
	typeof reflect.Type
}

func commandDescriptions() []*commandDescription {
	commandDescriptions := make([]*commandDescription, len(commandTypes))

	for i, commandTypeWrapped := range commandTypes {
		commandType := unwrapCommandType(commandTypeWrapped)

		name := strings.TrimSuffix(commandType.Name(), "RequestMessage")
		numFields := commandType.NumField()

		var parameters []*parameterDescription
		for i := range numFields {
			field := commandType.Field(i)

			if !isFieldExported(field) {
				continue
			}

			parameters = append(parameters, &parameterDescription{
				name:   field.Name,
				typeof: field.Type,
			})
		}
		commandDescriptions[i] = &commandDescription{
			name:       name,
			parameters: parameters,
			typeof:     commandTypeWrapped,
		}
	}

	return commandDescriptions
}

func (cd *commandDescription) help() string {
	sb := &strings.Builder{}
	sb.WriteString(cd.name)
	for _, parameter := range cd.parameters {
		_, _ = fmt.Fprintf(sb, " [%s]", parameter.name)
	}
	return sb.String()
}
