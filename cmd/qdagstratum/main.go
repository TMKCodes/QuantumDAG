// qdagstratum is a stratum bridge: it lets stratum miners (GPU, ASIC and CPU miners built for the
// Hoosat and kaspa bridges) mine on a QuantumDAG node, each to the address it authorizes with.
package main

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagstratum/bridge"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/os/signal"
	"github.com/QuantumDAG/QDAG/v2/util/panics"
	"github.com/QuantumDAG/QDAG/v2/util/profiling"
	"github.com/QuantumDAG/QDAG/v2/version"
	"github.com/pkg/errors"
)

const rpcTimeout = 30 * time.Second

func main() {
	defer panics.HandlePanic(log, "MAIN", nil)
	interrupt := signal.InterruptListener()

	cfg, err := parseConfig()
	if err != nil {
		printErrorAndExit(errors.Errorf("Error parsing command-line arguments: %s", err))
	}
	defer backendLog.Close()

	log.Infof("Version %s", version.Version())

	if cfg.Profile != "" {
		profiling.Start(cfg.Profile, log)
	}

	rpcAddress, err := cfg.NetParams().NormalizeRPCServerAddress(cfg.RPCServer)
	if err != nil {
		printErrorAndExit(errors.Wrap(err, "invalid --rpcserver"))
	}
	client, err := rpcclient.NewRPCClient(rpcAddress)
	if err != nil {
		printErrorAndExit(errors.Wrapf(err, "error connecting to the node at %s", rpcAddress))
	}
	defer func() { _ = client.Disconnect() }()
	client.SetTimeout(rpcTimeout)
	client.SetLogger(backendLog, logger.LevelTrace)
	log.Infof("Connected to the node at %s", rpcAddress)

	blocks, err := openBlockCSV(cfg.blocksCSVPath, cfg.NetParams())
	if err != nil {
		printErrorAndExit(err)
	}
	defer func() { _ = blocks.close() }()
	log.Infof("Writing found blocks to %s", cfg.blocksCSVPath)

	b, err := bridge.New(bridge.Config{
		Listen:            cfg.Listen,
		Prefix:            cfg.NetParams().Prefix,
		ExtraData:         "qdagstratum-" + version.Version(),
		StartDiff:         cfg.StartDiff,
		VarDiff:           !cfg.NoVarDiff,
		SharesPerMinute:   cfg.SharesPerMinute,
		Solo:              cfg.Solo,
		ExtranonceSize:    cfg.ExtranonceSize,
		BigJobRegex:       cfg.bigJobRegex,
		PollInterval:      cfg.PollInterval,
		MineWhenNotSynced: cfg.MineWhenNotSynced,
		MaxConnections:    cfg.MaxConnections,
		OnBlockFound: func(block bridge.FoundBlock) {
			if err := blocks.add(block); err != nil {
				log.Errorf("Error writing block %s to %s: %s", block.Hash, cfg.blocksCSVPath, err)
			}
		},
		Log: log,
	}, client)
	if err != nil {
		printErrorAndExit(err)
	}

	err = client.RegisterForNewBlockTemplateNotifications(func(_ *appmessage.NewBlockTemplateNotificationMessage) {
		b.NotifyNewTemplate()
	})
	if err != nil {
		printErrorAndExit(errors.Wrap(err, "error requesting new-block-template notifications"))
	}

	if err := b.Start(); err != nil {
		printErrorAndExit(err)
	}
	defer b.Stop()

	if cfg.MetricsListen != "" {
		server := &http.Server{Addr: cfg.MetricsListen, Handler: b.HTTPHandler(), ReadHeaderTimeout: 10 * time.Second}
		spawn("metricsServer", func() {
			log.Infof("Serving metrics at http://%s/metrics", cfg.MetricsListen)
			if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Errorf("Metrics server stopped: %s", err)
			}
		})
		defer func() { _ = server.Close() }()
	}

	if cfg.StatsInterval > 0 {
		spawn("statsLoop", func() {
			for range time.Tick(cfg.StatsInterval) {
				log.Infof("Workers:\n%s", b.StatsReport())
			}
		})
	}

	<-interrupt
}

func printErrorAndExit(err error) {
	fmt.Fprintf(os.Stderr, "%+v\n", err)
	os.Exit(1)
}
