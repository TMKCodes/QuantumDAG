package main

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/QuantumDAG/GDAG/v2/infrastructure/network/netadapter/server/grpcserver/protowire"
)

var commandTypes = []reflect.Type{
	reflect.TypeFor[protowire.GDAGMessage_AddPeerRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetConnectedPeerInfoRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetPeerAddressesRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetCurrentNetworkRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetInfoRequest](),

	reflect.TypeFor[protowire.GDAGMessage_GetBlockRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetBlockByTransactionIdRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetTransactionStatusRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetBlocksRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetHeadersRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetBlockCountRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetBlockDagInfoRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetSelectedTipHashRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetVirtualSelectedParentBlueScoreRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetVirtualSelectedParentChainFromBlockRequest](),
	reflect.TypeFor[protowire.GDAGMessage_ResolveFinalityConflictRequest](),
	reflect.TypeFor[protowire.GDAGMessage_EstimateNetworkHashesPerSecondRequest](),

	reflect.TypeFor[protowire.GDAGMessage_GetBlockTemplateRequest](),
	reflect.TypeFor[protowire.GDAGMessage_SubmitBlockRequest](),

	reflect.TypeFor[protowire.GDAGMessage_GetMempoolEntryRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetMempoolEntriesRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetMempoolEntriesByAddressesRequest](),

	reflect.TypeFor[protowire.GDAGMessage_SubmitTransactionRequest](),

	reflect.TypeFor[protowire.GDAGMessage_GetUtxosByAddressesRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetWalletUtxosRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetBalanceByAddressRequest](),
	reflect.TypeFor[protowire.GDAGMessage_GetCoinSupplyRequest](),

	reflect.TypeFor[protowire.GDAGMessage_BanRequest](),
	reflect.TypeFor[protowire.GDAGMessage_UnbanRequest](),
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
