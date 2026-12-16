package bridge

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
)

// Kinds of rejected shares, the "type" label of qdag_stratum_invalid_shares_total.
const (
	invalidStale     = "stale"
	invalidDuplicate = "duplicate"
	invalidPoW       = "invalid"
	invalidLowDiff   = "weak"
)

// workerStats counts the work of one wallet.worker. Every connection that authorized as that worker
// holds a reference; the entry and its metric series go away with the last one, so a miner cycling
// worker names can't make the bridge keep state without bound.
type workerStats struct {
	wallet, worker string
	refs           int
	connectedAt    time.Time

	shares, stale, invalid, blocks uint64
	// windowDiff is the difficulty of the shares since the last stats print, for the hashrate.
	windowDiff float64
	lastShare  time.Time
}

type stats struct {
	lock    sync.Mutex
	workers map[string]*workerStats

	windowStart time.Time

	registry      *prometheus.Registry
	shares        *prometheus.CounterVec
	shareDiff     *prometheus.CounterVec
	invalidShares *prometheus.CounterVec
	blocks        *prometheus.CounterVec
	blocksFailed  *prometheus.CounterVec
	jobs          *prometheus.CounterVec
	connections   prometheus.Gauge
	networkDiff   prometheus.Gauge
	synced        prometheus.Gauge
}

func newStats() *stats {
	workerLabels := []string{"wallet", "worker"}
	s := &stats{
		workers:     make(map[string]*workerStats),
		windowStart: time.Now(),
		registry:    prometheus.NewRegistry(),
		shares: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "qdag_stratum_valid_shares_total", Help: "Valid shares found.",
		}, workerLabels),
		shareDiff: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "qdag_stratum_valid_share_difficulty_total", Help: "Sum of the difficulty of valid shares.",
		}, workerLabels),
		invalidShares: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "qdag_stratum_invalid_shares_total", Help: "Rejected shares, by type: stale, duplicate, invalid or weak.",
		}, append(workerLabels, "type")),
		blocks: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "qdag_stratum_blocks_total", Help: "Blocks found and accepted by the node.",
		}, workerLabels),
		blocksFailed: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "qdag_stratum_blocks_rejected_total", Help: "Blocks found but rejected by the node.",
		}, workerLabels),
		jobs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "qdag_stratum_jobs_total", Help: "Jobs sent to miners.",
		}, workerLabels),
		connections: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "qdag_stratum_connections", Help: "Open miner connections.",
		}),
		networkDiff: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "qdag_stratum_network_difficulty", Help: "Network difficulty of the newest template, in share-difficulty units.",
		}),
		synced: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "qdag_stratum_node_synced", Help: "1 if the newest template came from a synced node.",
		}),
	}
	s.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		s.shares, s.shareDiff, s.invalidShares, s.blocks, s.blocksFailed, s.jobs,
		s.connections, s.networkDiff, s.synced,
	)
	return s
}

func workerKey(wallet, worker string) string {
	return wallet + "." + worker
}

// acquire returns the stats of wallet.worker, creating them, and takes a reference to them.
func (s *stats) acquire(wallet, worker string) *workerStats {
	s.lock.Lock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "stats.acquire.s.lock.Lock")
	defer _lockTiming1()
	defer s.lock.Unlock()
	key := workerKey(wallet, worker)
	ws, ok := s.workers[key]
	if !ok {
		ws = &workerStats{wallet: wallet, worker: worker, connectedAt: time.Now()}
		s.workers[key] = ws
	}
	ws.refs++
	return ws
}

// release drops a reference taken by acquire.
func (s *stats) release(ws *workerStats) {
	s.lock.Lock()
	_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "stats.release.s.lock.Lock")
	defer _lockTiming2()
	defer s.lock.Unlock()
	ws.refs--
	if ws.refs > 0 {
		return
	}
	delete(s.workers, workerKey(ws.wallet, ws.worker))
	labels := prometheus.Labels{"wallet": ws.wallet, "worker": ws.worker}
	for _, vec := range []*prometheus.CounterVec{s.shares, s.shareDiff, s.invalidShares, s.blocks, s.blocksFailed, s.jobs} {
		vec.DeletePartialMatch(labels)
	}
}

func (s *stats) share(ws *workerStats, diff float64) {
	s.lock.Lock()
	_lockTiming3 := logger.LogAndMeasureExecutionTime(log, "stats.share.s.lock.Lock")
	ws.shares++
	ws.windowDiff += diff
	ws.lastShare = time.Now()
	s.lock.Unlock()
	_lockTiming3()
	s.shares.WithLabelValues(ws.wallet, ws.worker).Inc()
	s.shareDiff.WithLabelValues(ws.wallet, ws.worker).Add(diff)
}

func (s *stats) invalidShare(ws *workerStats, kind string) {
	s.lock.Lock()
	_lockTiming4 := logger.LogAndMeasureExecutionTime(log, "stats.invalidShare.s.lock.Lock")
	if kind == invalidStale {
		ws.stale++
	} else {
		ws.invalid++
	}
	s.lock.Unlock()
	_lockTiming4()
	s.invalidShares.WithLabelValues(ws.wallet, ws.worker, kind).Inc()
}

func (s *stats) block(ws *workerStats, accepted bool) {
	if !accepted {
		s.blocksFailed.WithLabelValues(ws.wallet, ws.worker).Inc()
		return
	}
	s.lock.Lock()
	_lockTiming5 := logger.LogAndMeasureExecutionTime(log, "stats.block.s.lock.Lock")
	ws.blocks++
	s.lock.Unlock()
	_lockTiming5()
	s.blocks.WithLabelValues(ws.wallet, ws.worker).Inc()
}

func (s *stats) job(ws *workerStats) {
	s.jobs.WithLabelValues(ws.wallet, ws.worker).Inc()
}

// report renders a table of the workers, with the hashrate estimated from the share difficulty since
// the previous report, and starts a new window.
func (s *stats) report() string {
	s.lock.Lock()
	_lockTiming6 := logger.LogAndMeasureExecutionTime(log, "stats.report.s.lock.Lock")
	defer _lockTiming6()
	defer s.lock.Unlock()
	now := time.Now()
	elapsed := now.Sub(s.windowStart).Seconds()
	s.windowStart = now

	workers := make([]*workerStats, 0, len(s.workers))
	for _, ws := range s.workers {
		workers = append(workers, ws)
	}
	sort.Slice(workers, func(i, j int) bool {
		return workerKey(workers[i].wallet, workers[i].worker) < workerKey(workers[j].wallet, workers[j].worker)
	})

	var sb strings.Builder
	var total float64
	fmt.Fprintf(&sb, "%-24s | %12s | %20s | %8s | %s\n", "worker", "hashrate", "shares/stale/invalid", "blocks", "uptime")
	for _, ws := range workers {
		hashrate := 0.0
		if elapsed > 0 {
			hashrate = ws.windowDiff * hashesPerDiff1 / elapsed
		}
		total += hashrate
		ws.windowDiff = 0
		name := ws.worker
		if name == "" {
			name = "(no name)"
		}
		fmt.Fprintf(&sb, "%-24s | %12s | %20s | %8d | %s\n", truncate(name, 24), formatHashrate(hashrate),
			fmt.Sprintf("%d/%d/%d", ws.shares, ws.stale, ws.invalid), ws.blocks, now.Sub(ws.connectedAt).Round(time.Second))
	}
	fmt.Fprintf(&sb, "%-24s | %12s |", fmt.Sprintf("total (%d workers)", len(workers)), formatHashrate(total))
	return sb.String()
}

func (s *stats) handler() http.Handler {
	return promhttp.HandlerFor(s.registry, promhttp.HandlerOpts{})
}

func formatHashrate(hashesPerSecond float64) string {
	units := []string{"H/s", "KH/s", "MH/s", "GH/s", "TH/s", "PH/s"}
	i := 0
	for hashesPerSecond >= 1000 && i < len(units)-1 {
		hashesPerSecond /= 1000
		i++
	}
	return fmt.Sprintf("%.2f %s", hashesPerSecond, units[i])
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
