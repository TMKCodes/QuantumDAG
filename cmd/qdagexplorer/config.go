package main

import (
	"encoding/csv"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/config"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/util"
	"github.com/QuantumDAG/QDAG/v2/version"
	"github.com/jessevdk/go-flags"
	"github.com/pkg/errors"
)

type configFlags struct {
	ShowVersion bool   `short:"V" long:"version" description:"Display version information and exit"`
	AppDir      string `short:"b" long:"appdir" description:"Directory for the index and the log files; each network gets a subdirectory"`
	LogLevel    string `short:"d" long:"loglevel" description:"Log level: trace, debug, info, warn, error, critical or off" default:"info"`
	Listen      string `short:"l" long:"listen" description:"Address to serve the API on" default:"127.0.0.1:8093"`

	RPCServer         string `short:"s" long:"rpcserver" description:"The node's RPC server, as host or host:port" default:"127.0.0.1"`
	NodeConnections   int    `long:"node-connections" description:"How many requests to the node can run at the same time" default:"4"`
	AllowUnsyncedNode bool   `long:"allow-unsynced-node" description:"Make the index although the node says it is not synced, for a new network that has no blocks yet"`

	CacheMB        int64  `long:"cache" description:"Megabytes of memory to keep the often read parts of the index in" default:"512"`
	Reindex        bool   `long:"reindex" description:"Delete the index and make it again from what the node still has. History from before the node's pruning point is lost"`
	KeepSignatures bool   `long:"keep-signatures" description:"Also store the signature scripts of payments from ordinary addresses, 3.8 KB for each ML-DSA-44 input and 7.3 KB for each ML-DSA-87 one. Without it the API leaves them empty"`
	TagsFile       string `long:"tags" description:"CSV file with names of addresses to show: address,name"`
	PriceURL       string `long:"price-url" description:"URL that answers with JSON that has the coin's price in dollars. Empty shows no price"`
	PriceField     string `long:"price-field" description:"Where the price is in that JSON, such as data.usd or 0.price" default:"price"`
	ForkBinaries   string `long:"fork-binaries" description:"Directory with the built programs that go in the packages for forks. Empty leaves the pages that make forks out of the website"`
	BuildForks     string `long:"build-forks" description:"First build the programs into --fork-binaries from the QuantumDAG source in this directory. Needs Go"`
	Profile        string `long:"profile" description:"Enable HTTP profiling on the given port or host:port"`
	config.NetworkFlags

	dataDir, nodeAddress string
	tags                 map[string]string
}

// parseConfig returns nil when there is nothing more to do.
func parseConfig() (*configFlags, error) {
	cfg := &configFlags{}
	parser := flags.NewParser(cfg, flags.HelpFlag)
	_, err := parser.Parse()
	if cfg.ShowVersion {
		name := filepath.Base(os.Args[0])
		fmt.Println(strings.TrimSuffix(name, filepath.Ext(name)), "version", version.Version())
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := cfg.ResolveNetwork(parser); err != nil {
		return nil, err
	}
	params := cfg.NetParams()

	if cfg.nodeAddress, err = params.NormalizeRPCServerAddress(cfg.RPCServer); err != nil {
		return nil, errors.Wrap(err, "--rpcserver")
	}
	if _, _, err := net.SplitHostPort(cfg.Listen); err != nil {
		return nil, errors.Wrap(err, "--listen")
	}
	if cfg.NodeConnections < 1 || cfg.NodeConnections > 64 {
		return nil, errors.New("--node-connections has to be from 1 to 64")
	}
	if cfg.CacheMB < 8 {
		return nil, errors.New("--cache has to be at least 8")
	}
	if cfg.BuildForks != "" && cfg.ForkBinaries == "" {
		return nil, errors.New("--build-forks needs --fork-binaries")
	}
	if cfg.TagsFile != "" {
		if cfg.tags, err = readTags(cfg.TagsFile, params.Prefix); err != nil {
			return nil, err
		}
	}

	level, ok := logger.LevelFromString(cfg.LogLevel)
	if !ok {
		return nil, errors.Errorf("invalid --loglevel %q", cfg.LogLevel)
	}
	appDir := cfg.AppDir
	if appDir == "" {
		appDir = util.AppDir("qdagexplorer", false)
	}
	cfg.dataDir = filepath.Join(appDir, params.Name)
	logger.SetLogLevels(level)
	logger.InitLog(filepath.Join(cfg.dataDir, "qdagexplorer.log"), filepath.Join(cfg.dataDir, "qdagexplorer_err.log"))

	if cfg.Reindex {
		index := filepath.Join(cfg.dataDir, "index")
		log.Infof("Deleting the index in %s", index)
		if err := os.RemoveAll(index); err != nil {
			return nil, errors.WithStack(err)
		}
	}
	return cfg, nil
}

func readTags(path string, prefix util.Bech32Prefix) (map[string]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.WithStack(err)
	}
	defer file.Close()
	reader := csv.NewReader(file)
	reader.FieldsPerRecord = 2
	reader.TrimLeadingSpace = true
	records, err := reader.ReadAll()
	if err != nil {
		return nil, errors.Wrap(err, path)
	}
	tags := make(map[string]string, len(records))
	for i, record := range records {
		if i == 0 && record[0] == "address" {
			continue
		}
		address, err := util.DecodeAddress(record[0], prefix)
		if err != nil {
			return nil, errors.Wrapf(err, "%s: %q", path, record[0])
		}
		tags[address.EncodeAddress()] = record[1]
	}
	return tags, nil
}
