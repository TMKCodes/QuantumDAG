package flowcontext

import (
	"os"
	"runtime/debug"
	"strconv"
	"time"

	peerpkg "github.com/QuantumDAG/QDAG/v2/app/protocol/peer"
	"github.com/QuantumDAG/QDAG/v2/app/protocol/protocolerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/pkg/errors"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
)

// OnNewBlock updates the mempool after a new block arrival, and
// relays newly unorphaned transactions and possibly rebroadcast
// manually added transactions when not in IBD.
func (f *FlowContext) OnNewBlock(block *externalapi.DomainBlock) error {
	// hash := consensushashing.BlockHash(block)
	// log.Tracef("OnNewBlock start for block %s", hash)
	// defer log.Tracef("OnNewBlock end for block %s", hash)

	unorphanedBlocks, err := f.UnorphanBlocks(block)
	if err != nil {
		return err
	}

	// log.Debugf("OnNewBlock: block %s unorphaned %d blocks", hash, len(unorphanedBlocks))

	newBlocks := make([]*externalapi.DomainBlock, 0, len(unorphanedBlocks)+1)
	newBlocks = append(newBlocks, block)
	newBlocks = append(newBlocks, unorphanedBlocks...)
	return f.onNewBlocks(newBlocks)
}

// OnNewBlockKeepingOrphans is OnNewBlock for a block IBD inserted without updating virtual: it updates the
// mempool, but leaves the block's orphan children waiting.
//
// Unorphaning inserts a block with updateVirtual set. While IBD is inserting blocks without updating virtual,
// consensus answers that by resolving every block IBD has inserted so far, in chunks, before it inserts the
// one orphan - in the middle of IBD, competing with it for the consensus lock, and again for the next orphan
// a later block releases. IBD calls UnorphanBlocksWithKnownParents once virtual is resolved instead.
func (f *FlowContext) OnNewBlockKeepingOrphans(block *externalapi.DomainBlock) error {
	return f.onNewBlocks([]*externalapi.DomainBlock{block})
}

// UnorphanBlocksWithKnownParentsAndUpdateMempool unorphans the orphans whose parents are all in the DAG with
// their bodies (see UnorphanBlocksWithKnownParents) and updates the mempool for each block it unorphans, as
// OnNewBlock does for the orphans a new block releases.
func (f *FlowContext) UnorphanBlocksWithKnownParentsAndUpdateMempool() error {
	unorphanedBlocks, err := f.UnorphanBlocksWithKnownParents()
	if err != nil {
		return err
	}
	if len(unorphanedBlocks) == 0 {
		return nil
	}
	log.Infof("Unorphaned %d block(s) whose parents IBD added", len(unorphanedBlocks))
	return f.onNewBlocks(unorphanedBlocks)
}

// onNewBlocks updates the mempool after newBlocks were added, and relays newly unorphaned transactions and
// possibly rebroadcast manually added transactions when not in IBD.
func (f *FlowContext) onNewBlocks(newBlocks []*externalapi.DomainBlock) error {
	allAcceptedTransactions := make([]*externalapi.DomainTransaction, 0, len(newBlocks))
	for i := 0; i < len(newBlocks); i++ {
		// A block disqualified from the chain is never a tip, so nothing this node builds merges it and its
		// transactions are never accepted through it. Taking them out of the mempool would leave them in no
		// block that counts and in no mempool: the sender's inputs stay unspent, neither output appears,
		// and nothing resends them.
		isDisqualified, err := f.isDisqualifiedFromChain(newBlocks[i])
		if err != nil {
			return err
		}
		if isDisqualified {
			log.Debugf("Keeping the transactions of block %s in the mempool: it is disqualified from the chain",
				consensushashing.BlockHash(newBlocks[i]))
			continue
		}
		// log.Debugf("OnNewBlock: passing block %s transactions to mining manager", hash)
		acceptedTransactions, err := f.Domain().MiningManager().HandleNewBlockTransactions(newBlocks[i].Transactions)
		if err != nil {
			return err
		}
		allAcceptedTransactions = append(allAcceptedTransactions, acceptedTransactions...)
	}

	// A block that was pending verification when it arrived had its transactions removed above, and may
	// have been disqualified since - possibly by this very block, through its selected chain.
	restoredTransactions, err := f.Domain().MiningManager().RestoreTransactionsOfDisqualifiedBlocks()
	if err != nil {
		return err
	}
	allAcceptedTransactions = append(allAcceptedTransactions, restoredTransactions...)

	return f.broadcastTransactionsAfterBlockAdded(newBlocks, allAcceptedTransactions)
}

func (f *FlowContext) isDisqualifiedFromChain(block *externalapi.DomainBlock) (bool, error) {
	blockInfo, err := f.Domain().Consensus().GetBlockInfo(consensushashing.BlockHash(block))
	if err != nil {
		return false, err
	}
	return blockInfo.Exists && blockInfo.BlockStatus == externalapi.StatusDisqualifiedFromChain, nil
}

// OnNewBlockTemplate calls the handler function whenever a new block template is available for miners.
func (f *FlowContext) OnNewBlockTemplate() error {
	// Clear current template cache. Note we call this even if the handler is nil, in order to keep the
	// state consistent without dependency on external event registration
	f.Domain().MiningManager().ClearBlockTemplate()
	if f.onNewBlockTemplateHandler != nil {
		return f.onNewBlockTemplateHandler()
	}

	return nil
}

// OnPruningPointUTXOSetOverride calls the handler function whenever the UTXO set
// resets due to pruning point change via IBD.
func (f *FlowContext) OnPruningPointUTXOSetOverride() error {
	if f.onPruningPointUTXOSetOverrideHandler != nil {
		return f.onPruningPointUTXOSetOverrideHandler()
	}
	return nil
}

func (f *FlowContext) broadcastTransactionsAfterBlockAdded(
	_ []*externalapi.DomainBlock, transactionsAcceptedToMempool []*externalapi.DomainTransaction,
) error {
	// Don't relay transactions when in IBD.
	if f.IsIBDRunning() {
		return nil
	}

	var txIDsToRebroadcast []*externalapi.DomainTransactionID
	if f.shouldRebroadcastTransactions() {
		txsToRebroadcast, err := f.Domain().MiningManager().RevalidateHighPriorityTransactions()
		if err != nil {
			return err
		}
		txIDsToRebroadcast = consensushashing.TransactionIDs(txsToRebroadcast)
		f.lastRebroadcastTime = time.Now()
	}

	totalLen := len(transactionsAcceptedToMempool) + len(txIDsToRebroadcast)
	txIDsToBroadcast := make([]*externalapi.DomainTransactionID, 0, totalLen)

	for i := range transactionsAcceptedToMempool {
		txID := consensushashing.TransactionID(transactionsAcceptedToMempool[i])
		if txID != nil {
			txIDsToBroadcast = append(txIDsToBroadcast, txID)
		}
	}

	txIDsToBroadcast = append(txIDsToBroadcast, txIDsToRebroadcast...)

	// Enqueue even when this block brought nothing new: that is what sends IDs held back for arriving
	// within TransactionIDPropagationInterval of the previous propagation. Returning early here left them
	// unsent until some later transaction was enqueued, which on a quiet network could be never.
	return f.EnqueueTransactionIDsForPropagation(txIDsToBroadcast)
}

// SharedRequestedBlocks returns a *blockrelay.SharedRequestedBlocks for sharing
// data about requested blocks between different peers.
func (f *FlowContext) SharedRequestedBlocks() *SharedRequestedBlocks {
	return f.sharedRequestedBlocks
}

// AddBlock adds the given block to the DAG and propagates it.
func (f *FlowContext) AddBlock(block *externalapi.DomainBlock) error {
	if len(block.Transactions) == 0 {
		return protocolerrors.Errorf(false, "cannot add header only block")
	}

	err := f.Domain().Consensus().ValidateAndInsertBlock(block, true, false)
	if err != nil {
		if errors.As(err, &ruleerrors.RuleError{}) {
			log.Debugf("Validation failed for block %s with powhash %s: %s", consensushashing.BlockHash(block), block.PoWHash, err)
		}
		return err
	}
	defer f.UpdatePruningPointIfRequired()

	// Announce the block first. It is committed, so nothing below can take it back, and every millisecond
	// before the announcement is one in which other miners build blocks parallel to it. The mempool update in
	// OnNewBlock, which used to come before it, takes longer the more transactions the block has and waits
	// for the mempool lock. Broadcasting only queues the announcement on each peer's outgoing route.
	err = f.Broadcast(appmessage.NewMsgInvBlock(consensushashing.BlockHash(block)))
	if err != nil {
		return err
	}
	err = f.OnNewBlockTemplate()
	if err != nil {
		return err
	}
	return f.OnNewBlock(block)
}

// UpdatePruningPointIfRequired runs a pruning point UTXO set update that a block insertion left pending. Block-adding
// flows call it after the block is committed and, where they relay blocks, after their attempt to announce it, because
// the update holds the consensus lock for minutes. A failure is logged, not returned: the block is already committed,
// and failing the flow or the submission for it would misreport the block. If the update is still pending, the next
// call (after the next added block, or at startup) runs it again.
func (f *FlowContext) UpdatePruningPointIfRequired() {
	err := f.Domain().Consensus().UpdatePruningPointIfRequired()
	if err != nil {
		log.Errorf("The pruning point UTXO set update failed: %+v", err)
	}
}

// IsIBDRunning returns true if IBD is currently marked as running
func (f *FlowContext) IsIBDRunning() bool {
	f.ibdPeerMutex.RLock()
	defer f.ibdPeerMutex.RUnlock()

	return f.ibdPeer != nil
}

// closedChannel is returned by IBDFinished when no IBD is running.
var closedChannel = func() chan struct{} {
	channel := make(chan struct{})
	close(channel)
	return channel
}()

// IBDFinished returns a channel that is closed once no IBD is running: already closed when none is,
// otherwise closed by UnsetIBDRunning. Flows that must not run alongside IBD wait on it instead of
// polling IsIBDRunning, which left each of them spinning a core on ibdPeerMutex for the whole IBD.
func (f *FlowContext) IBDFinished() <-chan struct{} {
	f.ibdPeerMutex.RLock()
	defer f.ibdPeerMutex.RUnlock()

	if f.ibdPeer == nil || f.ibdFinished == nil {
		return closedChannel
	}
	return f.ibdFinished
}

// Helper to determine what GC percent to restore to
func getOriginalGCPercent() int {
	if gcStr := os.Getenv("GOGC"); gcStr != "" {
		if gcStr == "off" {
			return -1 // -1 disables GC
		}
		if gc, err := strconv.Atoi(gcStr); err == nil {
			return gc
		}
	}
	return 100 // Default
}

// TrySetIBDRunning attempts to set `isInIBD`. Returns false
// if it is already set. `isNearlySynced` tells us if this is a massive
// initial sync or just a small catch-up sync.
func (f *FlowContext) TrySetIBDRunning(ibdPeer *peerpkg.Peer, isNearlySynced bool) bool {
	f.ibdPeerMutex.Lock()
	defer f.ibdPeerMutex.Unlock()

	if f.ibdPeer != nil {
		return false
	}
	f.ibdPeer = ibdPeer
	f.ibdFinished = make(chan struct{})

	// Only trade CPU for memory if this is a MASSIVE initial sync (not nearly synced)
	// and the user hasn't explicitly disabled it.
	if !isNearlySynced && os.Getenv("QDAG_HIGCIBD") != "" {
		log.Infof("Entering Initial IBD - Trading CPU for memory by lowering GC target to 20%%")
		debug.SetGCPercent(20)
		f.loweredGCForIBD = true // We need to add this boolean to the FlowContext struct!
	} else {
		log.Debugf("Entering Catch-up IBD (or HIGCIBD NOT set) - Keeping normal GC target")
		f.loweredGCForIBD = false
	}

	return true
}

// UnsetIBDRunning unsets isInIBD
func (f *FlowContext) UnsetIBDRunning() {
	f.ibdPeerMutex.Lock()
	defer f.ibdPeerMutex.Unlock()

	if f.ibdPeer == nil {
		log.Infof("attempted to unset isInIBD when it was not set to begin with")
	}

	f.ibdPeer = nil
	if f.ibdFinished != nil {
		close(f.ibdFinished)
		f.ibdFinished = nil
	}

	// Only restore normal GC behavior if WE were the ones who lowered it
	if f.loweredGCForIBD {
		origGC := getOriginalGCPercent()
		log.Infof("Exiting Initial IBD - Restoring normal GC target to %d%%", origGC)
		debug.SetGCPercent(origGC)
		f.loweredGCForIBD = false
	}
}

// IBDPeer returns the current IBD peer or null if the node is not
// in IBD
func (f *FlowContext) IBDPeer() *peerpkg.Peer {
	f.ibdPeerMutex.RLock()
	defer f.ibdPeerMutex.RUnlock()

	return f.ibdPeer
}
