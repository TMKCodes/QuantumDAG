package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
	defaultLogFilename    = "qdagstratum.log"
	defaultErrLogFilename = "qdagstratum_err.log"
)

var defaultAppDir = util.AppDir("qdagstratum", false)

type configFlags struct {
	ShowVersion bool   `short:"V" long:"version" description:"Display version information and exit"`
	RPCServer   string `short:"s" long:"rpcserver" description:"RPC server of the node to mine on" default:"localhost"`
	Listen      string `short:"l" long:"listen" description:"Address to listen for stratum miners on" default:":5555"`
	AppDir      string `short:"b" long:"appdir" description:"Directory for the log files and the CSV file of found blocks"`
	LogLevel    string `short:"d" long:"loglevel" description:"Log level: trace, debug, info, warn, error, critical or off" default:"info"`

	StartDiff       float64 `long:"start-diff" description:"Share difficulty a miner starts at (1 = 2^32 hashes per share); without vardiff, the fixed share difficulty" default:"0.0001"`
	NoVarDiff       bool    `long:"no-vardiff" description:"Keep every miner at --start-diff instead of adjusting its share difficulty"`
	SharesPerMinute float64 `long:"shares-per-minute" description:"Share rate vardiff aims for, per miner" default:"20"`
	Solo            bool    `long:"solo" description:"Give miners the network difficulty, so every share is a block"`
	ExtranonceSize  int     `long:"extranonce-size" description:"Bytes of extranonce, 0 to 3, given to each connection with set_extranonce" default:"0"`
	BigJobMiners    string  `long:"big-job-miners" description:"Regular expression matched against the miner name in mining.subscribe; matching miners get jobs as one hex string" default:".*BzMiner.*"`

	PollInterval      time.Duration `long:"poll-interval" description:"How often to refetch templates without a new-template notification" default:"500ms"`
	MineWhenNotSynced bool          `long:"mine-when-not-synced" description:"Send jobs even while the node is not synced"`
	MaxConnections    int           `long:"max-connections" description:"Maximum open miner connections" default:"1024"`

	MetricsListen string        `long:"metrics-listen" description:"Address to serve Prometheus metrics at /metrics and a readiness check at /readyz, such as :2114; off when empty"`
	StatsInterval time.Duration `long:"stats-interval" description:"How often to log a table of the workers; 0 turns it off" default:"1m"`
	Profile       string        `long:"profile" description:"Enable HTTP profiling on given port -- NOTE port must be between 1024 and 65536"`
	config.NetworkFlags

	bigJobRegex   *regexp.Regexp
	blocksCSVPath string
}

func parseConfig() (*configFlags, error) {
	cfg := &configFlags{}
	parser := flags.NewParser(cfg, flags.PrintErrors|flags.HelpFlag)
	_, err := parser.Parse()

	if cfg.ShowVersion {
		appName := filepath.Base(os.Args[0])
		appName = strings.TrimSuffix(appName, filepath.Ext(appName))
		fmt.Println(appName, "version", version.Version())
		os.Exit(0)
	}
	if err != nil {
		return nil, err
	}

	err = cfg.ResolveNetwork(parser)
	if err != nil {
		return nil, err
	}

	if !(cfg.StartDiff > 0) {
		return nil, errors.New("--start-diff must be positive")
	}
	if !cfg.NoVarDiff && !(cfg.SharesPerMinute > 0) {
		return nil, errors.New("--shares-per-minute must be positive")
	}
	if cfg.ExtranonceSize < 0 || cfg.ExtranonceSize > 3 {
		return nil, errors.New("--extranonce-size must be between 0 and 3")
	}
	if cfg.PollInterval < 50*time.Millisecond {
		return nil, errors.New("--poll-interval must be at least 50ms")
	}
	cfg.bigJobRegex, err = regexp.Compile(cfg.BigJobMiners)
	if err != nil {
		return nil, errors.Wrap(err, "invalid --big-job-miners")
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
	cfg.blocksCSVPath = filepath.Join(appDir, cfg.NetParams().Name+blocksCSVSuffix)
	initLog(filepath.Join(appDir, defaultLogFilename), filepath.Join(appDir, defaultErrLogFilename), level)

	return cfg, nil
}
