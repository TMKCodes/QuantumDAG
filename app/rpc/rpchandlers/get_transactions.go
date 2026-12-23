package rpchandlers

import (
	"encoding/hex"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/app/rpc/rpccontext"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionid"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
	"github.com/QuantumDAG/QDAG/v2/util"
	"github.com/pkg/errors"
)

const (
	defaultTransactionsLimit = 100
	maxTransactionsLimit     = 1000
	maxTransactionFilters    = 1000
	// transactionsSearchTime is how long one request may search. The client asks again to go on.
	transactionsSearchTime = time.Second
	transactionsByteBudget = 16 << 20
)

// transactionFilter says which transactions a client wants. The zero value takes all.
type transactionFilter struct {
	ids              map[externalapi.DomainTransactionID]struct{}
	scripts          map[string]struct{}
	excludeCoinbases bool
}

func scriptFilterKey(scriptPublicKey *externalapi.ScriptPublicKey) string {
	return string([]byte{byte(scriptPublicKey.Version), byte(scriptPublicKey.Version >> 8)}) + string(scriptPublicKey.Script)
}

func (f *transactionFilter) matches(acceptance *externalapi.TransactionAcceptanceData) bool {
	transaction := acceptance.Transaction
	if !acceptance.IsAccepted || f.excludeCoinbases && isCoinbaseTransaction(transaction) {
		return false
	}
	if f.ids == nil && f.scripts == nil {
		return true
	}
	if _, ok := f.ids[*consensushashing.TransactionID(transaction)]; ok {
		return true
	}
	if f.scripts == nil {
		return false
	}
	for _, output := range transaction.Outputs {
		if _, ok := f.scripts[scriptFilterKey(output.ScriptPublicKey)]; ok {
			return true
		}
	}
	for _, entry := range acceptance.TransactionInputUTXOEntries {
		if entry == nil {
			continue
		}
		if _, ok := f.scripts[scriptFilterKey(entry.ScriptPublicKey())]; ok {
			return true
		}
	}
	return false
}

func newTransactionFilter(context *rpccontext.Context, request *appmessage.GetTransactionsRequestMessage) (*transactionFilter, error) {
	filter := &transactionFilter{excludeCoinbases: request.ExcludeCoinbases}
	if len(request.TransactionIDs)+len(request.Addresses) > maxTransactionFilters {
		return nil, errors.Errorf("at most %d transaction IDs and addresses can be searched at once", maxTransactionFilters)
	}
	if len(request.TransactionIDs) > 0 {
		filter.ids = make(map[externalapi.DomainTransactionID]struct{}, len(request.TransactionIDs))
	}
	for _, text := range request.TransactionIDs {
		id, err := transactionid.FromString(text)
		if err != nil {
			return nil, errors.Wrapf(err, "%q is not a transaction ID", text)
		}
		filter.ids[*id] = struct{}{}
	}
	if len(request.Addresses) > 0 {
		filter.scripts = make(map[string]struct{}, len(request.Addresses))
	}
	for _, text := range request.Addresses {
		address, err := util.DecodeAddress(text, context.Config.ActiveNetParams.Prefix)
		if err != nil {
			return nil, errors.Wrapf(err, "%q is not an address", text)
		}
		script, err := txscript.PayToAddrScript(address)
		if err != nil {
			return nil, errors.Wrapf(err, "%q cannot be paid", text)
		}
		filter.scripts[scriptFilterKey(script)] = struct{}{}
	}
	return filter, nil
}

// HandleGetTransactions handles the respectively named RPC command
func HandleGetTransactions(context *rpccontext.Context, _ *router.Router, request appmessage.Message) (appmessage.Message, error) {
	getTransactionsRequest := request.(*appmessage.GetTransactionsRequestMessage)
	errorResponse := func(format string, args ...any) (appmessage.Message, error) {
		return &appmessage.GetTransactionsResponseMessage{Error: appmessage.RPCErrorf(format, args...)}, nil
	}
	filter, err := newTransactionFilter(context, getTransactionsRequest)
	if err != nil {
		return errorResponse("%s", err)
	}
	limit := getTransactionsRequest.Limit
	if limit == 0 {
		limit = defaultTransactionsLimit
	}
	limit = min(limit, maxTransactionsLimit)

	consensus := context.Domain.Consensus()
	tip, err := consensus.GetVirtualSelectedParent()
	if err != nil {
		return nil, err
	}
	tipInfo, err := consensus.GetBlockInfo(tip)
	if err != nil {
		return nil, err
	}

	response := &appmessage.GetTransactionsResponseMessage{}
	current := tip
	if getTransactionsRequest.StartHash == "" {
		response.Entries, err = mempoolTransactions(context, filter)
		if err != nil {
			return nil, err
		}
	} else {
		current, err = externalapi.NewDomainHashFromString(getTransactionsRequest.StartHash)
		if err != nil {
			return errorResponse("Could not parse startHash: %s", err)
		}
		info, err := consensus.GetBlockInfo(current)
		if err != nil {
			return nil, err
		}
		if !info.HasBody() {
			return errorResponse("startHash %s is unknown or was pruned", current)
		}
		// After a reorganization, the search goes on where the two chains meet.
		for {
			isChainBlock, err := consensus.IsChainBlock(current)
			if err != nil {
				return errorResponse("Could not walk down from startHash: %s", err)
			}
			if isChainBlock {
				break
			}
			info, err := consensus.GetBlockInfo(current)
			if err != nil {
				return nil, err
			}
			current = info.SelectedParent
		}
	}

	pruningPoint, err := consensus.PruningPoint()
	if err != nil {
		return nil, err
	}
	isSearchingIDs := filter.ids != nil && filter.scripts == nil
	remainingIDs := len(filter.ids)
	for _, entry := range response.Entries {
		if entry.IsInMempool {
			remainingIDs--
		}
	}
	size := 0
	for deadline := time.Now().Add(transactionsSearchTime); ; {
		if isSearchingIDs && remainingIDs <= 0 {
			return response, nil
		}
		if len(response.Entries) >= int(limit) || size >= transactionsByteBudget || time.Now().After(deadline) || context.IsStopping.Load() {
			response.NextStartHash = current.String()
			return response, nil
		}
		if current.Equal(pruningPoint) {
			// What it merged is below it, and pruned.
			return response, nil
		}
		info, err := consensus.GetBlockInfo(current)
		if err != nil {
			return nil, err
		}
		entries, entriesSize, err := acceptedTransactions(context, current, tipInfo.BlueScore, info.BlueScore, filter)
		if err != nil {
			if database.IsNotFoundError(err) {
				// The pruning point moved up past this block meanwhile
				return response, nil
			}
			return nil, err
		}
		response.Entries = append(response.Entries, entries...)
		remainingIDs -= len(entries)
		size += entriesSize
		current = info.SelectedParent
	}
}

// acceptedTransactions returns the transactions the chain block accepted that match the filter.
func acceptedTransactions(context *rpccontext.Context, chainBlock *externalapi.DomainHash, tipBlueScore, blueScore uint64,
	filter *transactionFilter,
) (entries []*appmessage.RPCTransactionEntry, size int, err error) {
	consensus := context.Domain.Consensus()
	acceptanceData, err := consensus.GetBlockAcceptanceData(chainBlock)
	if err != nil {
		return nil, 0, err
	}
	var chainBlockHeader externalapi.BlockHeader
	for _, blockAcceptanceData := range acceptanceData {
		var header externalapi.BlockHeader
		for _, acceptance := range blockAcceptanceData.TransactionAcceptanceData {
			if !filter.matches(acceptance) {
				continue
			}
			if chainBlockHeader == nil {
				chainBlockHeader, err = consensus.GetBlockHeader(chainBlock)
				if err != nil {
					return nil, 0, err
				}
			}
			if header == nil {
				header, err = consensus.GetBlockHeader(blockAcceptanceData.BlockHash)
				if err != nil {
					return nil, 0, err
				}
			}
			transaction := appmessage.DomainTransactionToRPCTransaction(acceptance.Transaction)
			err = context.PopulateTransactionWithVerboseData(transaction, acceptance.Transaction, header)
			if err != nil {
				return nil, 0, err
			}
			entries = append(entries, &appmessage.RPCTransactionEntry{
				Transaction:             transaction,
				Fee:                     acceptance.Fee,
				IsCoinbase:              isCoinbaseTransaction(acceptance.Transaction),
				AcceptingBlockHash:      chainBlock.String(),
				AcceptingBlockBlueScore: blueScore,
				AcceptingBlockTimestamp: chainBlockHeader.TimeInMilliseconds(),
				Confirmations:           confirmationsSince(tipBlueScore, blueScore),
				SpentCoins:              spentCoins(context, acceptance.TransactionInputUTXOEntries),
			})
			size += transactionSize(acceptance.Transaction)
		}
	}
	return entries, size, nil
}

// mempoolTransactions returns the transactions with the filter's IDs that wait to be mined.
func mempoolTransactions(context *rpccontext.Context, filter *transactionFilter) ([]*appmessage.RPCTransactionEntry, error) {
	var entries []*appmessage.RPCTransactionEntry
	for id := range filter.ids {
		domainTransaction, _, found := context.Domain.MiningManager().GetTransaction(&id, true, false)
		if !found {
			continue
		}
		transaction := appmessage.DomainTransactionToRPCTransaction(domainTransaction)
		err := context.PopulateTransactionWithVerboseData(transaction, domainTransaction, nil)
		if err != nil {
			return nil, err
		}
		inputEntries := make([]externalapi.UTXOEntry, len(domainTransaction.Inputs))
		for i, input := range domainTransaction.Inputs {
			inputEntries[i] = input.UTXOEntry
		}
		entries = append(entries, &appmessage.RPCTransactionEntry{
			Transaction: transaction,
			IsInMempool: true,
			Fee:         domainTransaction.LoadFee(),
			SpentCoins:  spentCoins(context, inputEntries),
		})
	}
	return entries, nil
}

// spentCoins describes the coins a transaction spent. One the node does not know has no amount and no script.
func spentCoins(context *rpccontext.Context, entries []externalapi.UTXOEntry) []*appmessage.RPCSpentCoin {
	coins := make([]*appmessage.RPCSpentCoin, len(entries))
	for i, entry := range entries {
		coins[i] = &appmessage.RPCSpentCoin{UTXOEntry: &appmessage.RPCUTXOEntry{ScriptPublicKey: &appmessage.RPCScriptPublicKey{}}}
		if entry == nil {
			continue
		}
		scriptPublicKey := entry.ScriptPublicKey()
		coins[i].Address = addressOfScript(context, scriptPublicKey)
		coins[i].UTXOEntry = &appmessage.RPCUTXOEntry{
			Amount: entry.Amount(),
			ScriptPublicKey: &appmessage.RPCScriptPublicKey{
				Version: scriptPublicKey.Version, Script: hex.EncodeToString(scriptPublicKey.Script),
			},
			BlockDAAScore: entry.BlockDAAScore(),
			IsCoinbase:    entry.IsCoinbase(),
		}
	}
	return coins
}

// addressOfScript returns the address a script pays, or nothing when there is none.
func addressOfScript(context *rpccontext.Context, scriptPublicKey *externalapi.ScriptPublicKey) string {
	_, address, err := txscript.ExtractScriptPubKeyAddress(scriptPublicKey, context.Config.ActiveNetParams)
	if err != nil || address == nil {
		return ""
	}
	return address.EncodeAddress()
}

func isCoinbaseTransaction(transaction *externalapi.DomainTransaction) bool {
	return transaction.SubnetworkID.Equal(&subnetworks.SubnetworkIDCoinbase)
}
