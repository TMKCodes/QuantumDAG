// qdagfork makes the packages for forks of QuantumDAG: visitors describe their network, and get the programs, the
// network's definition and scripts to start it. The pages for that are part of the explorer's website, in
// cmd/qdagexplorer/site, which forwards what concerns forks to this server.
package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/os/signal"
	"github.com/QuantumDAG/QDAG/v2/util/panics"
	"github.com/QuantumDAG/QDAG/v2/version"
	"github.com/jessevdk/go-flags"
	"github.com/pkg/errors"
)

type configFlags struct {
	ShowVersion bool   `short:"V" long:"version" description:"Display version information and exit"`
	Listen      string `short:"l" long:"listen" description:"Address to serve the website's requests on" default:"127.0.0.1:8091"`
	Binaries    string `long:"binaries" description:"Directory with the built programs that go in the packages" default:"fork-binaries"`
	Build       string `long:"build" description:"First build the programs into --binaries from the QuantumDAG source in this directory. Needs Go"`
}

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
	cfg := &configFlags{}
	_, err := flags.NewParser(cfg, flags.HelpFlag).Parse()
	if cfg.ShowVersion {
		name := filepath.Base(os.Args[0])
		fmt.Println(strings.TrimSuffix(name, filepath.Ext(name)), "version", version.Version())
		return nil
	}
	if err != nil {
		return err
	}
	if err := initLog(); err != nil {
		return err
	}
	defer backendLog.Close()

	if cfg.Build != "" {
		if err := buildPrograms(cfg.Build, cfg.Binaries); err != nil {
			return err
		}
	}
	log.Infof("Preparing the packages")
	packager, err := newPackager(cfg.Binaries)
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return errors.WithStack(err)
	}
	server := &http.Server{
		Handler:           newHandler(packager),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       20 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 * 1024,
	}
	serverErr := make(chan error, 1)
	spawn("main-serve", func() { serverErr <- server.Serve(listener) })
	log.Infof("Ready for the website on %s", listener.Addr())

	select {
	case err := <-serverErr:
		return errors.WithStack(err)
	case <-interrupt:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		_ = server.Close()
	}
	return nil
}
