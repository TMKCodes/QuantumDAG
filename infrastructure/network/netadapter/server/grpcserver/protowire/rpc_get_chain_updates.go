package protowire

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/pkg/errors"
)

func (x *QDAGMessage_GetChainUpdatesRequest) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetChainUpdatesRequest == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetChainUpdatesRequest is nil")
	}
	return appmessage.NewGetChainUpdatesRequestMessage(x.GetChainUpdatesRequest.StartHash, x.GetChainUpdatesRequest.Limit), nil
}

func (x *QDAGMessage_GetChainUpdatesRequest) fromAppMessage(message *appmessage.GetChainUpdatesRequestMessage) error {
	x.GetChainUpdatesRequest = &GetChainUpdatesRequestMessage{StartHash: message.StartHash, Limit: message.Limit}
	return nil
}

func (x *QDAGMessage_GetChainUpdatesResponse) toAppMessage() (appmessage.Message, error) {
	if x == nil || x.GetChainUpdatesResponse == nil {
		return nil, errors.Wrapf(errorNil, "QDAGMessage_GetChainUpdatesResponse is nil")
	}
	response := x.GetChainUpdatesResponse
	rpcErr, err := response.Error.toAppMessage()
	// Error is an optional field
	if err != nil && !errors.Is(err, errorNil) {
		return nil, err
	}
	added := make([]*appmessage.ChainUpdate, len(response.Added))
	for i, update := range response.Added {
		added[i], err = update.toAppMessage()
		if err != nil {
			return nil, err
		}
	}
	return &appmessage.GetChainUpdatesResponseMessage{
		StartHash:               response.StartHash,
		StartHashUnknown:        response.StartHashUnknown,
		RemovedChainBlockHashes: response.RemovedChainBlockHashes,
		Added:                   added,
		IsAtTip:                 response.IsAtTip,
		PruningPointHash:        response.PruningPointHash,
		Error:                   rpcErr,
	}, nil
}

func (x *QDAGMessage_GetChainUpdatesResponse) fromAppMessage(message *appmessage.GetChainUpdatesResponseMessage) error {
	var rpcErr *RPCError
	if message.Error != nil {
		rpcErr = &RPCError{Message: message.Error.Message}
	}
	added := make([]*ChainUpdate, len(message.Added))
	for i, update := range message.Added {
		added[i] = &ChainUpdate{}
		if err := added[i].fromAppMessage(update); err != nil {
			return err
		}
	}
	x.GetChainUpdatesResponse = &GetChainUpdatesResponseMessage{
		StartHash:               message.StartHash,
		StartHashUnknown:        message.StartHashUnknown,
		RemovedChainBlockHashes: message.RemovedChainBlockHashes,
		Added:                   added,
		IsAtTip:                 message.IsAtTip,
		PruningPointHash:        message.PruningPointHash,
		Error:                   rpcErr,
	}
	return nil
}

func (x *ChainUpdate) toAppMessage() (*appmessage.ChainUpdate, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "ChainUpdate is nil")
	}
	hash, err := x.Hash.toDomain()
	if err != nil {
		return nil, err
	}
	header, err := x.Header.toAppMessage()
	if err != nil {
		return nil, err
	}
	mergedBlocks := make([]*appmessage.ChainUpdateMergedBlock, len(x.MergedBlocks))
	for i, mergedBlock := range x.MergedBlocks {
		mergedBlocks[i], err = mergedBlock.toAppMessage()
		if err != nil {
			return nil, err
		}
	}
	return &appmessage.ChainUpdate{Hash: hash, Header: header, MergedBlocks: mergedBlocks}, nil
}

func (x *ChainUpdate) fromAppMessage(update *appmessage.ChainUpdate) error {
	x.Hash = domainHashToProto(update.Hash)
	x.Header = &BlockHeader{}
	if err := x.Header.fromAppMessage(update.Header); err != nil {
		return err
	}
	x.MergedBlocks = make([]*ChainUpdateMergedBlock, len(update.MergedBlocks))
	for i, mergedBlock := range update.MergedBlocks {
		x.MergedBlocks[i] = &ChainUpdateMergedBlock{}
		if err := x.MergedBlocks[i].fromAppMessage(mergedBlock); err != nil {
			return err
		}
	}
	return nil
}

func (x *ChainUpdateMergedBlock) toAppMessage() (*appmessage.ChainUpdateMergedBlock, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "ChainUpdateMergedBlock is nil")
	}
	hash, err := x.Hash.toDomain()
	if err != nil {
		return nil, err
	}
	block, err := x.Block.toAppMessage()
	if err != nil {
		return nil, err
	}
	// Genesis has no selected parent
	var selectedParentHash *externalapi.DomainHash
	if x.SelectedParentHash != nil {
		selectedParentHash, err = x.SelectedParentHash.toDomain()
		if err != nil {
			return nil, err
		}
	}
	mergeSetBlues, err := protoHashesToDomain(x.MergeSetBlues)
	if err != nil {
		return nil, err
	}
	mergeSetReds, err := protoHashesToDomain(x.MergeSetReds)
	if err != nil {
		return nil, err
	}
	if len(x.TransactionAcceptance) != len(x.Block.Transactions) {
		return nil, errors.Errorf("block %s has %d transactions but acceptance data for %d", hash,
			len(x.Block.Transactions), len(x.TransactionAcceptance))
	}
	acceptance := make([]*appmessage.ChainUpdateTransactionAcceptance, len(x.TransactionAcceptance))
	for i, transactionAcceptance := range x.TransactionAcceptance {
		acceptance[i], err = transactionAcceptance.toAppMessage()
		if err != nil {
			return nil, err
		}
	}
	return &appmessage.ChainUpdateMergedBlock{
		Hash:                  hash,
		Block:                 block,
		IsRed:                 x.IsRed,
		SelectedParentHash:    selectedParentHash,
		MergeSetBlues:         mergeSetBlues,
		MergeSetReds:          mergeSetReds,
		TransactionAcceptance: acceptance,
	}, nil
}

func (x *ChainUpdateMergedBlock) fromAppMessage(mergedBlock *appmessage.ChainUpdateMergedBlock) error {
	x.Hash = domainHashToProto(mergedBlock.Hash)
	x.Block = &BlockMessage{}
	if err := x.Block.fromAppMessage(mergedBlock.Block); err != nil {
		return err
	}
	x.IsRed = mergedBlock.IsRed
	if mergedBlock.SelectedParentHash != nil {
		x.SelectedParentHash = domainHashToProto(mergedBlock.SelectedParentHash)
	}
	x.MergeSetBlues = domainHashesToProto(mergedBlock.MergeSetBlues)
	x.MergeSetReds = domainHashesToProto(mergedBlock.MergeSetReds)
	x.TransactionAcceptance = make([]*ChainUpdateTransactionAcceptance, len(mergedBlock.TransactionAcceptance))
	for i, acceptance := range mergedBlock.TransactionAcceptance {
		x.TransactionAcceptance[i] = &ChainUpdateTransactionAcceptance{IsAccepted: acceptance.IsAccepted, Fee: acceptance.Fee}
		for _, entry := range acceptance.InputUTXOEntries {
			x.TransactionAcceptance[i].InputUtxoEntries = append(x.TransactionAcceptance[i].InputUtxoEntries, appMessageUTXOEntryToProto(entry))
		}
	}
	return nil
}

func (x *ChainUpdateTransactionAcceptance) toAppMessage() (*appmessage.ChainUpdateTransactionAcceptance, error) {
	if x == nil {
		return nil, errors.Wrapf(errorNil, "ChainUpdateTransactionAcceptance is nil")
	}
	acceptance := &appmessage.ChainUpdateTransactionAcceptance{IsAccepted: x.IsAccepted, Fee: x.Fee}
	for _, protoEntry := range x.InputUtxoEntries {
		if protoEntry.GetScriptPublicKey() == nil {
			acceptance.InputUTXOEntries = append(acceptance.InputUTXOEntries, nil)
			continue
		}
		entry, err := protoEntry.toAppMessage()
		if err != nil {
			return nil, err
		}
		acceptance.InputUTXOEntries = append(acceptance.InputUTXOEntries, entry)
	}
	return acceptance, nil
}

// appMessageUTXOEntryToProto turns a nil entry, a coin that is not known, into one without a script public key.
func appMessageUTXOEntryToProto(entry *appmessage.UTXOEntry) *UtxoEntry {
	if entry == nil {
		return &UtxoEntry{}
	}
	return &UtxoEntry{
		Amount: entry.Amount,
		ScriptPublicKey: &ScriptPublicKey{
			Script:  entry.ScriptPublicKey.Script,
			Version: uint32(entry.ScriptPublicKey.Version),
		},
		BlockDaaScore: entry.BlockDAAScore,
		IsCoinbase:    entry.IsCoinbase,
	}
}
