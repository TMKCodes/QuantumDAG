package explorer

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
	"github.com/pkg/errors"
)

const (
	chainBlocksPerCall = 200
	utxosPerCall       = 10_000
	// pollInterval is how often the indexer asks without a new block having been announced.
	pollInterval = 500 * time.Millisecond
	// retryDelay is how long it waits after a mistake.
	retryDelay = 2 * time.Second
	// progressInterval is how often it logs how far it is while catching up.
	progressInterval = 10 * time.Second
)

// ChainChange is what an applied answer of the node changed.
type ChainChange struct {
	Removed []Hash
	Added   []ChainChangeBlock
	State   *State
}

// ChainChangeBlock is a block that joined the selected chain.
type ChainChangeBlock struct {
	Hash      Hash
	BlueScore uint64
	Merged    []MergedBlock
}

// indexer follows the node's selected chain. It has one place where it stands, the last chain block it applied, and
// every step from there is one atomic write. A block is stored when the chain merges it, together with what became
// of its transactions, so nothing is ever half known, stored twice or left for another pass.
type indexer struct {
	store         *Store
	node          *nodePool
	params        *dagconfig.Params
	allowUnsynced bool
	onChange      func(*ChainChange) // called while the index is close to the node's tip

	wake  chan struct{}
	atTip atomic.Bool

	statusMutex sync.Mutex
	problem     string
}

func newIndexer(store *Store, node *nodePool, params *dagconfig.Params, allowUnsynced bool, onChange func(*ChainChange)) *indexer {
	return &indexer{
		store: store, node: node, params: params, allowUnsynced: allowUnsynced, onChange: onChange,
		wake: make(chan struct{}, 1),
	}
}

// announced tells the indexer that the node has something new. It returns whether the block is one to show right away:
// while the index or the node itself catches up, the new blocks are old ones.
func (x *indexer) announced() bool {
	select {
	case x.wake <- struct{}{}:
	default:
	}
	return x.atTip.Load()
}

func (x *indexer) setProblem(problem string) {
	x.statusMutex.Lock()
	defer x.statusMutex.Unlock()
	x.problem = problem
}

// status returns whether the index is at the node's tip, and what keeps it from getting there.
func (x *indexer) status() (atTip bool, problem string) {
	x.statusMutex.Lock()
	defer x.statusMutex.Unlock()
	return x.atTip.Load(), x.problem
}

func sleep(ctx context.Context, duration time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(duration):
	}
}

// run follows the chain until ctx is done.
func (x *indexer) run(ctx context.Context) {
	for ctx.Err() == nil {
		err := x.follow(ctx)
		if ctx.Err() != nil {
			return
		}
		x.atTip.Store(false)
		x.setProblem(err.Error())
		delay := retryDelay
		if errors.Is(err, errInconsistent) {
			log.Errorf("The index stopped: %s. It keeps trying, but if this does not go away the index has to be made "+
				"again with --reindex", err)
			delay = time.Minute
		} else {
			log.Warnf("Cannot follow the node: %s", err)
		}
		sleep(ctx, delay)
	}
}

// follow returns only with an error.
func (x *indexer) follow(ctx context.Context) error {
	view := x.store.View()
	state, err := view.State()
	view.Close()
	if err != nil {
		return err
	}
	isOld := state != nil && state.Schema == upgradableSchema
	if state != nil && (state.Schema != schemaVersion && !isOld || state.Network != x.params.Name || state.Genesis != x.params.GenesisHash.String()) {
		return errors.Wrapf(errInconsistent, "this is an index of %s with genesis %s in format %d, not of %s with genesis %s in format %d",
			state.Network, state.Genesis, state.Schema, x.params.Name, x.params.GenesisHash, schemaVersion)
	}
	if state != nil && (isOld || state.OmittingSignatures) {
		// Not a problem: the website takes one for a lost node. The index is only behind until this is done.
		x.setProblem("")
		if state, err = x.store.upgrade(ctx, state); err != nil {
			return err
		}
	}
	if err := x.checkNode(ctx); err != nil {
		return err
	}
	if state == nil || state.Importing {
		state, err = x.importBalances(ctx, state)
		if err != nil {
			return err
		}
	}

	next := x.fetch(ctx, state.Cursor)
	lastProgress := time.Now()
	for {
		answer := <-next
		if answer.err != nil {
			return answer.err
		}
		updates := answer.updates
		if updates.StartHashUnknown {
			log.Warnf("The node does not know block %s any more, the last one in the index", state.Cursor)
			state, err = x.importBalances(ctx, state)
			if err != nil {
				return err
			}
			next = x.fetch(ctx, state.Cursor)
			continue
		}

		isNews := len(updates.Added)+len(updates.RemovedChainBlockHashes) > 0
		if !updates.IsAtTip && len(updates.Added) > 0 {
			// Ask for the next piece while this one is written.
			next = x.fetch(ctx, updates.Added[len(updates.Added)-1].Hash.String())
		}
		if isNews {
			state, err = x.applyUpdates(state, updates)
			if err != nil {
				return err
			}
		}
		if !updates.IsAtTip {
			if time.Since(lastProgress) > progressInterval {
				lastProgress = time.Now()
				log.Infof("Indexed %d blocks and %d transactions, up to %s", state.Blocks, state.Transactions,
					time.UnixMilli(state.CursorTime).UTC().Format(time.DateTime))
			}
			continue
		}

		if !x.atTip.Swap(true) {
			log.Infof("The index is up to date: blue score %d, %d addresses", state.CursorBlueScore, state.Addresses)
		}
		x.setProblem("")
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-x.wake:
		case <-time.After(pollInterval):
		}
		next = x.fetch(ctx, state.Cursor)
	}
}

type fetched struct {
	updates *appmessage.GetChainUpdatesResponseMessage
	err     error
}

func (x *indexer) fetch(ctx context.Context, startHash string) <-chan fetched {
	result := make(chan fetched, 1)
	spawn("indexer.fetch", func() {
		updates, err := nodeCall(ctx, x.node, func(client *rpcclient.RPCClient) (*appmessage.GetChainUpdatesResponseMessage, error) {
			return client.GetChainUpdates(startHash, chainBlocksPerCall)
		})
		result <- fetched{updates: updates, err: errors.Wrap(err, "GetChainUpdates, which needs a node of the explorer's version")}
	})
	return result
}

// checkNode requires the node to be on the explorer's network and to have caught up with it. Balances read from a
// node that is still syncing would be of long ago, and its pruning point about to be replaced.
func (x *indexer) checkNode(ctx context.Context) error {
	hasWaited := false
	for {
		dagInfo, err := nodeCall(ctx, x.node, func(client *rpcclient.RPCClient) (*appmessage.GetBlockDAGInfoResponseMessage, error) {
			return client.GetBlockDAGInfo()
		})
		if err != nil {
			return err
		}
		if dagInfo.NetworkName != x.params.Name {
			return errors.Errorf("the node at %s is on %s and not on %s", x.node.address, dagInfo.NetworkName, x.params.Name)
		}
		info, err := nodeCall(ctx, x.node, func(client *rpcclient.RPCClient) (*appmessage.GetInfoResponseMessage, error) {
			return client.GetInfo()
		})
		if err != nil {
			return err
		}
		if info.IsSynced || x.allowUnsynced {
			return nil
		}
		x.atTip.Store(false)
		x.setProblem("the node is still syncing")
		if !hasWaited {
			log.Infof("Waiting for the node to be synced")
			hasWaited = true
		}
		sleep(ctx, 5*time.Second)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

// importBalances puts the index at the node's pruning point, with the coins that existed there. state is nil for a
// new index; otherwise the history it has stays, and a gap is noted between its last block and the pruning point.
func (x *indexer) importBalances(ctx context.Context, state *State) (*State, error) {
	if err := x.checkNode(ctx); err != nil {
		return nil, err
	}
	first, err := nodeCall(ctx, x.node, func(client *rpcclient.RPCClient) (*appmessage.GetChainUpdatesResponseMessage, error) {
		return client.GetChainUpdates("", 1)
	})
	if err != nil {
		return nil, err
	}
	pruningPoint := first.PruningPointHash
	var header externalapi.BlockHeader
	switch {
	case len(first.Added) > 0:
		header = appmessage.BlockHeaderToDomainBlockHeader(&first.Added[0].MergedBlocks[0].Block.Header)
	case pruningPoint == x.params.GenesisHash.String():
		header = x.params.GenesisBlock.Header
	default:
		return nil, errors.Errorf("the node has nothing after its pruning point %s yet", pruningPoint)
	}

	gap := Gap{ToBlock: pruningPoint, ToTime: header.TimeInMilliseconds(), ToDAAScore: header.DAAScore()}
	isNew := state == nil
	if isNew {
		state = &State{Schema: schemaVersion, Network: x.params.Name, Genesis: x.params.GenesisHash.String()}
	} else {
		state.Gaps = startGap(state, &gap)
		if gap.FromBlock != "" && header.DAAScore() <= gap.FromDAAScore {
			return nil, errors.Errorf("the node's pruning point is older than the index and its chain another one. " +
				"It is on a branch of the network or was started anew; the index waits for it to come back")
		}
	}
	log.Infof("Reading the balances at the node's pruning point %s", pruningPoint)

	w := newWriter(x.store, state, x.params.PowMax)
	if gap.FromBlock != "" {
		w.day = uint32(gap.ToTime / millisecondsPerDay)
	}
	if !isNew {
		if err := w.resetBalances(); err != nil {
			w.discard()
			return nil, err
		}
	}
	w.state.Importing = true
	w.state.Gaps = append(w.state.Gaps, gap)
	w.state.Cursor, w.state.CursorTime = pruningPoint, gap.ToTime
	w.state.CursorBlueScore, w.state.CursorDAAScore = header.BlueScore(), header.DAAScore()
	day := w.day
	state, err = w.commit()
	if err != nil {
		return nil, err
	}

	var from *appmessage.RPCOutpoint
	coins, lastProgress := 0, time.Now()
	for isLast := false; !isLast; {
		page, err := nodeCall(ctx, x.node, func(client *rpcclient.RPCClient) (*appmessage.GetPruningPointUTXOsResponseMessage, error) {
			return client.GetPruningPointUTXOs(pruningPoint, from, utxosPerCall)
		})
		if err != nil {
			return nil, err
		}
		if page.PruningPointChanged {
			return nil, errors.New("the node is moving its pruning point; the balances are read again once it is done")
		}
		w := newWriter(x.store, state, x.params.PowMax)
		w.day = day
		w.state.Importing = !page.IsLast
		for _, entry := range page.Entries {
			coin := coinOf(entry.UTXOEntry)
			if err := w.importCoin(txIDOf(&entry.Outpoint.TxID), entry.Outpoint.Index, &coin); err != nil {
				w.discard()
				return nil, err
			}
		}
		state, err = w.commit()
		if err != nil {
			return nil, err
		}
		isLast = page.IsLast
		if len(page.Entries) > 0 {
			last := page.Entries[len(page.Entries)-1].Outpoint
			from = &appmessage.RPCOutpoint{TransactionID: last.TxID.String(), Index: last.Index}
		}
		coins += len(page.Entries)
		if time.Since(lastProgress) > progressInterval {
			lastProgress = time.Now()
			log.Infof("Read %d coins of %d addresses", coins, state.Addresses)
		}
	}
	log.Infof("Read %d coins of %d addresses", coins, state.Addresses)
	return state, nil
}

// startGap sets where the gap begins that a new import of the balances leaves, and returns the gaps before it. An
// import that did not finish, or whose pruning point the node pruned before a block after it was applied, left no
// history behind its gap: the new gap takes that one's place and starts where it did.
func startGap(state *State, gap *Gap) []Gap {
	if count := len(state.Gaps); count > 0 {
		last := state.Gaps[count-1]
		if state.Importing || last.ToBlock == state.Cursor {
			gap.FromBlock, gap.FromTime, gap.FromDAAScore = last.FromBlock, last.FromTime, last.FromDAAScore
			return state.Gaps[:count-1]
		}
	}
	gap.FromBlock, gap.FromTime, gap.FromDAAScore = state.Cursor, state.CursorTime, state.CursorDAAScore
	return state.Gaps
}

func (x *indexer) applyUpdates(state *State, updates *appmessage.GetChainUpdatesResponseMessage) (*State, error) {
	change := &ChainChange{}
	for _, removed := range updates.RemovedChainBlockHashes {
		hash, err := ParseHash(removed)
		if err != nil {
			return nil, err
		}
		w := newWriter(x.store, state, x.params.PowMax)
		if err := w.undo(hash); err != nil {
			w.discard()
			return nil, err
		}
		state, err = w.commit()
		if err != nil {
			return nil, err
		}
		change.Removed = append(change.Removed, hash)
	}
	if len(updates.Added) > 0 {
		w := newWriter(x.store, state, x.params.PowMax)
		for _, added := range updates.Added {
			if err := w.apply(added); err != nil {
				w.discard()
				return nil, err
			}
			block := ChainChangeBlock{Hash: hashOf(added.Hash), BlueScore: added.Header.BlueScore}
			for _, merged := range added.MergedBlocks {
				block.Merged = append(block.Merged, MergedBlock{Hash: hashOf(merged.Hash), IsRed: merged.IsRed})
			}
			change.Added = append(change.Added, block)
		}
		var err error
		state, err = w.commit()
		if err != nil {
			return nil, err
		}
	}
	if updates.IsAtTip && x.onChange != nil {
		change.State = state
		x.onChange(change)
	}
	return state, nil
}
