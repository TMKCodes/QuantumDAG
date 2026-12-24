// qdagexplorer is the backend of a block explorer in one program: it follows a node into its own database and serves
// a REST API, live events and Socket.IO from there. It also makes the packages for forks. The website is in the
// directory site.
package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagexplorer/explorer"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagexplorer/forks"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/os/signal"
	"github.com/QuantumDAG/QDAG/v2/util/panics"
	"github.com/QuantumDAG/QDAG/v2/util/profiling"
	"github.com/QuantumDAG/QDAG/v2/version"
	"github.com/jessevdk/go-flags"
	"github.com/pkg/errors"
)

var (
	log   = logger.RegisterSubSystem("EXPL")
	spawn = panics.GoroutineWrapperFunc(log)
)

func main() {
	defer panics.HandlePanic(log, "MAIN", nil)
	if err := run(); err != nil {
		var flagsErr *flags.Error
		if errors.As(err, &flagsErr) && flagsErr.Type == flags.ErrHelp {
			fmt.Println(err)
			return
		}
		fmt.Fprintf(os.Stderr, "%s\n", err)
		os.Exit(1)
	}
}

func run() error {
	interrupt := signal.InterruptListener()
	cfg, err := parseConfig()
	if err != nil || cfg == nil {
		return err
	}
	defer logger.BackendLog.Close()
	log.Infof("Version %s, for %s", version.Version(), cfg.NetParams().Name)
	if cfg.Profile != "" {
		profiling.Start(cfg.Profile, log)
	}

	// Before the database, so that a second start by mistake says what is wrong
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return errors.WithStack(err)
	}
	defer listener.Close()

	e, err := explorer.New(&explorer.Config{
		Params: cfg.NetParams(), DataDir: cfg.dataDir, CacheMB: cfg.CacheMB,
		NodeAddress: cfg.nodeAddress, NodeConnections: cfg.NodeConnections, AllowUnsyncedNode: cfg.AllowUnsyncedNode,
		KeepSignatures: cfg.KeepSignatures, MakesForks: cfg.ForkBinaries != "",
		Tags: cfg.tags, PriceURL: cfg.PriceURL, PriceField: cfg.PriceField,
	})
	if err != nil {
		return err
	}
	e.Start()

	handler := e.Handler()
	if cfg.ForkBinaries != "" {
		mux := http.NewServeMux()
		mux.Handle("/", handler)
		mux.Handle(forks.Path, forks.NewHandler(cfg.ForkBinaries, cfg.BuildForks))
		handler = mux
	}

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      2 * time.Minute, // the live events and the downloads for forks lift it
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 * 1024,
	}
	serverErr := make(chan error, 1)
	spawn("main-serve", func() { serverErr <- server.Serve(listener) })
	log.Infof("Following the node at %s. The API is on http://%s", cfg.nodeAddress, listener.Addr())

	select {
	case err = <-serverErr:
	case <-interrupt:
		log.Infof("Stopping")
		e.Interrupt() // ends the live events, which Shutdown would wait for
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if server.Shutdown(ctx) != nil {
			_ = server.Close()
		}
	}
	if stopErr := e.Stop(); err == nil {
		err = stopErr
	}
	return err
}
