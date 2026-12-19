package main

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/os/signal"
	"github.com/QuantumDAG/QDAG/v2/util/panics"
	"github.com/QuantumDAG/QDAG/v2/util/profiling"
	"github.com/pkg/errors"
)

func main() {
	interrupt := signal.InterruptListener()
	cfg, err := parseConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error parsing config: %+v\n", err)
		os.Exit(1)
	}
	defer backendLog.Close()
	defer panics.HandlePanic(log, "MAIN", nil)

	if cfg.Profile != "" {
		profiling.Start(cfg.Profile, log)
	}

	err = run(cfg, interrupt)
	if err != nil {
		log.Criticalf("%+v", err)
		backendLog.Close()
		os.Exit(1)
	}
}

func run(cfg *configFlags, interrupt <-chan struct{}) error {
	params := cfg.NetParams()
	w, err := openWalletFromConfig(cfg)
	if err != nil {
		return err
	}

	control, err := connect(cfg, cfg.RPCServers[0])
	if err != nil {
		return err
	}
	defer control.Close()

	dagInfo, err := control.GetBlockDAGInfo()
	if err != nil {
		return errors.Wrap(err, "GetBlockDAGInfo")
	}
	if dagInfo.NetworkName != params.Name {
		return errors.Errorf("%s is on %s, but this run is configured for %s", cfg.RPCServers[0],
			dagInfo.NetworkName, params.Name)
	}

	keys, chosen, err := chooseKeys(control, w, cfg.AddressIndex)
	if err != nil {
		return err
	}
	logSelection(keys, chosen)
	err = keys.setSpendAddresses(params.Prefix, cfg.SpendAddresses)
	if err != nil {
		return err
	}
	builder, err := newTxBuilder(cfg, keys, params)
	if err != nil {
		return err
	}
	pool := newCoinPool(cfg.InputMinAgeDAA+cfg.AgeMarginDAA, params.BlockCoinbaseMaturity, builder.minUsable())
	pool.setVirtualDAAScore(dagInfo.VirtualDAAScore)
	if params.Name == dagconfig.MainnetParams.Name {
		log.Warnf("Running on mainnet: every transaction pays a real fee, and payments to --spend-address " +
			"leave this key. Use --testnet, --devnet or --simnet for stress tests")
	}

	address := keys.myAddress.EncodeAddress()
	err = control.RegisterForVirtualDaaScoreChangedNotifications(
		func(notification *appmessage.VirtualDaaScoreChangedNotificationMessage) {
			pool.setVirtualDAAScore(notification.VirtualDaaScore)
		})
	if err != nil {
		return errors.Wrap(err, "registering for virtual DAA score notifications")
	}
	err = control.RegisterForUTXOsChangedNotifications([]string{address},
		func(notification *appmessage.UTXOsChangedNotificationMessage) {
			err := pool.applyNotification(notification, time.Now())
			if err != nil {
				log.Errorf("Ignoring a UTXOsChanged notification: %s", err)
			}
		})
	if err != nil {
		return errors.Wrap(err, "registering for UTXO notifications (is the node running with --utxoindex?)")
	}

	err = refreshPool(control, pool, address, cfg.UTXOLimit)
	if err != nil {
		return err
	}
	counts := pool.counts()
	log.Infof("Spending from %s (%s) on %s: %d coins, %.8f QDAG, %d spendable now", address, keys.keyType,
		params.Name, counts.total, float64(counts.value)/constants.SompiPerQuantumDAG, counts.ready)
	log.Infof("Target %s tx/s with %d workers over %d node(s); pool target %d coins; coins are spent %d DAA "+
		"units after acceptance", describeTPS(cfg.targetTPS), cfg.Workers, len(cfg.RPCServers), cfg.UTXOPool,
		cfg.InputMinAgeDAA+cfg.AgeMarginDAA+1)
	if counts.total == 0 {
		log.Warnf("%s holds no coins. Send it some (qdagwallet send --to-address %s); they are used once "+
			"%d DAA units old", address, address, cfg.InputMinAgeDAA+cfg.AgeMarginDAA+1)
	}

	clients := make([]*rpcclient.RPCClient, cfg.Workers)
	for i := range clients {
		server := cfg.RPCServers[i%len(cfg.RPCServers)]
		clients[i], err = connect(cfg, server)
		if err != nil {
			for _, client := range clients[:i] {
				_ = client.Close()
			}
			return err
		}
	}
	defer func() {
		for _, client := range clients {
			_ = client.Close()
		}
	}()

	g := newGenerator(cfg, pool, builder)
	var tokens chan struct{}
	if cfg.targetTPS > 0 {
		tokens = make(chan struct{}, cfg.Workers)
		spawn("pace", func() { g.pace(tokens) })
	}

	var workers sync.WaitGroup
	for i, client := range clients {
		server := cfg.RPCServers[i%len(cfg.RPCServers)]
		workers.Add(1)
		spawn("work", func() {
			defer workers.Done()
			g.work(client, server, tokens, uint64(i))
		})
	}

	maintenanceDone := make(chan struct{})
	spawn("maintain", func() {
		defer close(maintenanceDone)
		maintain(cfg, g, control, address)
	})

	var deadline <-chan time.Time
	if cfg.Duration > 0 {
		deadline = time.After(cfg.Duration)
	}
	select {
	case <-interrupt:
		log.Infof("Interrupted, stopping")
	case <-deadline:
		log.Infof("Ran for %s, stopping", cfg.Duration)
	case <-g.stop:
		log.Infof("Submitted %d transactions, stopping", cfg.MaxTransactions)
	}
	g.requestStop()
	workers.Wait()
	<-maintenanceDone
	return nil
}

func logSelection(keys *runKeys, chosen selection) {
	qdag := func(sompi uint64) float64 { return float64(sompi) / constants.SompiPerQuantumDAG }
	switch {
	case chosen.requested:
		log.Infof("Spending the wallet's %s (--address-index)", chosen.location)
	case chosen.balance > 0:
		log.Infof("Spending the wallet's %s, its %s address holding the most coins: %.8f QDAG",
			chosen.location, keys.keyType, qdag(chosen.balance))
	default:
		log.Infof("None of the wallet's %s addresses holds coins; using its %s %s", joinKeyTypes(chosen.searched),
			keys.keyType, chosen.location)
	}
	if chosen.otherFunded > 0 {
		log.Infof("%d other %s address(es) of the wallet hold %.8f QDAG. A run spends one address: send to %s "+
			"to use them", chosen.otherFunded, joinKeyTypes(chosen.searched), qdag(chosen.otherBalance),
			keys.myAddress)
	}
	if chosen.stranded > 0 {
		log.Warnf("The wallet holds %.8f QDAG on P2PKH or P2SH addresses, which rothschild cannot spend; "+
			"send some to %s", qdag(chosen.stranded), keys.myAddress)
	}
}

// joinKeyTypes names key types for a log line: "schnorr" or "schnorr or mldsa44".
func joinKeyTypes(kinds []keyType) string {
	names := make([]string, len(kinds))
	for i, kind := range kinds {
		names[i] = string(kind)
	}
	return strings.Join(names, " or ")
}

func connect(cfg *configFlags, server string) (*rpcclient.RPCClient, error) {
	rpcAddress, err := cfg.NetParams().NormalizeRPCServerAddress(server)
	if err != nil {
		return nil, err
	}
	client, err := rpcclient.NewRPCClient(rpcAddress)
	if err != nil {
		return nil, errors.Wrapf(err, "connecting to %s", rpcAddress)
	}
	client.SetTimeout(time.Minute)
	return client, nil
}

// maintain keeps the pool honest: it gives back coins whose transaction was never accepted, reloads
// the UTXO set to recover from missed notifications and reorgs, polls virtual's DAA score in case its
// notifications stop, and logs statistics.
func maintain(cfg *configFlags, g *generator, control *rpcclient.RPCClient, address string) {
	statsTicker := time.NewTicker(cfg.StatsInterval)
	defer statsTicker.Stop()
	housekeepingTicker := time.NewTicker(5 * time.Second)
	defer housekeepingTicker.Stop()
	var refresh <-chan time.Time
	if cfg.RefreshInterval > 0 {
		refreshTicker := time.NewTicker(cfg.RefreshInterval)
		defer refreshTicker.Stop()
		refresh = refreshTicker.C
	}

	previous := g.snapshot()
	for {
		select {
		case <-g.stop:
			g.logStats(previous, g.snapshot())
			return
		case <-statsTicker.C:
			current := g.snapshot()
			g.logStats(previous, current)
			previous = current
		case now := <-housekeepingTicker.C:
			if expired := g.pool.expirePending(now, cfg.PendingTimeout); expired > 0 {
				log.Warnf("%d coins were pending for over %s without their transaction being accepted; "+
					"spending them again", expired, cfg.PendingTimeout)
			}
			dagInfo, err := control.GetBlockDAGInfo()
			if err != nil {
				log.Warnf("GetBlockDAGInfo: %s", err)
				continue
			}
			g.pool.setVirtualDAAScore(dagInfo.VirtualDAAScore)
		case <-refresh:
			err := refreshPool(control, g.pool, address, cfg.UTXOLimit)
			if err != nil {
				log.Warnf("Reloading the UTXO set: %s", err)
			}
		}
	}
}

func refreshPool(client *rpcclient.RPCClient, pool *coinPool, address string, limit uint32) error {
	fetchStart := time.Now()
	response, err := client.GetUTXOsByAddresses([]string{address}, limit)
	if err != nil {
		return errors.Wrap(err, "GetUTXOsByAddresses (is the node running with --utxoindex?)")
	}
	return pool.applySnapshot(response.Entries, fetchStart, time.Now())
}

func describeTPS(tps float64) string {
	if tps == 0 {
		return "unlimited"
	}
	return fmt.Sprintf("%.2f", tps)
}
