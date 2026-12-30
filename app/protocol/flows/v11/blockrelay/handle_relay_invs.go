package blockrelay

import (
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/app/protocol/common"
	"github.com/QuantumDAG/QDAG/v2/app/protocol/flowcontext"
	peerpkg "github.com/QuantumDAG/QDAG/v2/app/protocol/peer"
	"github.com/QuantumDAG/QDAG/v2/app/protocol/protocolerrors"
	"github.com/QuantumDAG/QDAG/v2/domain"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/hashset"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/config"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/connmanager"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
	"github.com/pkg/errors"
)

// orphanResolutionRange is the maximum amount of blockLocator hashes
// to search for known blocks. See isBlockInOrphanResolutionRange for
// further details
var orphanResolutionRange uint32 = 5

// RelayInvsContext is the interface for the context needed for the HandleRelayInvs flow.
type RelayInvsContext interface {
	Domain() domain.Domain
	Config() *config.Config
	OnNewBlock(block *externalapi.DomainBlock) error
	OnNewBlockTemplate() error
	OnPruningPointUTXOSetOverride() error
	SharedRequestedBlocks() *flowcontext.SharedRequestedBlocks
	BroadcastExcept(message appmessage.Message, excluded *peerpkg.Peer) error
	AddOrphan(orphanBlock *externalapi.DomainBlock) (bool, error)
	GetOrphanRoots(orphanHash *externalapi.DomainHash) ([]*externalapi.DomainHash, bool, error)
	IsOrphan(blockHash *externalapi.DomainHash) bool
	IsIBDRunning() bool
	IBDFinished() <-chan struct{}
	IsRecoverableError(err error) bool
	IsNearlySynced() (bool, error)
	UpdatePruningPointIfRequired()
}

type invRelayBlock struct {
	Hash         *externalapi.DomainHash
	IsOrphanRoot bool

	// request is the block's request if it was sent ahead of time, nil otherwise. See prefetchBlock.
	request *blockRequest
}

type handleRelayInvsFlow struct {
	RelayInvsContext
	incomingRoute, outgoingRoute *router.Route
	peer                         *peerpkg.Peer
	connectionManager            *connmanager.ConnectionManager
	netConnection                *netadapter.NetConnection
	invsQueue                    []invRelayBlock

	invChan       chan invRelayBlock
	locatorChan   chan *appmessage.MsgBlockLocator
	incomingDone  chan struct{}
	incomingErrMu sync.Mutex
	incomingErr   error

	// requests holds the blocks asked for with RequestRelayBlocks. The incoming reader refuses a block that no
	// request accounts for.
	requests *blockRequests
}

// HandleRelayInvs listens to appmessage.MsgInvRelayBlock messages, requests their corresponding blocks if they
// are missing, adds them to the DAG and propagates them to the rest of the network.
func HandleRelayInvs(context RelayInvsContext, connectionManager *connmanager.ConnectionManager, netConnection *netadapter.NetConnection, incomingRoute *router.Route, outgoingRoute *router.Route,
	peer *peerpkg.Peer,
) error {
	flow := &handleRelayInvsFlow{
		RelayInvsContext:  context,
		incomingRoute:     incomingRoute,
		outgoingRoute:     outgoingRoute,
		peer:              peer,
		connectionManager: connectionManager,
		netConnection:     netConnection,
		invsQueue:         make([]invRelayBlock, 0, 1000),
		invChan:           make(chan invRelayBlock, 2048),
		locatorChan:       make(chan *appmessage.MsgBlockLocator, 2048), // Increased from 8 to prevent blocking
		incomingDone:      make(chan struct{}),
		requests:          newBlockRequests(context.SharedRequestedBlocks()),
	}
	defer flow.requests.close()

	// Clean up offenseTracker entry when the connection ends, regardless of how it exits
	defer func() {
		offenseTrackerLock.Lock()
		delete(offenseTracker, netConnection.Address())
		offenseTrackerLock.Unlock()
	}()

	flow.startIncomingReader()
	err := flow.start()
	// Currently, HandleRelayInvs flow is the only place where IBD is triggered, so the channel can be closed now
	close(peer.IBDRequestChannel())
	return err
}

func (flow *handleRelayInvsFlow) startIncomingReader() {
	spawn("HandleRelayInvs-incomingReader", func() {
		defer func() {
			close(flow.incomingDone)
			close(flow.invChan)
			close(flow.locatorChan)
		}()

		for {
			msg, err := flow.incomingRoute.Dequeue()
			if err != nil {
				flow.setIncomingErr(err)
				return
			}

			switch m := msg.(type) {
			case *appmessage.MsgInvRelayBlock:
				inv := invRelayBlock{Hash: m.Hash, IsOrphanRoot: false}
				// Request the block here rather than when the flow gets to its inv: the flow may be
				// busy with earlier blocks, and this block can travel meanwhile.
				flow.prefetchBlock(&inv)
				select {
				case flow.invChan <- inv:
				default:
					flow.requests.release(inv.request)
					// Best-effort: invs are advisory. If we are overwhelmed, drop.
					// (Reader keeps draining the router route so it won't saturate.)
				}
			case *appmessage.MsgBlock:
				// Honest peers only send a block in answer to RequestRelayBlocks. Anything else is refused
				// here instead of being held in memory.
				block := appmessage.MsgBlockToDomainBlock(m)
				blockHash := consensushashing.BlockHash(block)
				if !flow.requests.receive(blockHash, block) {
					flow.setIncomingErr(protocolerrors.Errorf(true, "received block %s that was not requested", blockHash))
					return
				}
			case *appmessage.MsgBlockLocator:
				select {
				case flow.locatorChan <- m:
				default:
					flow.setIncomingErr(protocolerrors.Errorf(true, "HandleRelayInvs internal block locator queue is full"))
					return
				}
			default:
				flow.setIncomingErr(protocolerrors.Errorf(true, "unexpected %s message in HandleRelayInvs incoming reader", msg.Command()))
				return
			}
		}
	})
}

func (flow *handleRelayInvsFlow) setIncomingErr(err error) {
	flow.incomingErrMu.Lock()
	defer flow.incomingErrMu.Unlock()
	if flow.incomingErr == nil {
		flow.incomingErr = err
	}
}

func (flow *handleRelayInvsFlow) getIncomingErr() error {
	flow.incomingErrMu.Lock()
	defer flow.incomingErrMu.Unlock()
	if flow.incomingErr != nil {
		return flow.incomingErr
	}
	return errors.WithStack(router.ErrRouteClosed)
}

const (
	maxOffenses      = 5
	banThresholdSecs = 300
)

var offenseTracker = make(map[string][]time.Time, 5)
var offenseTrackerLock sync.Mutex

func (flow *handleRelayInvsFlow) banConnection(offenseTimesOverrule bool) {
	address := flow.netConnection.Address()
	now := time.Now()

	offenseTrackerLock.Lock()
	// Track offenses
	offenseTimes := offenseTracker[address]
	offenseTimes = append(offenseTimes, now)

	// Remove old offenses outside the threshold window
	var recentOffenses []time.Time
	for _, t := range offenseTimes {
		if now.Sub(t).Seconds() <= banThresholdSecs {
			recentOffenses = append(recentOffenses, t)
		}
	}
	offenseTracker[address] = recentOffenses
	offenseTrackerLock.Unlock()

	if len(recentOffenses) >= maxOffenses || offenseTimesOverrule {
		// Like protocol errors (protocol.go), a ban needs --enablebanning. These offences
		// depend on this node's own view of validity, so without the flag a node that
		// disagrees with its peers must not ban them for the ban duration; it only disconnects.
		if !flow.Config().EnableBanning {
			log.Infof("Disconnecting %s due to exceeding offense threshold (not banning: --enablebanning is off)", address)
			flow.netConnection.Disconnect()
			return
		}
		log.Infof("Banning connection: %s due to exceeding offense threshold", address)
		_ = flow.connectionManager.Ban(flow.netConnection)
		isBanned, _ := flow.connectionManager.IsBanned(flow.netConnection)
		if isBanned {
			log.Infof("Peer %s is banned. Disconnecting...", flow.netConnection.NetAddress().IP)
			flow.netConnection.Disconnect()
			return
		}
	} else {
		log.Infof("Peer %s offense recorded (%d/%d within threshold window)", address, len(recentOffenses), maxOffenses)
	}
}

func (flow *handleRelayInvsFlow) start() error {
	for {
		// Relay blocks are not processed while IBD runs: they would compete with it for the consensus
		// lock, and IBD brings the node up to them anyway. Block until it ends rather than poll: the
		// incoming reader keeps draining the route meanwhile, keeping at most invChan's capacity of invs.
		ibdFinished := flow.IBDFinished()
		select {
		case <-ibdFinished:
		default:
			select {
			case <-ibdFinished:
			case <-flow.incomingDone:
				return flow.getIncomingErr()
			}
		}
		log.Debugf("Waiting for inv")
		inv, err := flow.readInv()
		if err != nil {
			return err
		}
		inv = flow.skipStaleInvs(inv, relayBacklogLimit(flow.Config().NetParams().TargetTimePerBlock))
		err = flow.handleInv(inv)
		if err != nil {
			return err
		}
	}
}

// handleInv gets the announced block if it is missing, adds it to the DAG and relays it. It releases inv's request.
func (flow *handleRelayInvsFlow) handleInv(inv invRelayBlock) error {
	defer func() { flow.requests.release(inv.request) }()

	if inv.Hash.Equal(model.VirtualGenesisBlockHash) || inv.Hash.Equal(model.VirtualBlockHash) {
		log.Debugf("Ignoring inv for virtual sentinel hash %s", inv.Hash)
		return nil
	}

	log.Debugf("Got relay inv for block %s", inv.Hash)
	exists, err := flow.Domain().Consensus().HasBlock(inv.Hash)
	if err != nil {
		return err
	}
	if exists {
		log.Debugf("Don't process, Ignoring duplicate block %s, from %s", inv.Hash, flow.netConnection.Address())
		return nil
	}
	blockInfo, err := flow.Domain().Consensus().GetBlockInfo(inv.Hash)
	if err != nil {
		// Treat database not-found as "block doesn't exist" rather than a fatal flow error.
		// Returning database not-found here would bubble up and cause FlowContext.HandleError
		// to panic (since it's not a protocol error). It's safer to proceed as if the
		// block does not exist and continue processing.
		if database.IsNotFoundError(err) {
			log.Debugf("GetBlockInfo returned not-found for %s; treating as non-existing block", inv.Hash)
			return nil
		}
		return err
	}
	if blockInfo.Exists && blockInfo.BlockStatus != externalapi.StatusHeaderOnly {
		if blockInfo.BlockStatus == externalapi.StatusInvalid {
			log.Debugf("Sent inv of an invalid block %s", inv.Hash)
			flow.banConnection(false)
			return nil
		}
		log.Debugf("Block %s already exists. continuing...", inv.Hash)
		return nil
	}

	isGenesisVirtualSelectedParent, err := flow.isGenesisVirtualSelectedParent()
	if err != nil {
		return err
	}

	if flow.IsOrphan(inv.Hash) {
		if flow.Config().NetParams().DisallowDirectBlocksOnTopOfGenesis && !flow.Config().AllowSubmitBlockWhenNotSynced && isGenesisVirtualSelectedParent {
			log.Infof("Cannot process orphan %s for a node with only the genesis block. The node needs to IBD to the recent pruning point before normal operation can resume.", inv.Hash)
			return nil
		}

		log.Debugf("Block %s is a known orphan. Requesting its missing ancestors", inv.Hash)
		err := flow.AddOrphanRootsToQueue(inv.Hash)
		if err != nil {
			return err
		}
		return nil
	}

	if flow.IsIBDRunning() {
		isNearlySynced, err := flow.IsNearlySynced()
		if err != nil {
			return err
		}
		if !isNearlySynced {
			// flow.unreadInv(inv)
			log.Debugf("Skipping inv hash %s while IBD is in progress.", inv.Hash)
			return nil // Removed 250ms sleep to improve IBD performance
		}
	}

	log.Debugf("Requesting block %s", inv.Hash)
	if inv.request == nil {
		inv.request, err = flow.requestBlock(inv.Hash, 0)
		if err != nil {
			return err
		}
		if inv.request == nil {
			log.Debugf("Aborting requesting block %s because it is already requested", inv.Hash)
			return nil
		}
	}
	// The next blocks travel while this one is awaited and processed.
	flow.prefetchQueuedBlocks()
	block, err := flow.awaitBlock(inv.request)
	if err != nil {
		return err
	}
	if block.PoWHash == "" && block.Header.Version() >= constants.BlockVersion {
		flow.banConnection(false)
	}
	version := constants.BlockVersion
	if block.Header.Version() != version {
		log.Infof("Cannot process %s, Wrong block version %d, it should be %d", consensushashing.BlockHash(block), block.Header.Version(), version)
		log.Infof("Unprocessable block relayed by %s", flow.netConnection.NetAddress().String())
		if block.Header.Version() >= constants.BlockVersion {
			flow.banConnection(false)
		}
		return nil
	}

	err = flow.banIfBlockIsHeaderOnly(block)
	if err != nil {
		return err
	}

	if flow.Config().NetParams().DisallowDirectBlocksOnTopOfGenesis && !flow.Config().AllowSubmitBlockWhenNotSynced && !flow.Config().Devnet && flow.isChildOfGenesis(block) {
		log.Infof("Cannot process %s because it's a direct child of genesis.", consensushashing.BlockHash(block))
		return nil
	}

	// Note we do not apply the heuristic below if inv was queued as an orphan root, since
	// that means the process started by a proper and relevant relay block
	if !inv.IsOrphanRoot {
		// Check bounded merge depth to avoid requesting irrelevant data which cannot be merged under virtual
		virtualMergeDepthRoot, err := flow.Domain().Consensus().VirtualMergeDepthRoot()
		if err != nil {
			return err
		}
		if !virtualMergeDepthRoot.Equal(model.VirtualGenesisBlockHash) {
			mergeDepthRootHeader, err := flow.Domain().Consensus().GetBlockHeader(virtualMergeDepthRoot)
			if err != nil {
				return err
			}
			// DAA score is the block count of a block's past, so it grows strictly along every DAG
			// edge: a block in the future of virtual's merge depth root has a higher DAA score than
			// the root. One that does not is outside the root's future and cannot be merged unless
			// other valid blocks Kosherize it; it will be obtained once a merger of it is relayed. Blue
			// work, compared here before, is monotone only along a selected chain once DAGKnight picks
			// chain parents by rank, so it could skip a block that is in the root's future.
			if block.Header.DAAScore() <= mergeDepthRootHeader.DAAScore() {
				log.Debugf("Block %s has a DAA score not above virtual's merge root %s (%d <= %d), hence we are skipping it", inv.Hash, virtualMergeDepthRoot, block.Header.DAAScore(), mergeDepthRootHeader.DAAScore())
				return nil
			}
		}
	}
	log.Debugf("Processing block %s", inv.Hash)
	oldVirtualInfo, err := flow.Domain().Consensus().GetVirtualState()
	if err != nil {
		// If virtual info is missing in the DB, treat it as a transient/missing data
		// and skip processing this inv rather than returning an error that will
		// bubble up and cause the flow to panic.
		if database.IsNotFoundError(err) {
			log.Infof("GetVirtualState returned not-found while processing inv %s; skipping inv", inv.Hash)
			return nil
		}
		return err
	}
	// We need the PoW hash for processBlock from P2P.
	err = flow.processBlock(inv.Hash, block, false)
	if err != nil {
		missingParentsError := &ruleerrors.ErrMissingParents{}
		switch {
		case errors.As(err, missingParentsError):
			if len(missingParentsError.MissingParentHashes) > 0 {
				parentsArrived, err := flow.processOrphan(block)
				if err != nil {
					log.Infof("Error processing orphan block %s from %s: %s", inv.Hash, flow.netConnection.Address(), err)
				}
				if err != nil || !parentsArrived {
					return nil
				}
				// The missing parents were added while processOrphan waited for the peer's block locator,
				// so the block is processed now instead of waiting in the orphan set for an IBD.
				err = flow.processBlock(inv.Hash, block, false)
				if err != nil {
					if !errors.Is(err, ruleerrors.ErrDuplicateBlock) {
						log.Infof("Error processing block %s from %s: %s", inv.Hash, flow.netConnection.Address(), err)
					}
					return nil
				}
			}
		case errors.Is(err, ruleerrors.ErrDuplicateBlock):
			return nil
		case database.IsNotFoundError(err):
			flow.addToRelayInv(inv.Hash)
			return nil
		default:
			log.Infof("Error processing block %s from %s: %s", inv.Hash, flow.netConnection.Address(), err)
			return nil
		}
	}

	oldVirtualParents := hashset.New()
	for _, parent := range oldVirtualInfo.ParentHashes {
		oldVirtualParents.Add(parent)
	}

	// Only re-read virtual info if the block advanced virtual's DAA score.
	// If DAA score didn't change, virtual's parents cannot have changed,
	// so announceNewVirtualParents would be a no-op. This avoids a consensus
	// lock acquisition on the common case of sequential blocks.
	newVirtualDAAScore, err := flow.Domain().Consensus().GetVirtualDAAScore()
	if err != nil {
		return err
	}
	var newVirtualInfo *externalapi.VirtualInfo
	if newVirtualDAAScore > oldVirtualInfo.DAAScore {
		newVirtualInfo, err = flow.Domain().Consensus().GetVirtualState()
		if err != nil {
			if database.IsNotFoundError(err) {
				log.Infof("GetVirtualState returned not-found while processing inv %s (newVirtualInfo); skipping inv", inv.Hash)
				return nil
			}
			return err
		}
		err = flow.announceNewVirtualParents(oldVirtualParents, newVirtualInfo, inv.Hash)
		if err != nil {
			return err
		}
	}
	txslen := len(block.Transactions)
	acceptedBlockInfo, err := flow.Domain().Consensus().GetBlockInfo(inv.Hash)
	if err != nil {
		log.Warnf("Accepted block %s from node %s with %d tx, but failed to get block info: %v",
			inv.Hash, flow.netConnection.Address(), txslen, err)
	} else {
		log.Infof("Accepted block %s from node %s with %d tx (dynamic K: %d) Status %s",
			inv.Hash, flow.netConnection.Address(), txslen, acceptedBlockInfo.DynamicK, acceptedBlockInfo.BlockStatus)
	}
	err = flow.OnNewBlock(block)
	if err != nil {
		return err
	}

	// Only after the attempt to announce the block: if it moved the pruning point, the update holds the consensus lock.
	flow.UpdatePruningPointIfRequired()
	return nil
}

func (flow *handleRelayInvsFlow) banIfBlockIsHeaderOnly(block *externalapi.DomainBlock) error {
	if len(block.Transactions) == 0 {
		return protocolerrors.Errorf(true, "sent header of %s block where expected block with body",
			consensushashing.BlockHash(block))
	}

	return nil
}

// relayBacklogDuration is how far behind the peer's announcements the flow may fall, in block time,
// before it stops working through the backlog. See skipStaleInvs.
const relayBacklogDuration = 30 * time.Second

// relayBacklogLimit is the number of waiting invs that relayBacklogDuration amounts to, never fewer
// than 64, so a short burst of invs is still worked through.
func relayBacklogLimit(targetTimePerBlock time.Duration) int {
	if targetTimePerBlock <= 0 {
		return 64
	}
	return max(64, int(relayBacklogDuration/targetTimePerBlock))
}

// skipStaleInvs returns the inv to process next. While fewer than limit invs wait, that is inv. Past
// that, the node is processing relay blocks slower than the network makes them, and it would fall
// further behind for as long as that lasts: the invs come in order, so every queued block's parents
// were processed before it, it is never an orphan, and the orphan path - the only place IBD is started
// from - is never reached. So the backlog is dropped and only the newest inv is kept. That block's
// parents are missing; the orphan path then resolves them if the node is only a little behind, or
// starts IBD, which inserts the missing blocks in batches without updating virtual after each one.
//
// Only the peer's announcements are counted and dropped. Orphan roots come from resolving an orphan,
// so they stay queued, and one in hand is returned as it is. Blocks announced only in the dropped invs,
// and not in the newest block's past, arrive with whatever block merges them later, as for a node that
// just finished IBD.
func (flow *handleRelayInvsFlow) skipStaleInvs(inv invRelayBlock, limit int) invRelayBlock {
	if inv.IsOrphanRoot {
		return inv
	}
	announced := 1 + len(flow.invChan)
	for _, queued := range flow.invsQueue {
		if !queued.IsOrphanRoot {
			announced++
		}
	}
	if announced <= limit {
		return inv
	}
	newest := inv
	kept := flow.invsQueue[:0]
	for _, queued := range flow.invsQueue {
		if queued.IsOrphanRoot {
			kept = append(kept, queued)
		} else {
			flow.requests.release(newest.request)
			newest = queued
		}
	}
	flow.invsQueue = kept
	for drained := false; !drained; {
		select {
		case announcement, ok := <-flow.invChan:
			if ok {
				flow.requests.release(newest.request)
				newest = announcement
			} else {
				drained = true
			}
		default:
			drained = true
		}
	}
	log.Infof("Relay blocks from %s are %d invs behind; skipping all but the newest, %s, so the node "+
		"catches up through orphan resolution or IBD", flow.netConnection, announced-1, newest.Hash)
	return newest
}

func (flow *handleRelayInvsFlow) readInv() (invRelayBlock, error) {
	if len(flow.invsQueue) > 0 {
		var inv invRelayBlock
		inv, flow.invsQueue = flow.invsQueue[0], flow.invsQueue[1:]
		return inv, nil
	}

	inv, ok := <-flow.invChan
	if !ok {
		return invRelayBlock{}, flow.getIncomingErr()
	}
	return inv, nil
}

// func (flow *handleRelayInvsFlow) unreadInv(inv invRelayBlock) {
// 	if inv.Hash == nil {
// 		return
// 	}
// 	if len(flow.invsQueue) > 0 && flow.invsQueue[0].Hash != nil && flow.invsQueue[0].Hash.Equal(inv.Hash) {
// 		return
// 	}
// 	flow.invsQueue = append([]invRelayBlock{inv}, flow.invsQueue...)
// }

// requestBlock asks the peer for the block, unless blockRequests.open finds a reason not to; then it returns nil.
func (flow *handleRelayInvsFlow) requestBlock(hash *externalapi.DomainHash, limit int) (*blockRequest, error) {
	return flow.requests.open(hash, limit, func() error {
		return flow.outgoingRoute.Enqueue(appmessage.NewMsgRequestRelayBlocks([]*externalapi.DomainHash{hash}))
	})
}

// prefetchBlock requests the announced block before the flow gets to it, if it is missing. Requesting each block
// only after the one before it was received and processed limits relay to one block per round trip to the peer,
// less the time spent on the blocks themselves.
//
// This is best effort. An inv left without a request gets one when the flow handles it, and errors are left for the
// flow to meet there. It takes no consensus or orphan lock, since the incoming reader must not wait for a block
// that is being validated; so a block that waits in the orphan set may be downloaded again.
func (flow *handleRelayInvsFlow) prefetchBlock(inv *invRelayBlock) {
	if inv.request != nil || flow.IsIBDRunning() ||
		inv.Hash.Equal(model.VirtualGenesisBlockHash) || inv.Hash.Equal(model.VirtualBlockHash) {
		return
	}
	exists, err := flow.Domain().Consensus().HasBlock(inv.Hash)
	if err != nil || exists {
		return
	}
	request, err := flow.requestBlock(inv.Hash, maxPrefetchedBlocks)
	if err != nil {
		log.Debugf("Could not request block %s ahead of time: %s", inv.Hash, err)
		return
	}
	inv.request = request
}

// prefetchQueuedBlocks requests the next queued blocks that have no request yet: orphan roots, and blocks that were
// announced while IBD ran or while maxPrefetchedBlocks requests were open.
func (flow *handleRelayInvsFlow) prefetchQueuedBlocks() {
	for drained := false; !drained && len(flow.invsQueue) < maxPrefetchedBlocks; {
		select {
		case inv, ok := <-flow.invChan:
			if ok {
				flow.invsQueue = append(flow.invsQueue, inv)
			} else {
				drained = true
			}
		default:
			drained = true
		}
	}
	for i := range min(len(flow.invsQueue), maxPrefetchedBlocks) {
		flow.prefetchBlock(&flow.invsQueue[i])
	}
}

// awaitBlock waits for the requested block. invChan is not read meanwhile; it has room for the invs that arrive.
func (flow *handleRelayInvsFlow) awaitBlock(request *blockRequest) (*externalapi.DomainBlock, error) {
	timer := time.NewTimer(common.DefaultTimeout)
	defer timer.Stop()

	select {
	case block := <-request.block:
		return block, nil
	case <-timer.C:
		return nil, errors.Wrapf(router.ErrTimeout, "timed out waiting for block %s", request.hash)
	case <-flow.incomingDone:
		return nil, flow.getIncomingErr()
	}
}

func (flow *handleRelayInvsFlow) addToRelayInv(hash *externalapi.DomainHash) {
	flow.invsQueue = append([]invRelayBlock{{Hash: hash, IsOrphanRoot: false}}, flow.invsQueue...)
	log.Debugf("Re-queued block %s to relay INV queue (missing data in DB)", hash)
}

// processBlock inserts block and always updates virtual.
func (flow *handleRelayInvsFlow) processBlock(_ *externalapi.DomainHash, block *externalapi.DomainBlock, powSkip bool) error {
	updateVirtual := true
	err := flow.Domain().Consensus().ValidateAndInsertBlock(block, updateVirtual, powSkip)
	if err != nil {
		return err
	}
	return nil
}

// announceNewVirtualParents relays each parent of virtual that was not a parent before, and raises the new
// block template event if there was one. The peer that announced announcedHash does not get its inv back.
func (flow *handleRelayInvsFlow) announceNewVirtualParents(oldVirtualParents hashset.HashSet,
	newVirtualInfo *externalapi.VirtualInfo, announcedHash *externalapi.DomainHash,
) error {
	virtualHasNewParents := false
	for _, parent := range newVirtualInfo.ParentHashes {
		if oldVirtualParents.Contains(parent) {
			continue
		}
		virtualHasNewParents = true
		block, found, err := flow.Domain().Consensus().GetBlock(parent)
		if err != nil {
			return err
		}

		if !found {
			return protocolerrors.Errorf(false, "Virtual parent %s not found", parent)
		}
		if block.PoWHash != "" {
			blockHash := consensushashing.BlockHash(block)
			log.Debugf("Relaying block %s", blockHash)
			// The peer announced this block to us, so it does not need the inv back.
			var sender *peerpkg.Peer
			if announcedHash != nil && blockHash.Equal(announcedHash) {
				sender = flow.peer
			}
			err = flow.relayBlock(block, sender)
			if err != nil {
				return err
			}
		}
	}

	if virtualHasNewParents {
		log.Debugf("Virtual %d has new parents, raising new block template event", newVirtualInfo.DAAScore)
		return flow.OnNewBlockTemplate()
	}
	return nil
}

// relayBlock announces the block to all the ready peers except sender, which may be nil.
func (flow *handleRelayInvsFlow) relayBlock(block *externalapi.DomainBlock, sender *peerpkg.Peer) error {
	if block.PoWHash == "" && block.Header.Version() >= constants.BlockVersion {
		return nil
	}
	blockHash := consensushashing.BlockHash(block)
	return flow.BroadcastExcept(appmessage.NewMsgInvBlock(blockHash), sender)
}

// processOrphan returns true when the block's missing parents were added in the meantime, so the caller
// should process the block again rather than treat it as an orphan.
func (flow *handleRelayInvsFlow) processOrphan(block *externalapi.DomainBlock) (bool, error) {
	blockHash := consensushashing.BlockHash(block)

	// Return if the block has been orphaned from elsewhere already
	if flow.IsOrphan(blockHash) {
		log.Debugf("Skipping orphan processing for block %s because it is already an orphan", blockHash)
		return false, nil
	}

	if block.Header.Version() != constants.BlockVersion {
		log.Debugf("Skipping orphan processing for block %s because it is wrong block version", blockHash)
		return false, nil
	}

	if block.PoWHash == "" && block.Header.Version() >= constants.BlockVersion {
		log.Debugf("Skipping orphan processing for block %s because it is missing pow hash", blockHash)
		return false, nil
	}

	// Add the block to the orphan set if it's within orphan resolution range
	isBlockInOrphanResolutionRange, err := flow.isBlockInOrphanResolutionRange(blockHash)
	if err != nil {
		return false, err
	}
	if isBlockInOrphanResolutionRange {
		if flow.Config().NetParams().DisallowDirectBlocksOnTopOfGenesis && !flow.Config().AllowSubmitBlockWhenNotSynced {
			isGenesisVirtualSelectedParent, err := flow.isGenesisVirtualSelectedParent()
			if err != nil {
				return false, err
			}

			if isGenesisVirtualSelectedParent {
				log.Infof("Cannot process orphan %s for a node with only the genesis block. The node needs to IBD to the recent pruning point before normal operation can resume.", blockHash)
				return false, nil
			}
		}
		added, err := flow.AddOrphan(block)
		if err != nil {
			return false, err
		}
		if !added {
			log.Debugf("Block %s is no longer an orphan: its missing parents were added meanwhile", blockHash)
			return true, nil
		}
		log.Debugf("Requesting block %s missing ancestors", blockHash)
		return false, flow.AddOrphanRootsToQueue(blockHash)
	}

	// Start IBD unless we already are in IBD

	// Send the block to IBD flow via the IBDRequestChannel.
	// Note that this is a non-blocking send, since if IBD is already running, there is no need to trigger it
	select {
	case flow.peer.IBDRequestChannel() <- block:
	default:
	}
	return false, nil
}

func (flow *handleRelayInvsFlow) isGenesisVirtualSelectedParent() (bool, error) {
	virtualSelectedParent, err := flow.Domain().Consensus().GetVirtualSelectedParent()
	if err != nil {
		return false, err
	}

	return virtualSelectedParent.Equal(flow.Config().NetParams().GenesisHash), nil
}

func (flow *handleRelayInvsFlow) isChildOfGenesis(block *externalapi.DomainBlock) bool {
	parents := block.Header.DirectParents()
	return len(parents) == 1 && parents[0].Equal(flow.Config().NetParams().GenesisHash)
}

// isBlockInOrphanResolutionRange finds out whether the given blockHash should be
// retrieved via the unorphaning mechanism or via IBD. This method sends a
// getBlockLocator request to the peer with a limit of orphanResolutionRange.
// In the response, if we know none of the hashes, we should retrieve the given
// blockHash via IBD. Otherwise, via unorphaning.
func (flow *handleRelayInvsFlow) isBlockInOrphanResolutionRange(blockHash *externalapi.DomainHash) (bool, error) {
	err := flow.sendGetBlockLocator(blockHash, orphanResolutionRange)
	if err != nil {
		return false, err
	}

	blockLocatorHashes, err := flow.receiveBlockLocator()
	if err != nil {
		return false, err
	}
	for _, blockLocatorHash := range blockLocatorHashes {
		blockInfo, err := flow.Domain().Consensus().GetBlockInfo(blockLocatorHash)
		if err != nil {
			return false, err
		}
		if blockInfo.Exists && blockInfo.BlockStatus != externalapi.StatusHeaderOnly {
			return true, nil
		}
	}
	return false, nil
}

func (flow *handleRelayInvsFlow) isOrphanRootInQueue(root *externalapi.DomainHash) bool {
	for _, invRelayBlock := range flow.invsQueue {
		if invRelayBlock.Hash.Equal(root) {
			return true
		}
	}
	return false
}

func (flow *handleRelayInvsFlow) AddOrphanRootsToQueue(orphan *externalapi.DomainHash) error {
	orphanRoots, orphanExists, err := flow.GetOrphanRoots(orphan)
	if err != nil {
		return err
	}

	if !orphanExists {
		log.Debugf("Orphan block %s was missing from the orphan pool while requesting for its roots. This "+
			"probably happened because it was randomly evicted immediately after it was added.", orphan)
	}

	if len(orphanRoots) == 0 {
		// In some rare cases we get here when there are no orphan roots already
		return nil
	}
	log.Debugf("Block %s has %d missing ancestors. Adding them to the invs queue...", orphan, len(orphanRoots))

	invMessages := make([]invRelayBlock, 0, len(orphanRoots))
	for _, root := range orphanRoots {
		if flow.isOrphanRootInQueue(root) {
			log.Debugf("Skip adding duplicate missing ancestor %s to the invs queue", root)
			continue
		}
		log.Debugf("Adding missing ancestor %s to the invs queue", root)
		invMessages = append(invMessages, invRelayBlock{Hash: root, IsOrphanRoot: true})
	}

	flow.invsQueue = append(invMessages, flow.invsQueue...)
	return nil
}
