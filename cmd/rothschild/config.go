package main

import (
	"fmt"
	"math"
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
	defaultLogFilename    = "rothschild.log"
	defaultErrLogFilename = "rothschild_err.log"
	defaultRPCServer      = "localhost"

	// maxInputsPerTransaction keeps every transaction under the mempool's compound-transaction
	// threshold (CompoundTxMinInputsThreshold, 21 inputs by default). A locally submitted
	// transaction at or above it is charged against a budget of 10 per address per minute, and every
	// coin here belongs to one address, so a stress run would stall at 10 transactions a minute.
	maxInputsPerTransaction = 20

	// minDefaultUTXOLimit is the least --utxo-limit defaults to. A coin is spent about once per 110
	// seconds at the default input age, so this many coins still sustain about 900 tx/s at --tps 0.
	minDefaultUTXOLimit = 100_000
	// maxUTXOLimit is the largest limit the node's UTXO requests accept.
	maxUTXOLimit = 10_000_000
)

var (
	defaultAppDir     = util.AppDir("rothschild", false)
	defaultLogFile    = filepath.Join(defaultAppDir, defaultLogFilename)
	defaultErrLogFile = filepath.Join(defaultAppDir, defaultErrLogFilename)
)

type configFlags struct {
	ShowVersion bool     `short:"V" long:"version" description:"Display version information and exit"`
	RPCServers  []string `short:"s" long:"rpcserver" description:"RPC server to submit to; repeat to spread the submissions over several nodes. The first one also serves the UTXO set and notifications (default: localhost)"`
	Profile     string   `long:"profile" description:"Enable HTTP profiling on given port -- NOTE port must be between 1024 and 65536"`
	LogLevel    string   `short:"d" long:"loglevel" description:"Log level (trace, debug, info, warn, error, critical)" default:"info"`

	KeysFile       string   `short:"f" long:"keys-file" description:"qdagwallet keys file to spend from (default: qdagwallet's for the network). Use a wallet of its own: the run spends its coins without the wallet daemon knowing"`
	Password       string   `short:"p" long:"password" description:"Password of the keys file (asked for when omitted)"`
	AddressIndex   *uint32  `long:"address-index" description:"Spend the wallet's receive address with this index (an imported wallet's key with this position). Default: the wallet's address holding the most coins"`
	KeyType        string   `long:"key-type" description:"Signature scheme and address: schnorr or ecdsa (P2PK; must be the wallet's scheme), or mldsa44, mldsa65 or mldsa87 (ML-DSA P2PKH of that level). Default: the funded address of the wallet's scheme or any ML-DSA level holding the most coins"`
	SpendAddresses []string `long:"spend-address" description:"Address to send payments to; repeatable. Defaults to the run's own address, which recycles the coins"`

	TPS                 *float64      `long:"tps" description:"Target transactions per second over all workers; 0 submits as fast as the coins and workers allow (default: 1, or 1000/--transaction-interval)"`
	TransactionInterval uint          `short:"i" long:"transaction-interval" description:"Milliseconds between transactions; the rothschild-compatible spelling of --tps"`
	Workers             int           `short:"w" long:"workers" description:"Submitting workers, each with its own RPC connection" default:"4"`
	Duration            time.Duration `long:"duration" description:"Stop after this long, e.g. 30m (0 runs until interrupted)"`
	MaxTransactions     uint64        `long:"max-txs" description:"Stop after submitting this many transactions (0 is no limit)"`

	Inputs        int     `long:"inputs" description:"Inputs per transaction, 1-20" default:"1"`
	SingleOutput  bool    `long:"single-output" description:"Send payments with 1 output and no change"`
	SplitOutputs  int     `long:"split-outputs" description:"Outputs of a coin-splitting transaction. Above inputs+2 the mempool charges 1 QDAG per extra output" default:"3"`
	UTXOPool      uint64  `long:"utxo-pool" description:"Coins to split the funds into before only paying (default: enough for --tps given the input age)"`
	MinSplitValue uint64  `long:"min-split-value" description:"Smallest coin, in sompi, that splitting may create" default:"2000000"`
	MinOutput     uint64  `long:"min-output" description:"Smallest payment or change output, in sompi" default:"10000"`
	MaxPayment    uint64  `long:"max-payment" description:"Largest random payment, in sompi" default:"1000000"`
	FeeRate       float64 `long:"fee-rate" description:"Fee in sompi per gram of mass; the relay minimum is 1" default:"1"`

	InputMinAgeDAA  uint64        `long:"input-min-age-daa" description:"Spend coins only this many DAA score units after they were accepted; match the nodes' --input-min-age-daa" default:"1000"`
	AgeMarginDAA    uint64        `long:"age-margin-daa" description:"Extra DAA score units to wait past the minimum age, for nodes whose virtual lags the first RPC server" default:"20"`
	PendingTimeout  time.Duration `long:"pending-timeout" description:"Give a spent coin back if its transaction is not accepted within this time (the node's mempool expiry is 10m)" default:"11m"`
	RefreshInterval time.Duration `long:"refresh-interval" description:"Reload the UTXO set this often to recover from missed notifications and reorgs (0 disables)" default:"2m"`
	StatsInterval   time.Duration `long:"stats-interval" description:"Log statistics this often" default:"10s"`
	UTXOLimit       *uint32       `long:"utxo-limit" description:"Most coins to hold in memory; the address's other coins stay on the node until there is room (0 loads them all) (default: twice --utxo-pool, at least 100000)"`

	config.NetworkFlags

	// targetTPS is TPS resolved: 0 means unlimited.
	targetTPS float64
	// utxoLimit is UTXOLimit resolved: 0 means unlimited.
	utxoLimit uint32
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
		var flagsErr *flags.Error
		if errors.As(err, &flagsErr) && flagsErr.Type == flags.ErrHelp {
			os.Exit(0)
		}
		return nil, err
	}

	err = cfg.ResolveNetwork(parser)
	if err != nil {
		return nil, err
	}

	err = cfg.validate()
	if err != nil {
		return nil, err
	}

	level, ok := logger.LevelFromString(cfg.LogLevel)
	if !ok {
		return nil, errors.Errorf("unknown --loglevel %q", cfg.LogLevel)
	}
	initLog(defaultLogFile, defaultErrLogFile, level)

	return cfg, nil
}

func (cfg *configFlags) validate() error {
	if len(cfg.RPCServers) == 0 {
		cfg.RPCServers = []string{defaultRPCServer}
	}

	switch {
	case cfg.TPS != nil:
		if *cfg.TPS < 0 || math.IsNaN(*cfg.TPS) || math.IsInf(*cfg.TPS, 0) {
			return errors.Errorf("--tps must be a finite number >= 0, got %f", *cfg.TPS)
		}
		cfg.targetTPS = *cfg.TPS
	case cfg.TransactionInterval > 0:
		cfg.targetTPS = 1000 / float64(cfg.TransactionInterval)
	default:
		cfg.targetTPS = 1
	}

	if cfg.Workers < 1 {
		return errors.New("--workers must be at least 1")
	}
	if cfg.Inputs < 1 || cfg.Inputs > maxInputsPerTransaction {
		return errors.Errorf("--inputs must be between 1 and %d: from %d inputs on the mempool treats a "+
			"transaction as compound and allows 10 a minute per address", maxInputsPerTransaction, maxInputsPerTransaction+1)
	}
	if cfg.SplitOutputs < 2 {
		return errors.New("--split-outputs must be at least 2")
	}
	if cfg.MinOutput == 0 {
		return errors.New("--min-output must be positive")
	}
	if cfg.MaxPayment < cfg.MinOutput {
		return errors.New("--max-payment must be at least --min-output")
	}
	if cfg.MinSplitValue < cfg.MinOutput {
		return errors.New("--min-split-value must be at least --min-output")
	}
	if cfg.FeeRate < 1 || math.IsNaN(cfg.FeeRate) || math.IsInf(cfg.FeeRate, 0) {
		return errors.New("--fee-rate must be at least 1 sompi per gram, the relay minimum")
	}
	if cfg.PendingTimeout <= 0 {
		return errors.New("--pending-timeout must be positive")
	}
	if cfg.StatsInterval <= 0 {
		return errors.New("--stats-interval must be positive")
	}

	if cfg.Profile != "" {
		profilePort, err := strconv.Atoi(cfg.Profile)
		if err != nil || profilePort < 1024 || profilePort > 65535 {
			return errors.New("the profile port must be between 1024 and 65535")
		}
	}

	return cfg.resolveUTXOPoolAndLimit()
}

// resolveUTXOPoolAndLimit fills in the pool target and the limit on coins held. The limit is never
// below the target: the pool would then stay under its target forever, and every transaction would be
// a split.
func (cfg *configFlags) resolveUTXOPoolAndLimit() error {
	poolRequested := cfg.UTXOPool != 0
	if !poolRequested {
		cfg.UTXOPool = cfg.defaultUTXOPool()
	}

	if cfg.UTXOLimit == nil {
		if cfg.UTXOPool > maxUTXOLimit {
			return errors.Errorf("a pool of %d coins is more than the %d --utxo-limit allows; set --utxo-pool "+
				"lower, or --utxo-limit 0 to hold every coin", cfg.UTXOPool, maxUTXOLimit)
		}
		cfg.utxoLimit = uint32(min(max(2*cfg.UTXOPool, minDefaultUTXOLimit), maxUTXOLimit))
		return nil
	}

	cfg.utxoLimit = *cfg.UTXOLimit
	if cfg.utxoLimit == 0 {
		return nil
	}
	if cfg.utxoLimit > maxUTXOLimit {
		return errors.Errorf("--utxo-limit must be at most %d, or 0 for no limit", maxUTXOLimit)
	}
	if int(cfg.utxoLimit) < cfg.Inputs {
		return errors.New("--utxo-limit must be at least --inputs")
	}
	if cfg.UTXOPool > uint64(cfg.utxoLimit) {
		if poolRequested {
			return errors.Errorf("--utxo-limit %d is below --utxo-pool %d", cfg.utxoLimit, cfg.UTXOPool)
		}
		cfg.UTXOPool = uint64(cfg.utxoLimit)
	}
	return nil
}

// defaultUTXOPool sizes the coin pool so that the target rate never runs out of aged coins: a coin
// spent now comes back as change only once its transaction is accepted and the change has aged
// InputMinAgeDAA+AgeMarginDAA DAA score units, so the run needs about rate x cycle coins, with a
// quarter more for acceptance latency and jitter. An unlimited rate has no such bound; it gets 1000.
func (cfg *configFlags) defaultUTXOPool() uint64 {
	if cfg.targetTPS == 0 {
		return 1000
	}
	blockTime := cfg.NetParams().TargetTimePerBlock.Seconds()
	if blockTime <= 0 {
		blockTime = 1
	}
	const acceptanceSeconds = 10
	cycleSeconds := float64(cfg.InputMinAgeDAA+cfg.AgeMarginDAA)*blockTime + acceptanceSeconds
	pool := math.Ceil(cfg.targetTPS * float64(cfg.Inputs) * cycleSeconds * 1.25)
	return uint64(max(pool, 1))
}
