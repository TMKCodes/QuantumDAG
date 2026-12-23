// Package explorer is a block explorer's backend in one program: it follows a node's selected chain into its own
// database and answers a REST API, Socket.IO and server-sent events from that.
package explorer

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/coinbasemanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/util/txmass"
	"github.com/cockroachdb/pebble/v2"
)

// Config is what an explorer needs to know.
type Config struct {
	Params *dagconfig.Params
	// DataDir is where the database goes. Empty keeps it in memory, for tests.
	DataDir string
	// CacheMB is how much memory the database uses to keep what is read often.
	CacheMB int64
	// NodeAddress is the host:port of the node's RPC.
	NodeAddress string
	// NodeConnections is how many calls to the node can run at once.
	NodeConnections int
	// AllowUnsyncedNode starts the index although the node says it is not synced, as one alone on a new network does.
	AllowUnsyncedNode bool
	// Tags names addresses.
	Tags map[string]string
	// PriceURL answers with JSON that has the coin's price in dollars at PriceField, such as "data.usd".
	PriceURL, PriceField string
}

// Explorer is a running explorer.
type Explorer struct {
	config  *Config
	params  *dagconfig.Params
	store   *Store
	cache   *pebble.Cache
	node    *nodePool // for the API
	follow  *nodePool // for the indexer
	indexer *indexer
	tips    *tipCache
	hub     *hub
	sockets *socketServer
	mass    *txmass.Calculator
	prices  *priceSource
	answers *answerCache
	started time.Time

	ctx       context.Context
	stop      context.CancelFunc
	waitGroup sync.WaitGroup

	// eventsMutex keeps what is told about a block in order: that it is new, and then what the chain made of it.
	eventsMutex sync.Mutex

	lastBlocksMutex sync.Mutex
	lastBlocks      []*newBlockJSON
}

// New opens the database. Start starts working.
func New(config *Config) (*Explorer, error) {
	cache := pebble.NewCache(max(config.CacheMB, 8) << 20)
	path := config.DataDir
	options := &pebble.Options{Cache: cache, Logger: databaseLogger{}}
	if path == "" {
		options.FS = memoryFS()
	} else {
		path = filepath.Join(path, "index")
	}
	store, err := OpenStore(path, options)
	if err != nil {
		cache.Unref()
		return nil, err
	}

	e := &Explorer{
		config: config, params: config.Params, store: store, cache: cache,
		node:    newNodePool(config.NodeAddress, max(config.NodeConnections, 1), nodeCallTimeout),
		follow:  newNodePool(config.NodeAddress, 1, indexerCallTimeout),
		tips:    newTipCache(),
		hub:     newHub(),
		mass:    txmass.NewCalculator(config.Params.MassPerTxByte, config.Params.MassPerScriptPubKeyByte, config.Params.MassPerSigOp),
		prices:  newPriceSource(config.PriceURL, config.PriceField),
		answers: newAnswerCache(),
		started: time.Now(),
	}
	e.sockets = newSocketServer(e)
	e.indexer = newIndexer(store, e.follow, config.Params, config.AllowUnsyncedNode, e.chainChanged)
	e.ctx, e.stop = context.WithCancel(context.Background())
	return e, nil
}

// Start follows the node in the background.
func (e *Explorer) Start() {
	e.run("Explorer.index", func() { e.indexer.run(e.ctx) })
	e.run("Explorer.watchBlocks", func() { watchBlocks(e.ctx, e.node, e.indexer.announced, e.blockAdded) })
	e.run("Explorer.tick", e.tick)
	e.run("Explorer.prices", func() { e.prices.run(e.ctx) })
}

func (e *Explorer) run(name string, f func()) {
	e.waitGroup.Add(1)
	spawn(name, func() {
		defer e.waitGroup.Done()
		f()
	})
}

// Interrupt ends the background work and the live connections, without waiting for either.
func (e *Explorer) Interrupt() { e.stop() }

// Stop ends the background work and closes the database. The HTTP server has to be stopped before.
func (e *Explorer) Stop() error {
	e.stop()
	e.waitGroup.Wait()
	e.follow.close()
	e.node.close()
	err := e.store.Close()
	e.cache.Unref()
	return err
}

// chainEventJSON is the "chain" event.
type chainEventJSON struct {
	Removed []string         `json:"removed"`
	Added   []chainAddedJSON `json:"added"`
}

type chainAddedJSON struct {
	Hash      string           `json:"hash"`
	BlueScore uint64           `json:"blueScore"`
	Merged    []mergedHashJSON `json:"merged"`
}

type mergedHashJSON struct {
	Hash  string `json:"hash"`
	IsRed bool   `json:"isRed"`
}

func (e *Explorer) chainChanged(change *ChainChange) {
	e.eventsMutex.Lock()
	defer e.eventsMutex.Unlock()
	e.tips.merged(change)
	event := chainEventJSON{Removed: hexes(change.Removed), Added: make([]chainAddedJSON, len(change.Added))}
	for i, added := range change.Added {
		event.Added[i] = chainAddedJSON{Hash: added.Hash.String(), BlueScore: added.BlueScore, Merged: make([]mergedHashJSON, len(added.Merged))}
		for j, merged := range added.Merged {
			event.Added[i].Merged[j] = mergedHashJSON{Hash: merged.Hash.String(), IsRed: merged.IsRed}
		}
	}
	e.hub.publish("chain", event)
}

func (e *Explorer) blockAdded(block *fullBlock) {
	e.eventsMutex.Lock()
	defer e.eventsMutex.Unlock()
	summary := e.summarize(block.hash, block.record, block.transactions[0])
	// The block had to be fetched, and the indexer can have been faster
	view := e.store.View()
	defer view.Close()
	merge, err := view.Merge(block.hash)
	if err != nil {
		log.Errorf("Cannot read the block %s: %+v", block.hash, err)
		return
	}
	chain, err := view.ChainBlock(summary.BlueScore, block.hash)
	if err != nil {
		log.Errorf("Cannot read the block %s: %+v", block.hash, err)
		return
	}
	summary.IsChainBlock = chain != nil
	if merge != nil {
		summary.IsMerged, summary.IsRed = true, merge.IsRed
	} else {
		e.tips.add(block)
	}
	e.hub.publish("block", summary)
	e.announceNewBlock(block, summary)
}

// tick publishes the numbers that change all the time to those who listen.
func (e *Explorer) tick() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for second := 0; ; second++ {
		select {
		case <-e.ctx.Done():
			return
		case <-ticker.C:
		}
		if e.hub.count() > 0 {
			view := e.store.View()
			overview, err := e.overview(e.ctx, view)
			view.Close()
			if err == nil {
				e.hub.publish("overview", overview)
			}
		}
		e.sockets.tick(second)
	}
}

// blocksPerSecond is how many blocks the network aims for.
func (e *Explorer) blocksPerSecond() float64 {
	return float64(time.Second) / float64(e.params.TargetTimePerBlock)
}

// secondsPerYear is the year of the emission schedule.
const secondsPerYear = 31_557_600

func (e *Explorer) blocksPerYear() uint64 {
	return uint64(secondsPerYear * time.Second / e.params.TargetTimePerBlock)
}

// maxSupply is what the emission schedule adds up to, if every block pays its full reward.
func maxSupply(params *dagconfig.Params, blocksPerYear uint64) uint64 {
	supply := params.DeflationaryPhaseDaaScore * params.PreDeflationaryPhaseBaseSubsidy
	for year := range uint64(1000) {
		subsidy := coinbasemanager.BlockSubsidy(params, params.DeflationaryPhaseDaaScore+year*blocksPerYear)
		if subsidy == 0 {
			break
		}
		supply += subsidy * blocksPerYear
		if supply > constants.MaxSompi {
			return constants.MaxSompi
		}
	}
	return supply
}

// nextReduction returns the DAA score at which the block reward changes next and the reward from then on. There is
// none at the end of the schedule.
func (e *Explorer) nextReduction(daaScore uint64) (atDAAScore, reward uint64, exists bool) {
	current := coinbasemanager.BlockSubsidy(e.params, daaScore)
	if daaScore < e.params.DeflationaryPhaseDaaScore {
		return e.params.DeflationaryPhaseDaaScore, coinbasemanager.BlockSubsidy(e.params, e.params.DeflationaryPhaseDaaScore), true
	}
	perYear := e.blocksPerYear()
	year := (daaScore - e.params.DeflationaryPhaseDaaScore) / perYear
	for i := range uint64(1000) {
		at := e.params.DeflationaryPhaseDaaScore + (year+1+i)*perYear
		if next := coinbasemanager.BlockSubsidy(e.params, at); next != current {
			return at, next, true
		}
	}
	return 0, 0, false
}
