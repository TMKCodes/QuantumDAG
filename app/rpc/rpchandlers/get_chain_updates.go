package rpchandlers

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/app/rpc/rpccontext"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
	"github.com/pkg/errors"
)

const (
	defaultChainUpdatesLimit = 100
	maxChainUpdatesLimit     = 1000
	// chainUpdatesByteBudget is the size of the merged blocks after which an answer is cut short. Every answer holds
	// at least one chain block, whatever its size, so a client always gets on.
	chainUpdatesByteBudget = 8 << 20
)

// HandleGetChainUpdates handles the respectively named RPC command
func HandleGetChainUpdates(context *rpccontext.Context, _ *router.Router, request appmessage.Message) (appmessage.Message, error) {
	getChainUpdatesRequest := request.(*appmessage.GetChainUpdatesRequestMessage)
	errorResponse := func(format string, args ...any) (appmessage.Message, error) {
		return &appmessage.GetChainUpdatesResponseMessage{Error: appmessage.RPCErrorf(format, args...)}, nil
	}

	var startHash *externalapi.DomainHash
	if getChainUpdatesRequest.StartHash != "" {
		var err error
		startHash, err = externalapi.NewDomainHashFromString(getChainUpdatesRequest.StartHash)
		if err != nil {
			return errorResponse("Could not parse startHash: %s", err)
		}
	}
	limit := getChainUpdatesRequest.Limit
	if limit == 0 {
		limit = defaultChainUpdatesLimit
	}

	consensus := context.Domain.Consensus()
	path, err := consensus.GetSelectedChainUpdates(startHash, int(min(limit, maxChainUpdatesLimit)))
	if err != nil {
		return errorResponse("Could not walk the chain from %q: %s", getChainUpdatesRequest.StartHash, err)
	}
	response := &appmessage.GetChainUpdatesResponseMessage{
		StartHash:               path.StartBlock.String(),
		StartHashUnknown:        path.StartBlockUnknown,
		PruningPointHash:        path.PruningPoint.String(),
		RemovedChainBlockHashes: make([]string, len(path.Removed)),
	}
	for i, removed := range path.Removed {
		response.RemovedChainBlockHashes[i] = removed.String()
	}
	if path.StartBlockUnknown {
		return response, nil
	}

	// The chain is read block by block, each under its own lock, so that a client that is catching up does not hold
	// up block processing. What a chain block merged and accepted never changes, so the pieces still fit together.
	response.IsAtTip = true
	size := 0
	for _, hash := range path.Added {
		if size >= chainUpdatesByteBudget {
			response.IsAtTip = false
			break
		}
		update, updateSize, err := chainUpdate(consensus, hash)
		if err != nil {
			if database.IsNotFoundError(err) {
				// Pruned since the path was computed
				return errorResponse("Chain block %s was pruned meanwhile, ask again: %s", hash, err)
			}
			return errorResponse("Could not read chain block %s: %s", hash, err)
		}
		response.Added = append(response.Added, update)
		size += updateSize
	}
	if len(path.Added) > 0 && !path.Added[len(path.Added)-1].Equal(path.VirtualSelectedParent) {
		response.IsAtTip = false
	}
	return response, nil
}

// chainUpdate returns a chain block with the blocks it merged, and about how many bytes those are.
func chainUpdate(consensus externalapi.Consensus, hash *externalapi.DomainHash) (*appmessage.ChainUpdate, int, error) {
	header, err := consensus.GetBlockHeader(hash)
	if err != nil {
		return nil, 0, err
	}
	blockInfo, err := consensus.GetBlockInfo(hash)
	if err != nil {
		return nil, 0, err
	}
	acceptanceData, err := consensus.GetBlockAcceptanceData(hash)
	if err != nil {
		return nil, 0, err
	}
	reds := make(map[externalapi.DomainHash]struct{}, len(blockInfo.MergeSetReds))
	for _, red := range blockInfo.MergeSetReds {
		reds[*red] = struct{}{}
	}

	update := &appmessage.ChainUpdate{
		Hash:         hash,
		Header:       appmessage.DomainBlockHeaderToBlockHeader(header),
		MergedBlocks: make([]*appmessage.ChainUpdateMergedBlock, len(acceptanceData)),
	}
	size := 0
	for i, blockAcceptanceData := range acceptanceData {
		_, isRed := reds[*blockAcceptanceData.BlockHash]
		mergedBlock, blockSize, err := chainUpdateMergedBlock(consensus, blockAcceptanceData, isRed)
		if err != nil {
			return nil, 0, err
		}
		update.MergedBlocks[i] = mergedBlock
		size += blockSize
	}
	return update, size, nil
}

func chainUpdateMergedBlock(consensus externalapi.Consensus, acceptanceData *externalapi.BlockAcceptanceData, isRed bool) (
	*appmessage.ChainUpdateMergedBlock, int, error,
) {
	header, err := consensus.GetBlockHeader(acceptanceData.BlockHash)
	if err != nil {
		return nil, 0, err
	}
	blockInfo, err := consensus.GetBlockInfo(acceptanceData.BlockHash)
	if err != nil {
		return nil, 0, err
	}
	if !blockInfo.Exists {
		return nil, 0, errors.Wrapf(database.ErrNotFound, "merged block %s", acceptanceData.BlockHash)
	}

	const headerSize = 1000
	size := headerSize
	// The acceptance data holds the transactions, so the block's body need not be read again.
	block := &appmessage.MsgBlock{
		Header:       *appmessage.DomainBlockHeaderToBlockHeader(header),
		Transactions: make([]*appmessage.MsgTx, len(acceptanceData.TransactionAcceptanceData)),
	}
	acceptance := make([]*appmessage.ChainUpdateTransactionAcceptance, len(acceptanceData.TransactionAcceptanceData))
	for i, transactionAcceptance := range acceptanceData.TransactionAcceptanceData {
		transaction := transactionAcceptance.Transaction
		block.Transactions[i] = appmessage.DomainTransactionToMsgTx(transaction)
		size += len(transaction.Payload)
		for _, input := range transaction.Inputs {
			size += 60 + len(input.SignatureScript)
		}
		for _, output := range transaction.Outputs {
			size += 20 + len(output.ScriptPublicKey.Script)
		}

		acceptance[i] = &appmessage.ChainUpdateTransactionAcceptance{
			IsAccepted: transactionAcceptance.IsAccepted,
			Fee:        transactionAcceptance.Fee,
		}
		if !transactionAcceptance.IsAccepted {
			continue
		}
		for _, entry := range transactionAcceptance.TransactionInputUTXOEntries {
			if entry == nil {
				acceptance[i].InputUTXOEntries = append(acceptance[i].InputUTXOEntries, nil)
				continue
			}
			acceptance[i].InputUTXOEntries = append(acceptance[i].InputUTXOEntries, &appmessage.UTXOEntry{
				Amount:          entry.Amount(),
				ScriptPublicKey: entry.ScriptPublicKey(),
				BlockDAAScore:   entry.BlockDAAScore(),
				IsCoinbase:      entry.IsCoinbase(),
			})
			size += 30 + len(entry.ScriptPublicKey().Script)
		}
	}

	// GHOSTDAG counts the selected parent as the first blue of the merge set.
	return &appmessage.ChainUpdateMergedBlock{
		Hash:                  acceptanceData.BlockHash,
		Block:                 block,
		IsRed:                 isRed,
		SelectedParentHash:    blockInfo.SelectedParent,
		MergeSetBlues:         blockInfo.MergeSetBlues,
		MergeSetReds:          blockInfo.MergeSetReds,
		TransactionAcceptance: acceptance,
	}, size, nil
}
