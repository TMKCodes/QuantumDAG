// qdagseeder is a network seeder: it crawls the P2P network, keeps a list of the nodes that answer, and
// hands them out over DNS and gRPC to nodes that are looking for their first peers.
package main

import (
	"fmt"
	"os"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagseeder/seeder"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/os/signal"
	"github.com/QuantumDAG/QDAG/v2/util/panics"
	"github.com/QuantumDAG/QDAG/v2/util/profiling"
	"github.com/QuantumDAG/QDAG/v2/version"
	"github.com/pkg/errors"
)

func main() {
	defer panics.HandlePanic(log, "MAIN", nil)
	interrupt := signal.InterruptListener()

	cfg, err := parseConfig()
	if err != nil {
		printErrorAndExit(errors.Wrap(err, "error parsing the configuration"))
	}
	defer backendLog.Close()

	log.Infof("Version %s", version.Version())
	if cfg.Profile != "" {
		profiling.Start(cfg.Profile, log)
	}

	s, err := seeder.New(&seeder.Config{
		Params:        cfg.NetParams(),
		Peers:         cfg.AddPeers,
		AddressFile:   cfg.addressFile,
		Zone:          cfg.Host,
		Nameserver:    cfg.Nameserver,
		DNSListen:     cfg.DNSListen,
		GRPCListen:    cfg.GRPCListen,
		Workers:       cfg.Workers,
		RecheckPeriod: cfg.RecheckPeriod,
		Log:           log,
	})
	if err != nil {
		printErrorAndExit(err)
	}
	if err := s.Start(); err != nil {
		s.Stop()
		printErrorAndExit(err)
	}
	defer s.Stop()

	<-interrupt
}

func printErrorAndExit(err error) {
	fmt.Fprintf(os.Stderr, "%s\n", err)
	os.Exit(1)
}
