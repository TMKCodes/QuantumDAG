package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/config"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/util"
	"github.com/QuantumDAG/QDAG/v2/version"
	"github.com/jessevdk/go-flags"
	"github.com/pkg/errors"
)

const (
	defaultLogFilename     = "qdagseeder.log"
	defaultErrLogFilename  = "qdagseeder_err.log"
	defaultAddressFilename = "peers.json"
)

var defaultAppDir = util.AppDir("qdagseeder", false)

type configFlags struct {
	ShowVersion bool   `short:"V" long:"version" description:"Display version information and exit"`
	AppDir      string `short:"b" long:"appdir" description:"Directory for the peer list and the log files; each network gets a subdirectory"`
	LogLevel    string `short:"d" long:"loglevel" description:"Log level: trace, debug, info, warn, error, critical or off" default:"info"`

	AddPeers []string `short:"a" long:"addpeer" description:"A node to start crawling from, as host or host:port; may be repeated. Needed on the first run"`

	Host       string `short:"H" long:"host" description:"The DNS seed's host name, such as seed.example.com, which must be delegated to this server. Empty turns DNS off"`
	Nameserver string `short:"n" long:"nameserver" description:"Host name of this server, as in the NS record that delegates --host, such as ns-seed.example.com"`
	DNSListen  string `short:"l" long:"dns-listen" description:"Address to answer DNS on, over UDP and TCP" default:":53"`
	GRPCListen string `long:"grpc-listen" description:"Address to answer gRPC seed requests (qdag --grpcseed) on, such as :3737. Empty turns gRPC off"`

	Workers       int           `long:"workers" description:"How many nodes to probe at the same time" default:"16"`
	RecheckPeriod time.Duration `long:"recheck" description:"How often to probe a node that is answering" default:"10m"`
	Profile       string        `long:"profile" description:"Enable HTTP profiling on given port -- NOTE port must be between 1024 and 65536"`
	config.NetworkFlags

	addressFile string
}

func parseConfig() (*configFlags, error) {
	cfg := &configFlags{}
	parser := flags.NewParser(cfg, flags.HelpFlag)
	_, err := parser.Parse()

	if cfg.ShowVersion {
		appName := filepath.Base(os.Args[0])
		appName = strings.TrimSuffix(appName, filepath.Ext(appName))
		fmt.Println(appName, "version", version.Version())
		os.Exit(0)
	}
	if err != nil {
		var flagsErr *flags.Error
		if errors.As(err, &flagsErr) && flagsErr.Type == flags.ErrHelp {
			fmt.Println(err)
			os.Exit(0)
		}
		return nil, err
	}

	if err := cfg.ResolveNetwork(parser); err != nil {
		return nil, err
	}

	if cfg.Host == "" && cfg.GRPCListen == "" {
		return nil, errors.New("nothing to serve: give --host and --nameserver for DNS, --grpc-listen for gRPC, or both")
	}
	if cfg.Host != "" && cfg.Nameserver == "" {
		return nil, errors.New("--host needs --nameserver")
	}
	if cfg.Profile != "" {
		profilePort, err := strconv.Atoi(cfg.Profile)
		if err != nil || profilePort < 1024 || profilePort > 65535 {
			return nil, errors.New("The profile port must be between 1024 and 65535")
		}
	}
	level, ok := logger.LevelFromString(cfg.LogLevel)
	if !ok {
		return nil, errors.Errorf("invalid --loglevel %q", cfg.LogLevel)
	}

	appDir := defaultAppDir
	if cfg.AppDir != "" {
		appDir = cfg.AppDir
	}
	appDir = filepath.Join(appDir, cfg.NetParams().Name)
	cfg.addressFile = filepath.Join(appDir, defaultAddressFilename)
	initLog(filepath.Join(appDir, defaultLogFilename), filepath.Join(appDir, defaultErrLogFilename), level)

	return cfg, nil
}
