// Package bridge is a stratum server for QuantumDAG miners. It fetches a block template from the node
// for every wallet its miners authorize with, hands the template's pre-PoW hash to the miners as a
// job, checks each submitted share with the node's own HoohashV2 code, and submits the shares that
// meet the network target as blocks. Blocks pay the wallet the miner authorized with: the bridge
// keeps no balances and pays nobody, so it is a solo mining proxy for any number of rigs, not a pool.
package bridge

import (
	nativeerrors "errors"
	"net"
	"net/http"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
	"github.com/QuantumDAG/QDAG/v2/util"
	"github.com/QuantumDAG/QDAG/v2/util/panics"
	"github.com/pkg/errors"
)

// Node is what the bridge needs from the node's RPC client.
type Node interface {
	GetBlockTemplate(payAddress, extraData string) (*appmessage.GetBlockTemplateResponseMessage, error)
	SubmitBlock(block *externalapi.DomainBlock, powHash string) (appmessage.RejectReason, error)
}

// reconnecter is implemented by the RPC client. The bridge reconnects it after a timed-out call, as
// qdagminer does.
type reconnecter interface {
	Reconnect() error
}

// Config configures a Bridge.
type Config struct {
	// Listen is the stratum listen address, such as ":5555".
	Listen string
	// Prefix is the address prefix of the network; miners must authorize with an address of it.
	Prefix util.Bech32Prefix
	// ExtraData goes into the coinbase of every template.
	ExtraData string

	// StartDiff is the share difficulty a miner starts at, and its fixed difficulty without vardiff.
	StartDiff float64
	// VarDiff adjusts each miner's share difficulty toward SharesPerMinute.
	VarDiff         bool
	SharesPerMinute float64
	// Solo sets every miner's share difficulty to the network difficulty, so every share is a block.
	Solo bool

	// ExtranonceSize is how many bytes of extranonce, 0 to 3, each connection is given.
	ExtranonceSize int
	// BigJobRegex selects, by the miner name in mining.subscribe, the miners that get the
	// single-hex-string job format.
	BigJobRegex *regexp.Regexp

	// PollInterval is how often templates are refetched without a new-template notification.
	PollInterval time.Duration
	// MineWhenNotSynced sends jobs even while the node reports itself not synced.
	MineWhenNotSynced bool
	// MaxConnections caps the open miner connections.
	MaxConnections int

	Log *logger.Logger
}

const (
	// jobHistory is how many of its latest jobs a connection may still submit shares for. At ten
	// templates a second that is about three seconds.
	jobHistory = 32
	// vardiffInterval is how often vardiff runs.
	vardiffInterval = 10 * time.Second
	// notSyncedLogInterval rate-limits the not-synced warning.
	notSyncedLogInterval = 10 * time.Second
)

// wallet is the mining state shared by the connections that authorized with one address.
type wallet struct {
	address string
	clients map[*client]struct{}
	job     *job
	// solvedParentsKey is set while a block this wallet found on these parents is being submitted or
	// was accepted. Another block on the same parents would be a sibling of our own with the same
	// transactions, which can never join the selected chain beside it; qdagminer drops those too.
	solvedParentsKey string
}

// Bridge is a stratum server backed by a node.
type Bridge struct {
	cfg   Config
	node  Node
	log   *logger.Logger
	spawn func(name string, f func())
	stats *stats

	listener net.Listener
	quit     chan struct{}
	stopOnce sync.Once

	lock           sync.Mutex
	clients        map[*client]struct{}
	wallets        map[string]*wallet
	nextExtranonce uint64

	jobIDs        atomic.Uint64
	refresh       chan struct{}
	hasTemplate   atomic.Bool
	synced        atomic.Bool
	inIBD         atomic.Bool
	lastSyncedLog time.Time

	// templateLock and submitLock serialize the RPC calls of each kind: the RPC client matches a
	// response to its request only by command, so two concurrent calls of one kind could swap answers.
	templateLock sync.Mutex
	submitLock   sync.Mutex
}

// New returns a Bridge that is not yet listening.
func New(cfg Config, node Node) (*Bridge, error) {
	if cfg.Log == nil {
		return nil, errors.New("a logger is required")
	}
	if cfg.ExtranonceSize < 0 || cfg.ExtranonceSize > 3 {
		return nil, errors.Errorf("extranonce size must be between 0 and 3, got %d", cfg.ExtranonceSize)
	}
	if !(cfg.StartDiff > 0) {
		return nil, errors.Errorf("the start difficulty must be positive, got %g", cfg.StartDiff)
	}
	if cfg.VarDiff && !(cfg.SharesPerMinute > 0) {
		return nil, errors.Errorf("vardiff needs a positive share rate, got %g", cfg.SharesPerMinute)
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 500 * time.Millisecond
	}
	if cfg.MaxConnections <= 0 {
		cfg.MaxConnections = 1024
	}
	if cfg.BigJobRegex == nil {
		cfg.BigJobRegex = regexp.MustCompile(`.*BzMiner.*`)
	}
	return &Bridge{
		cfg:     cfg,
		node:    node,
		log:     cfg.Log,
		spawn:   panics.GoroutineWrapperFunc(cfg.Log),
		stats:   newStats(),
		quit:    make(chan struct{}),
		clients: make(map[*client]struct{}),
		wallets: make(map[string]*wallet),
		refresh: make(chan struct{}, 1),
	}, nil
}

// Start listens for miners and starts fetching templates.
func (b *Bridge) Start() error {
	listener, err := net.Listen("tcp", b.cfg.Listen)
	if err != nil {
		return errors.Wrapf(err, "error listening for stratum on %s", b.cfg.Listen)
	}
	b.listener = listener
	b.log.Infof("Stratum listening on %s", listener.Addr())
	b.spawn("acceptLoop", b.acceptLoop)
	b.spawn("templateLoop", b.templateLoop)
	if b.cfg.VarDiff && !b.cfg.Solo {
		b.spawn("vardiffLoop", b.vardiffLoop)
	}
	return nil
}

// Addr is the address the bridge listens on.
func (b *Bridge) Addr() net.Addr {
	return b.listener.Addr()
}

// Stop closes the listener and every miner connection.
func (b *Bridge) Stop() {
	b.stopOnce.Do(func() {
		close(b.quit)
		if b.listener != nil {
			_ = b.listener.Close()
		}
		b.lock.Lock()
		_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "bridge.Stop.b.lock.Lock")
		clients := make([]*client, 0, len(b.clients))
		for c := range b.clients {
			clients = append(clients, c)
		}
		b.lock.Unlock()
		_lockTiming1()
		for _, c := range clients {
			c.close()
		}
	})
}

// NotifyNewTemplate makes the bridge fetch new templates. Wire it to the node's new-block-template
// notifications.
func (b *Bridge) NotifyNewTemplate() {
	select {
	case b.refresh <- struct{}{}:
	default:
	}
}

// HTTPHandler serves Prometheus metrics at /metrics, and at /readyz 200 when the bridge has work for
// miners and 503 otherwise.
func (b *Bridge) HTTPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", b.stats.handler())
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		if b.hasTemplate.Load() && (b.synced.Load() || b.cfg.MineWhenNotSynced) {
			_, _ = w.Write([]byte("ok\n"))
			return
		}
		http.Error(w, "no work: node not synced or no template yet", http.StatusServiceUnavailable)
	})
	return mux
}

// StatsReport renders a table of the connected workers.
func (b *Bridge) StatsReport() string {
	return b.stats.report()
}

func (b *Bridge) acceptLoop() {
	for {
		conn, err := b.listener.Accept()
		if err != nil {
			select {
			case <-b.quit:
				return
			default:
			}
			var netErr net.Error
			if nativeerrors.As(err, &netErr) && netErr.Timeout() {
				continue
			}
			b.log.Errorf("Stratum accept failed: %s", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		b.lock.Lock()
		_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "bridge.acceptLoop.b.lock.Lock")
		if len(b.clients) >= b.cfg.MaxConnections {
			b.lock.Unlock()
			_lockTiming2()
			b.log.Warnf("Refusing miner %s: %d connections already open", conn.RemoteAddr(), b.cfg.MaxConnections)
			_ = conn.Close()
			continue
		}
		c := newClient(b, conn, b.extranonceLocked())
		b.clients[c] = struct{}{}
		b.lock.Unlock()
		_lockTiming2()
		b.stats.connections.Inc()
		b.spawn("stratumClient", c.run)
	}
}

// extranonceLocked returns the extranonce of a new connection, or "" without extranonces.
func (b *Bridge) extranonceLocked() string {
	if b.cfg.ExtranonceSize == 0 {
		return ""
	}
	space := uint64(1) << (8 * b.cfg.ExtranonceSize)
	value := b.nextExtranonce % space
	b.nextExtranonce++
	return formatExtranonce(value, b.cfg.ExtranonceSize)
}

// authorized moves c to the wallet it authorized with and returns that wallet's current job, if any.
func (b *Bridge) authorized(c *client, previousWallet, address string) *job {
	b.lock.Lock()
	_lockTiming3 := logger.LogAndMeasureExecutionTime(log, "bridge.authorized.b.lock.Lock")
	defer _lockTiming3()
	defer b.lock.Unlock()
	if previous, ok := b.wallets[previousWallet]; ok && previousWallet != address {
		delete(previous.clients, c)
		if len(previous.clients) == 0 {
			delete(b.wallets, previousWallet)
		}
	}
	w, ok := b.wallets[address]
	if !ok {
		w = &wallet{address: address, clients: make(map[*client]struct{})}
		b.wallets[address] = w
	}
	w.clients[c] = struct{}{}
	return w.job
}

// disconnected forgets c.
func (b *Bridge) disconnected(c *client, address string) {
	b.lock.Lock()
	_lockTiming4 := logger.LogAndMeasureExecutionTime(log, "bridge.disconnected.b.lock.Lock")
	defer _lockTiming4()
	defer b.lock.Unlock()
	delete(b.clients, c)
	if w, ok := b.wallets[address]; ok {
		delete(w.clients, c)
		if len(w.clients) == 0 {
			delete(b.wallets, address)
		}
	}
}

func (b *Bridge) templateLoop() {
	ticker := time.NewTicker(b.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-b.quit:
			return
		case <-b.refresh:
			ticker.Reset(b.cfg.PollInterval)
		case <-ticker.C:
		}
		b.refreshTemplates()
	}
}

// refreshTemplates fetches a template for every wallet with miners and sends the ones that changed.
func (b *Bridge) refreshTemplates() {
	b.lock.Lock()
	_lockTiming5 := logger.LogAndMeasureExecutionTime(log, "bridge.refreshTemplates.b.lock.Lock")
	addresses := make([]string, 0, len(b.wallets))
	for address := range b.wallets {
		addresses = append(addresses, address)
	}
	b.lock.Unlock()
	_lockTiming5()
	for _, address := range addresses {
		b.refreshWallet(address)
	}
}

func (b *Bridge) refreshWallet(address string) {
	b.templateLock.Lock()
	_lockTiming6 := logger.LogAndMeasureExecutionTime(log, "bridge.refreshWallet.b.templateLock.Lock")
	template, err := b.node.GetBlockTemplate(address, b.cfg.ExtraData)
	b.templateLock.Unlock()
	_lockTiming6()
	if err != nil {
		if nativeerrors.Is(err, rpcclient.ErrNodeIsInIBD) {
			b.pauseForIBD()
			return
		}
		b.handleNodeError("getting a block template", err)
		return
	}
	block, err := appmessage.RPCBlockToDomainBlock(template.Block, "")
	if err != nil {
		b.log.Errorf("Error decoding the block template for %s: %s", address, err)
		return
	}
	b.hasTemplate.Store(true)
	b.synced.Store(template.IsSynced)
	b.inIBD.Store(false)
	if template.IsSynced {
		b.stats.synced.Set(1)
	} else {
		b.stats.synced.Set(0)
	}

	b.lock.Lock()
	_lockTiming7 := logger.LogAndMeasureExecutionTime(log, "bridge.refreshWallet.b.lock.Lock")
	w, ok := b.wallets[address]
	if !ok {
		b.lock.Unlock()
		_lockTiming7()
		return
	}
	if w.job != nil && w.job.isSynced == template.IsSynced && w.job.block.Header.Equal(block.Header) {
		// Templates are polled far more often than they change; resending one only costs the miners.
		b.lock.Unlock()
		_lockTiming7()
		return
	}
	j := newJob(b.jobIDs.Add(1), address, block, template.IsSynced)
	w.job = j
	if w.solvedParentsKey != "" && w.solvedParentsKey != j.parentsKey {
		w.solvedParentsKey = ""
	}
	clients := make([]*client, 0, len(w.clients))
	for c := range w.clients {
		clients = append(clients, c)
	}
	mayMine := template.IsSynced || b.cfg.MineWhenNotSynced
	logNotSynced := !mayMine && time.Since(b.lastSyncedLog) >= notSyncedLogInterval
	if logNotSynced {
		b.lastSyncedLog = time.Now()
	}
	b.lock.Unlock()
	_lockTiming7()

	b.stats.networkDiff.Set(j.networkDiff)
	if logNotSynced {
		b.log.Warnf("The node is not synced; holding back jobs from %d miners (see --mine-when-not-synced)", len(clients))
	}
	if !mayMine {
		return
	}
	for _, c := range clients {
		c.sendJob(j)
	}
}

func (b *Bridge) pauseForIBD() {
	if b.inIBD.Swap(true) {
		return
	}
	b.hasTemplate.Store(false)
	b.synced.Store(false)
	b.stats.synced.Set(0)

	b.lock.Lock()
	_lockTiming8 := logger.LogAndMeasureExecutionTime(log, "bridge.pauseForIBD.b.lock.Lock")
	clients := make([]*client, 0, len(b.clients))
	for c := range b.clients {
		clients = append(clients, c)
	}
	for _, w := range b.wallets {
		w.job = nil
	}
	b.lock.Unlock()
	_lockTiming8()

	for _, c := range clients {
		c.clearJobs()
	}
}

// submitBlock submits the block a share of j with nonce solved. The share was already counted.
func (b *Bridge) submitBlock(c *client, j *job, nonce uint64, powHash *externalapi.DomainHash) {
	b.lock.Lock()
	_lockTiming9 := logger.LogAndMeasureExecutionTime(log, "bridge.submitBlock.b.lock.Lock")
	w, ok := b.wallets[j.wallet]
	if ok {
		if w.solvedParentsKey == j.parentsKey {
			b.lock.Unlock()
			_lockTiming9()
			b.log.Debugf("Dropping a block of %s on parents it already mined on", j.wallet)
			return
		}
		w.solvedParentsKey = j.parentsKey
	}
	b.lock.Unlock()
	_lockTiming9()

	block := *j.block
	header := block.Header.ToMutable()
	header.SetNonce(nonce)
	block.Header = header.ToImmutable()
	block.PoWHash = powHash.String()
	blockHash := consensushashing.BlockHash(&block)

	b.submitLock.Lock()
	_lockTiming10 := logger.LogAndMeasureExecutionTime(log, "bridge.submitBlock.b.submitLock.Lock")
	rejectReason, err := b.node.SubmitBlock(&block, block.PoWHash)
	b.submitLock.Unlock()
	_lockTiming10()
	if err != nil {
		b.lock.Lock()
		_lockTiming11 := logger.LogAndMeasureExecutionTime(log, "bridge.submitBlock.b.lock.Lock.2")
		if w, ok := b.wallets[j.wallet]; ok && w.solvedParentsKey == j.parentsKey {
			w.solvedParentsKey = ""
		}
		b.lock.Unlock()
		_lockTiming11()
		c.stats(func(ws *workerStats) { b.stats.block(ws, false) })
		switch rejectReason {
		case appmessage.RejectReasonIsInIBD:
			b.log.Warnf("Block %s from %s was rejected because the node is in IBD", blockHash, c)
		case appmessage.RejectReasonBlockInvalid:
			b.log.Warnf("Block %s from %s was rejected: %s", blockHash, c, err)
		default:
			b.handleNodeError("submitting block "+blockHash.String(), err)
		}
		b.NotifyNewTemplate()
		return
	}
	c.stats(func(ws *workerStats) { b.stats.block(ws, true) })
	b.log.Infof("Block %s found by %s (DAA score %d)", blockHash, c, block.Header.DAAScore())
	// The node announces a new template once it has added the block, but until the jobs build on it
	// the miners can only find siblings of it.
	b.NotifyNewTemplate()
}

func (b *Bridge) handleNodeError(action string, err error) {
	switch {
	case nativeerrors.Is(err, router.ErrTimeout):
		b.log.Warnf("Timed out %s; reconnecting to the node", action)
		if r, ok := b.node.(reconnecter); ok {
			if err := r.Reconnect(); err != nil {
				b.log.Errorf("Error reconnecting to the node: %s", err)
			}
		}
	case nativeerrors.Is(err, router.ErrRouteClosed):
		b.log.Debugf("Route closed while %s; the RPC client is most likely reconnecting", action)
	default:
		b.log.Errorf("Error %s: %s", action, err)
	}
}

func (b *Bridge) vardiffLoop() {
	ticker := time.NewTicker(vardiffInterval)
	defer ticker.Stop()
	for {
		select {
		case <-b.quit:
			return
		case now := <-ticker.C:
			b.lock.Lock()
			_lockTiming12 := logger.LogAndMeasureExecutionTime(log, "bridge.vardiffLoop.b.lock.Lock")
			clients := make([]*client, 0, len(b.clients))
			for c := range b.clients {
				clients = append(clients, c)
			}
			b.lock.Unlock()
			_lockTiming12()
			for _, c := range clients {
				c.updateVardiff(now)
			}
		}
	}
}
