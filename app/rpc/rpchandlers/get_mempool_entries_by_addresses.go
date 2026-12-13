package rpchandlers

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/app/rpc/rpccontext"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	miningmanagermodel "github.com/QuantumDAG/QDAG/v2/domain/miningmanager/model"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
	"github.com/QuantumDAG/QDAG/v2/util"
)

// HandleGetMempoolEntriesByAddresses handles the respectively named RPC command
func HandleGetMempoolEntriesByAddresses(context *rpccontext.Context, _ *router.Router, request appmessage.Message) (appmessage.Message, error) {
	getMempoolEntriesByAddressesRequest := request.(*appmessage.GetMempoolEntriesByAddressesRequestMessage)

	scriptPublicKeys := make([]*externalapi.ScriptPublicKey, len(getMempoolEntriesByAddressesRequest.Addresses))
	for i, addressString := range getMempoolEntriesByAddressesRequest.Addresses {
		address, err := util.DecodeAddress(addressString, context.Config.NetParams().Prefix)
		if err != nil {
			errorMessage := &appmessage.GetMempoolEntriesByAddressesResponseMessage{}
			errorMessage.Error = appmessage.RPCErrorf("Could not decode address '%s': %s", addressString, err)
			return errorMessage, nil
		}
		scriptPublicKeys[i], err = txscript.PayToAddrScript(address)
		if err != nil {
			errorMessage := &appmessage.GetMempoolEntriesByAddressesResponseMessage{}
			errorMessage.Error = appmessage.RPCErrorf("Could not extract scriptPublicKey from address '%s': %s", addressString, err)
			return errorMessage, nil
		}
	}

	// The mempool finds the requested scripts' transactions in one pass and returns clones of them.
	inTransactionPool, inOrphanPool, err := context.Domain.MiningManager().GetTransactionsByScriptPublicKeys(scriptPublicKeys,
		!getMempoolEntriesByAddressesRequest.FilterTransactionPool, getMempoolEntriesByAddressesRequest.IncludeOrphanPool)
	if err != nil {
		return nil, err
	}

	mempoolEntriesByAddresses := make([]*appmessage.MempoolEntryByAddress, 0, len(getMempoolEntriesByAddressesRequest.Addresses))
	for i, addressString := range getMempoolEntriesByAddressesRequest.Addresses {
		sending := make([]*appmessage.MempoolEntry, 0, 2)
		receiving := make([]*appmessage.MempoolEntry, 0, 2)

		for _, pool := range []struct {
			transactions []miningmanagermodel.TransactionsByScriptPublicKey
			isOrphan     bool
		}{{inTransactionPool, false}, {inOrphanPool, true}} {
			if pool.transactions == nil {
				continue
			}
			sending, err = appendMempoolEntries(context, sending, pool.transactions[i].Sending, pool.isOrphan)
			if err != nil {
				return nil, err
			}
			receiving, err = appendMempoolEntries(context, receiving, pool.transactions[i].Receiving, pool.isOrphan)
			if err != nil {
				return nil, err
			}
		}

		if len(sending) > 0 || len(receiving) > 0 {
			mempoolEntriesByAddresses = append(
				mempoolEntriesByAddresses,
				&appmessage.MempoolEntryByAddress{
					Address:   addressString,
					Sending:   sending,
					Receiving: receiving,
				},
			)
		}
	}

	return appmessage.NewGetMempoolEntriesByAddressesResponseMessage(mempoolEntriesByAddresses), nil
}

func appendMempoolEntries(context *rpccontext.Context, entries []*appmessage.MempoolEntry,
	transactions []*externalapi.DomainTransaction, isOrphan bool,
) ([]*appmessage.MempoolEntry, error) {
	for _, transaction := range transactions {
		rpcTransaction := appmessage.DomainTransactionToRPCTransaction(transaction)
		err := context.PopulateTransactionWithVerboseData(rpcTransaction, transaction, nil)
		if err != nil {
			return nil, err
		}
		entries = append(entries, &appmessage.MempoolEntry{
			Fee:         transaction.LoadFee(),
			Transaction: rpcTransaction,
			IsOrphan:    isOrphan,
		})
	}
	return entries, nil
}
