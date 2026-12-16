// loadmonitor watches a set of nodes during a transaction load test and reports, every interval:
// blocks and transactions per block, transactions accepted by virtual per second, how many included
// transactions were redundant (included by more than one block), and, per node, the mempool size,
// virtual DAA score, tip count and GetBlockTemplate latency.
//
// The first --rpcserver provides the block and acceptance notifications. Run it next to
// cmd/rothschild; see tools/loadtest/README.md.
package main

import (
	"encoding/csv"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
	"github.com/jessevdk/go-flags"
)

type config struct {
	RPCServers []string      `short:"s" long:"rpcserver" description:"Node RPC address; repeat for every node. The first one provides the notifications" required:"true"`
	PayAddress string        `long:"pay-address" description:"Address to request block templates for; leave empty to skip template timing"`
	Interval   time.Duration `long:"interval" default:"10s" description:"Report interval"`
	CSV        string        `long:"csv" description:"Append the reports to this CSV file"`
	Duration   time.Duration `long:"duration" description:"Stop after this long (0 runs until interrupted)"`
}

// stats is reset at every report.
type stats struct {
	blocks          int
	txOccurrences   int // non-coinbase transactions in added blocks, counting repeats
	firstInclusions int // transactions included for the first time
	maxTxsInBlock   int
	accepted        int // non-coinbase transactions accepted by chain blocks added, minus removed ones
	chainAdded      int
	chainRemoved    int
}

type monitor struct {
	mu            sync.Mutex
	cur           stats
	included      map[string]time.Time // first inclusion time, pruned after includeMemory
	coinbases     map[string]time.Time
	acceptedBy    map[string]int // chain block hash -> non-coinbase transactions it accepted
	acceptedTimes map[string]time.Time
	totalAccepted int
	totalIncluded int
}

const includeMemory = 15 * time.Minute

func main() {
	cfg := &config{}
	if _, err := flags.Parse(cfg); err != nil {
		os.Exit(1)
	}

	clients := make([]*rpcclient.RPCClient, len(cfg.RPCServers))
	for i, address := range cfg.RPCServers {
		client, err := rpcclient.NewRPCClient(address)
		if err != nil {
			fmt.Fprintf(os.Stderr, "connecting to %s: %s\n", address, err)
			os.Exit(1)
		}
		client.SetTimeout(30 * time.Second)
		clients[i] = client
	}
	// Template polling gets its own connections so a slow template does not delay the other probes.
	var templateClients []*rpcclient.RPCClient
	if cfg.PayAddress != "" {
		for _, address := range cfg.RPCServers {
			client, err := rpcclient.NewRPCClient(address)
			if err != nil {
				fmt.Fprintf(os.Stderr, "connecting to %s: %s\n", address, err)
				os.Exit(1)
			}
			client.SetTimeout(30 * time.Second)
			templateClients = append(templateClients, client)
		}
	}

	m := &monitor{
		included:      map[string]time.Time{},
		coinbases:     map[string]time.Time{},
		acceptedBy:    map[string]int{},
		acceptedTimes: map[string]time.Time{},
	}
	notifier, err := rpcclient.NewRPCClient(cfg.RPCServers[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "connecting to %s: %s\n", cfg.RPCServers[0], err)
		os.Exit(1)
	}
	if err := notifier.RegisterForBlockAddedNotifications(m.onBlockAdded); err != nil {
		fmt.Fprintf(os.Stderr, "registering for block added: %s\n", err)
		os.Exit(1)
	}
	if err := notifier.RegisterForVirtualSelectedParentChainChangedNotifications(true, m.onChainChanged); err != nil {
		fmt.Fprintf(os.Stderr, "registering for chain changed: %s\n", err)
		os.Exit(1)
	}

	var csvWriter *csv.Writer
	if cfg.CSV != "" {
		file, err := os.OpenFile(cfg.CSV, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			fmt.Fprintf(os.Stderr, "opening %s: %s\n", cfg.CSV, err)
			os.Exit(1)
		}
		defer file.Close()
		csvWriter = csv.NewWriter(file)
		header := []string{"time", "elapsed_s", "blocks_per_s", "txs_per_block", "max_txs_block", "included_per_s",
			"first_inclusions_per_s", "redundant_share", "accepted_per_s", "chain_added", "chain_removed"}
		for i := range clients {
			n := strconv.Itoa(i)
			header = append(header, "mempool"+n, "daa"+n, "tips"+n, "template_ms"+n)
		}
		_ = csvWriter.Write(header)
		csvWriter.Flush()
	}

	start := time.Now()
	last := start
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	ticker := time.NewTicker(cfg.Interval)
	defer ticker.Stop()

	fmt.Println("time     |  bps | tx/blk  max | incl/s first/s redund | accpt/s | per node: mempool daa tips tmpl_ms")
	for {
		select {
		case <-interrupt:
			return
		case now := <-ticker.C:
			elapsed := now.Sub(last).Seconds()
			last = now
			m.mu.Lock()
			_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "main.main.m.mu.Lock")
			s := m.cur
			m.cur = stats{}
			m.prune(now)
			m.mu.Unlock()
			_lockTiming1()

			nodeFields := make([]string, 0, 4*len(clients))
			var nodeText strings.Builder
			var wg sync.WaitGroup
			results := make([][4]string, len(clients))
			for i := range clients {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					results[i] = probe(clients[i], templateClients, i, cfg.PayAddress)
				}(i)
			}
			wg.Wait()
			for i := range results {
				nodeFields = append(nodeFields, results[i][:]...)
				fmt.Fprintf(&nodeText, " | %s %s %s %s", results[i][0], results[i][1], results[i][2], results[i][3])
			}

			txsPerBlock, redundant := 0.0, 0.0
			if s.blocks > 0 {
				txsPerBlock = float64(s.txOccurrences) / float64(s.blocks)
			}
			if s.txOccurrences > 0 {
				redundant = float64(s.txOccurrences-s.firstInclusions) / float64(s.txOccurrences)
			}
			fmt.Printf("%s | %4.1f | %6.1f %4d | %6.1f %7.1f %5.1f%% | %7.1f%s\n",
				now.Format("15:04:05"), float64(s.blocks)/elapsed, txsPerBlock, s.maxTxsInBlock,
				float64(s.txOccurrences)/elapsed, float64(s.firstInclusions)/elapsed, 100*redundant,
				float64(s.accepted)/elapsed, nodeText.String())
			if csvWriter != nil {
				row := []string{now.Format(time.RFC3339), fmt.Sprintf("%.0f", now.Sub(start).Seconds()),
					fmt.Sprintf("%.2f", float64(s.blocks)/elapsed), fmt.Sprintf("%.1f", txsPerBlock),
					strconv.Itoa(s.maxTxsInBlock), fmt.Sprintf("%.1f", float64(s.txOccurrences)/elapsed),
					fmt.Sprintf("%.1f", float64(s.firstInclusions)/elapsed), fmt.Sprintf("%.4f", redundant),
					fmt.Sprintf("%.1f", float64(s.accepted)/elapsed), strconv.Itoa(s.chainAdded), strconv.Itoa(s.chainRemoved)}
				row = append(row, nodeFields...)
				_ = csvWriter.Write(row)
				csvWriter.Flush()
			}
			if cfg.Duration > 0 && now.Sub(start) >= cfg.Duration {
				return
			}
		}
	}
}

// probe returns mempool size, virtual DAA score, tip count and template latency in milliseconds.
func probe(client *rpcclient.RPCClient, templateClients []*rpcclient.RPCClient, i int, payAddress string) [4]string {
	result := [4]string{"?", "?", "?", "-"}
	if info, err := client.GetInfo(); err == nil {
		result[0] = strconv.FormatUint(info.MempoolSize, 10)
	}
	if dagInfo, err := client.GetBlockDAGInfo(); err == nil {
		result[1] = strconv.FormatUint(dagInfo.VirtualDAAScore, 10)
		result[2] = strconv.Itoa(len(dagInfo.TipHashes))
	}
	if payAddress != "" {
		start := time.Now()
		if _, err := templateClients[i].GetBlockTemplate(payAddress, "loadmonitor"); err == nil {
			result[3] = fmt.Sprintf("%.1f", float64(time.Since(start).Microseconds())/1000)
		}
	}
	return result
}

func (m *monitor) onBlockAdded(notification *appmessage.BlockAddedNotificationMessage) {
	if notification.Block == nil || notification.Block.VerboseData == nil {
		return
	}
	ids := notification.Block.VerboseData.TransactionIDs
	now := time.Now()
	m.mu.Lock()
	_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "main.onBlockAdded.m.mu.Lock")
	defer _lockTiming2()
	defer m.mu.Unlock()
	m.cur.blocks++
	if len(ids) == 0 {
		return
	}
	m.coinbases[ids[0]] = now
	txs := ids[1:]
	m.cur.txOccurrences += len(txs)
	if len(txs) > m.cur.maxTxsInBlock {
		m.cur.maxTxsInBlock = len(txs)
	}
	for _, id := range txs {
		if _, seen := m.included[id]; !seen {
			m.included[id] = now
			m.cur.firstInclusions++
			m.totalIncluded++
		}
	}
}

func (m *monitor) onChainChanged(notification *appmessage.VirtualSelectedParentChainChangedNotificationMessage) {
	now := time.Now()
	m.mu.Lock()
	_lockTiming3 := logger.LogAndMeasureExecutionTime(log, "main.onChainChanged.m.mu.Lock")
	defer _lockTiming3()
	defer m.mu.Unlock()
	for _, removed := range notification.RemovedChainBlockHashes {
		m.cur.chainRemoved++
		if n, ok := m.acceptedBy[removed]; ok {
			m.cur.accepted -= n
			m.totalAccepted -= n
			delete(m.acceptedBy, removed)
			delete(m.acceptedTimes, removed)
		}
	}
	m.cur.chainAdded += len(notification.AddedChainBlockHashes)
	for _, accepted := range notification.AcceptedTransactionIDs {
		n := 0
		for _, id := range accepted.AcceptedTransactionIDs {
			if _, isCoinbase := m.coinbases[id]; !isCoinbase {
				n++
			}
		}
		m.acceptedBy[accepted.AcceptingBlockHash] = n
		m.acceptedTimes[accepted.AcceptingBlockHash] = now
		m.cur.accepted += n
		m.totalAccepted += n
	}
}

// prune forgets inclusions and acceptances old enough that no block can repeat them. The caller holds mu.
func (m *monitor) prune(now time.Time) {
	for id, t := range m.included {
		if now.Sub(t) > includeMemory {
			delete(m.included, id)
		}
	}
	for id, t := range m.coinbases {
		if now.Sub(t) > includeMemory {
			delete(m.coinbases, id)
		}
	}
	for hash, t := range m.acceptedTimes {
		if now.Sub(t) > includeMemory {
			delete(m.acceptedTimes, hash)
			delete(m.acceptedBy, hash)
		}
	}
}
