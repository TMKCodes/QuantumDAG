package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/config"
	"github.com/pkg/errors"

	"github.com/jessevdk/go-flags"
)

const (
	createSubCmd                    = "create"
	balanceSubCmd                   = "balance"
	utxosSubCmd                     = "utxos"
	sendSubCmd                      = "send"
	protectSubCmd                   = "protect"
	autoCompoundSubCmd              = "auto-compound"
	voteSubCmd                      = "vote"
	sweepSubCmd                     = "sweep"
	createUnsignedTransactionSubCmd = "create-unsigned-transaction"
	signSubCmd                      = "sign"
	broadcastSubCmd                 = "broadcast"
	parseSubCmd                     = "parse"
	showAddressesSubCmd             = "show-addresses"
	newAddressSubCmd                = "new-address"
	dumpUnencryptedDataSubCmd       = "dump-unencrypted-data"
	importPrivateKeySubCmd          = "import-private-key"
	importWebWalletSubCmd           = "import-web-wallet"
	startDaemonSubCmd               = "start-daemon"
	versionSubCmd                   = "version"
	getDaemonVersionSubCmd          = "get-daemon-version"
)

const (
	defaultListen    = "localhost:4282"
	defaultRPCServer = "localhost"
)

type configFlags struct {
	ShowVersion bool `short:"V" long:"version" description:"Display version information and exit"`
	config.NetworkFlags
}

type createConfig struct {
	KeysFile          string `long:"keys-file" short:"f" description:"Keys file location (default: ~/.qdagwallet/keys.json (*nix), %USERPROFILE%\\AppData\\Local\\Qdagwallet\\key.json (Windows))"`
	Password          string `long:"password" short:"p" description:"Wallet password"`
	Yes               bool   `long:"yes" short:"y" description:"Assume \"yes\" to all questions"`
	MinimumSignatures uint32 `long:"min-signatures" short:"m" description:"Minimum required signatures" default:"1"`
	NumPrivateKeys    uint32 `long:"num-private-keys" short:"k" description:"Number of private keys" default:"1"`
	NumPublicKeys     uint32 `long:"num-public-keys" short:"n" description:"Total number of keys" default:"1"`
	ECDSA             bool   `long:"ecdsa" description:"Create an ECDSA wallet"`
	Import            bool   `long:"import" short:"i" description:"Import private keys (as opposed to generating them)"`
	RawMnemonic       bool   `long:"raw-mnemonic" description:"With --import, preserve legacy whitespace between mnemonic words when restoring a wallet created by an earlier qdagwallet"`
	NormalizeMnemonic bool   `long:"normalize-mnemonic" description:"With --import, replace whitespace between mnemonic words with single spaces, changing the keys if spacing differs"`
	config.NetworkFlags
}

type utxosConfig struct {
	DaemonAddress string `long:"daemonaddress" short:"d" description:"Wallet daemon server to connect to"`
	config.NetworkFlags
}

type balanceConfig struct {
	DaemonAddress string `long:"daemonaddress" short:"d" description:"Wallet daemon server to connect to"`
	Verbose       bool   `long:"verbose" short:"v" description:"Verbose: show addresses with balance"`
	config.NetworkFlags
}

type sendConfig struct {
	KeysFile                 string   `long:"keys-file" short:"f" description:"Keys file location (default: ~/.qdagwallet/keys.json (*nix), %USERPROFILE%\\AppData\\Local\\Qdagwallet\\key.json (Windows))"`
	Password                 string   `long:"password" short:"p" description:"Wallet password"`
	DaemonAddress            string   `long:"daemonaddress" short:"d" description:"Wallet daemon server to connect to"`
	ToAddress                string   `long:"to-address" short:"t" description:"The public address to send QuantumDAG to" required:"true"`
	FromAddresses            []string `long:"from-address" short:"a" description:"Specific public address to send QuantumDAG from. Repeat multiple times (adding -a before each) to accept several addresses" required:"false"`
	SendAmount               string   `long:"send-amount" short:"v" description:"An amount to send in QuantumDAG (e.g. 1234.12345678)"`
	IsSendAll                bool     `long:"send-all" description:"Send all the QuantumDAG in the wallet (mutually exclusive with --send-amount). If --from-address was used, will send all only from the specified addresses."`
	UseExistingChangeAddress bool     `long:"use-existing-change-address" short:"u" description:"Will use an existing change address (in case no change address was ever used, it will use a new one)"`
	Verbose                  bool     `long:"show-serialized" short:"s" description:"Show a list of hex encoded sent transactions"`
	Limit                    string   `long:"limit" short:"l" description:"Limit the number of UTXO to fetch before sending (default: 10,000), (0 equals no limit)"`
	config.NetworkFlags
}

type protectConfig struct {
	KeysFile      string `long:"keys-file" short:"f" description:"Keys file location (default: ~/.qdagwallet/keys.json (*nix), %USERPROFILE%\\AppData\\Local\\Qdagwallet\\key.json (Windows))"`
	Password      string `long:"password" short:"p" description:"Wallet password"`
	DaemonAddress string `long:"daemonaddress" short:"d" description:"Wallet daemon server to connect to"`
	Yes           bool   `long:"yes" short:"y" description:"Assume yes to the move question"`
	Limit         string `long:"limit" short:"l" description:"Limit the number of UTXO to fetch per address before building (default: 10,000), (0 uses the node's default limit)"`
	config.NetworkFlags
}

type autoCompoundConfig struct {
	KeysFile                 string   `long:"keys-file" short:"f" description:"Keys file location (default: ~/.qdagwallet/keys.json (*nix), %USERPROFILE%\\AppData\\Local\\Qdagwallet\\key.json (Windows))"`
	Password                 string   `long:"password" short:"p" description:"Wallet password"`
	CompoundRate             int      `long:"compound-rate" short:"c" description:"Time in seconds"`
	DaemonAddress            string   `long:"daemonaddress" short:"d" description:"Wallet daemon server to connect to"`
	ToAddress                string   `long:"to-address" short:"t" description:"The public address to compound your QDAG to" required:"true"`
	FromAddresses            []string `long:"from-address" short:"a" description:"Specific public address to send QuantumDAG from. Repeat multiple times (adding -a before each) to accept several addresses" required:"false"`
	UseExistingChangeAddress bool     `long:"use-existing-change-address" short:"u" hidden:"true" description:"Always on for auto-compound; accepted so existing command lines keep working"`
	Verbose                  bool     `long:"show-serialized" short:"s" description:"Show a list of hex encoded sent transactions"`
	Limit                    string   `long:"limit" short:"l" description:"Limit the number of UTXO to fetch before sending (default: 10,000), (0 equals no limit)"`
	config.NetworkFlags
}

type voteConfig struct {
	KeysFile                 string   `long:"keys-file" short:"f" description:"Keys file location (default: ~/.qdagwallet/keys.json (*nix), %USERPROFILE%\\AppData\\Local\\Qdagwallet\\key.json (Windows))"`
	Password                 string   `long:"password" short:"p" description:"Wallet password"`
	DaemonAddress            string   `long:"daemonaddress" short:"d" description:"Wallet daemon server to connect to"`
	PollID                   string   `long:"poll-id" short:"i" description:"The poll ID to vote on" required:"true"`
	Votes                    []int    `long:"vote" short:"v" description:"Vote value(s). Repeat multiple times for multiple votes" required:"true"`
	FromAddresses            []string `long:"from-address" short:"a" description:"Specific public address to send QuantumDAG from. Repeat multiple times (adding -a before each) to accept several addresses" required:"false"`
	UseExistingChangeAddress bool     `long:"use-existing-change-address" short:"u" description:"Will use an existing change address (in case no change address was ever used, it will use a new one)"`
	Verbose                  bool     `long:"show-serialized" short:"s" description:"Show a list of hex encoded sent transactions"`
	config.NetworkFlags
}

type sweepConfig struct {
	PrivateKey    string `long:"private-key" short:"k" description:"Private key in hex format"`
	DaemonAddress string `long:"daemonaddress" short:"d" description:"Wallet daemon server to connect to"`
	AddressType   string `long:"address-type" description:"Type of the new address to sweep to: mldsa87 (default) or any other type new-address accepts"`
	config.NetworkFlags
}

type createUnsignedTransactionConfig struct {
	DaemonAddress            string   `long:"daemonaddress" short:"d" description:"Wallet daemon server to connect to"`
	ToAddress                string   `long:"to-address" short:"t" description:"The public address to send QuantumDAG to" required:"true"`
	FromAddresses            []string `long:"from-address" short:"a" description:"Specific public address to send QuantumDAG from. Use multiple times to accept several addresses" required:"false"`
	SendAmount               string   `long:"send-amount" short:"v" description:"An amount to send in QuantumDAG (e.g. 1234.12345678)"`
	IsSendAll                bool     `long:"send-all" description:"Send all the QuantumDAG in the wallet (mutually exclusive with --send-amount)"`
	UseExistingChangeAddress bool     `long:"use-existing-change-address" short:"u" description:"Will use an existing change address (in case no change address was ever used, it will use a new one)"`
	config.NetworkFlags
}

type signConfig struct {
	KeysFile        string `long:"keys-file" short:"f" description:"Keys file location (default: ~/.qdagwallet/keys.json (*nix), %USERPROFILE%\\AppData\\Local\\Qdagwallet\\key.json (Windows))"`
	Password        string `long:"password" short:"p" description:"Wallet password"`
	Transaction     string `long:"transaction" short:"t" description:"The unsigned transaction(s) to sign on (encoded in hex)"`
	TransactionFile string `long:"transaction-file" short:"F" description:"The file containing the unsigned transaction(s) to sign on (encoded in hex)"`
	config.NetworkFlags
}

type broadcastConfig struct {
	DaemonAddress    string `long:"daemonaddress" short:"d" description:"Wallet daemon server to connect to"`
	Transactions     string `long:"transaction" short:"t" description:"The signed transaction to broadcast (encoded in hex)"`
	TransactionsFile string `long:"transaction-file" short:"F" description:"The file containing the unsigned transaction to sign on (encoded in hex)"`
	config.NetworkFlags
}

type parseConfig struct {
	Transaction     string `long:"transaction" short:"t" description:"The transaction to parse (encoded in hex)"`
	TransactionFile string `long:"transaction-file" short:"F" description:"The file containing the transaction to parse (encoded in hex)"`
	Verbose         bool   `long:"verbose" short:"v" description:"Verbose: show transaction inputs"`
	config.NetworkFlags
}

type showAddressesConfig struct {
	DaemonAddress string `long:"daemonaddress" short:"d" description:"Wallet daemon server to connect to"`
	AddressType   string `long:"address-type" description:"Address type to show: mldsa87 (default), mldsa65 or mldsa44 (same as mldsa<level>-p2pkh), mldsa<level>-p2sh, or p2pk, p2pkh or p2sh for Schnorr or ECDSA"`
	IncludaAll    bool   `long:"include-all" description:"Include all single-sig forms (p2pk, p2pkh, p2sh). Overrides --address-type"`
	config.NetworkFlags
}

type newAddressConfig struct {
	DaemonAddress string `long:"daemonaddress" short:"d" description:"Wallet daemon server to connect to"`
	AddressType   string `long:"address-type" description:"Address type to create: post-quantum mldsa87 (default), mldsa65 or mldsa44 (same as mldsa<level>-p2pkh) or mldsa<level>-p2sh, or p2pk, p2pkh or p2sh for Schnorr or ECDSA"`
	IncludaAll    bool   `long:"include-all" description:"Print all Schnorr or ECDSA single-sig forms (p2pk, p2pkh, p2sh). Without --address-type the new address is p2pk"`
	config.NetworkFlags
}

type startDaemonConfig struct {
	KeysFile  string `long:"keys-file" short:"f" description:"Keys file location (default: ~/.qdagwallet/keys.json (*nix), %USERPROFILE%\\AppData\\Local\\Qdagwallet\\key.json (Windows))"`
	Password  string `long:"password" short:"p" description:"Wallet password"`
	RPCServer string `long:"rpcserver" short:"s" description:"RPC server to connect to"`
	Listen    string `long:"listen" short:"l" description:"Address to listen on (default: localhost:4282)"`
	Timeout   uint32 `long:"wait-timeout" short:"w" description:"Waiting timeout for RPC calls, seconds (default: 30 s)"`
	Profile   string `long:"profile" description:"Enable HTTP profiling on given port -- NOTE port must be between 1024 and 65536"`
	config.NetworkFlags
}

type dumpUnencryptedDataConfig struct {
	KeysFile string `long:"keys-file" short:"f" description:"Keys file location (default: ~/.qdagwallet/keys.json (*nix), %USERPROFILE%\\AppData\\Local\\Qdagwallet\\key.json (Windows))"`
	Password string `long:"password" short:"p" description:"Wallet password"`
	Yes      bool   `long:"yes" short:"y" description:"Assume \"yes\" to all questions"`
	config.NetworkFlags
}

type importPrivateKeyConfig struct {
	KeysFile   string `long:"keys-file" short:"f" description:"Keys file location (default: ~/.qdagwallet/keys.json (*nix), %USERPROFILE%\\AppData\\Local\\Qdagwallet\\key.json (Windows))"`
	Password   string `long:"password" short:"p" description:"Wallet password"`
	PrivateKey string `long:"private-key" short:"k" description:"Schnorr private key in hex, as genkeypair prints it (prompted for if not given)"`
	Yes        bool   `long:"yes" short:"y" description:"Assume \"yes\" to all questions"`
	config.NetworkFlags
}

type importWebWalletConfig struct {
	KeysFile       string `long:"keys-file" short:"f" description:"Keys file location (default: ~/.qdagwallet/keys.json (*nix), %USERPROFILE%\\AppData\\Local\\Qdagwallet\\key.json (Windows))"`
	Password       string `long:"password" short:"p" description:"Wallet password"`
	Export         string `long:"export" short:"e" description:"An encrypted web wallet export, as the web wallet's export() returns it (otherwise the mnemonic is prompted for)"`
	ExportFile     string `long:"export-file" short:"F" description:"A file containing an encrypted web wallet export"`
	ExportPassword string `long:"export-password" description:"The password the web wallet export was encrypted with (prompted for if not given)"`
	NumAddresses   uint32 `long:"num-addresses" short:"n" description:"Number of receive addresses, and as many change addresses, to import" default:"256"`
	Yes            bool   `long:"yes" short:"y" description:"Assume \"yes\" to all questions"`
	config.NetworkFlags
}

// mldsaKeysConfig is the configuration of a generate-, export- or import-mldsa<level>-keys command. The
// commands of all levels share it.
type mldsaKeysConfig interface {
	networkFlags() *config.NetworkFlags
	run() error
}

func generateMLDSAKeysSubCmd(level mldsa.Level) string {
	return fmt.Sprintf("generate-mldsa%d-keys", level.Number())
}

func exportMLDSAKeysSubCmd(level mldsa.Level) string {
	return fmt.Sprintf("export-mldsa%d-keys", level.Number())
}

func importMLDSAKeysSubCmd(level mldsa.Level) string {
	return fmt.Sprintf("import-mldsa%d-keys", level.Number())
}

type generateMLDSAKeysConfig struct {
	KeysFile string `long:"keys-file" short:"f" description:"Keys file location (default: ~/.qdagwallet/keys.json (*nix), %USERPROFILE%\\AppData\\Local\\Qdagwallet\\key.json (Windows))"`
	Password string `long:"password" short:"p" description:"Wallet password"`
	Count    uint32 `long:"count" short:"c" description:"Number of address indexes per key chain (default: 500 for a fresh wallet, or up to 500 indexes beyond the last used index)"`
	countSet bool
	level    mldsa.Level
	config.NetworkFlags
}

func (c *generateMLDSAKeysConfig) networkFlags() *config.NetworkFlags { return &c.NetworkFlags }
func (c *generateMLDSAKeysConfig) run() error                         { return generateMLDSAKeys(c) }

type exportMLDSAKeysConfig struct {
	KeysFile   string `long:"keys-file" short:"f" description:"Keys file location (default: ~/.qdagwallet/keys.json (*nix), %USERPROFILE%\\AppData\\Local\\Qdagwallet\\key.json (Windows))"`
	OutputFile string `long:"output" short:"o" description:"File to write the cosigner keys to" required:"true"`
	level      mldsa.Level
	config.NetworkFlags
}

func (c *exportMLDSAKeysConfig) networkFlags() *config.NetworkFlags { return &c.NetworkFlags }
func (c *exportMLDSAKeysConfig) run() error                         { return exportMLDSAKeys(c) }

type importMLDSAKeysConfig struct {
	KeysFile  string `long:"keys-file" short:"f" description:"Keys file location (default: ~/.qdagwallet/keys.json (*nix), %USERPROFILE%\\AppData\\Local\\Qdagwallet\\key.json (Windows))"`
	InputFile string `long:"input" short:"i" description:"A cosigner's file from the export command of the same level" required:"true"`
	level     mldsa.Level
	config.NetworkFlags
}

func (c *importMLDSAKeysConfig) networkFlags() *config.NetworkFlags { return &c.NetworkFlags }
func (c *importMLDSAKeysConfig) run() error                         { return importMLDSAKeys(c) }

type versionConfig struct{}

type getDaemonVersionConfig struct {
	DaemonAddress string `long:"daemonaddress" short:"d" description:"Wallet daemon server to connect to"`
}

func parseCommandLine() (subCommand string, config any) {
	cfg := &configFlags{}
	parser := flags.NewParser(cfg, flags.PrintErrors|flags.HelpFlag)

	createConf := &createConfig{}
	_, _ = parser.AddCommand(createSubCmd, "Creates a new wallet (`--import` to recover from seed)",
		"Creates a private key and 3 public addresses, one for each of MainNet, TestNet and DevNet. "+
			"Import existing private key and public addresses from seed using `--import`.", createConf)

	balanceConf := &balanceConfig{DaemonAddress: defaultListen}
	_, _ = parser.AddCommand(balanceSubCmd, "Shows the balance of a public address",
		"Shows the balance for a public address in QuantumDAG", balanceConf)

	utxosConf := &utxosConfig{DaemonAddress: defaultListen}
	_, _ = parser.AddCommand(utxosSubCmd, "Lists the UTXOs of the wallet",
		"Lists every UTXO on the wallet's addresses with its address, amount and derivation path", utxosConf)

	spamConf := &autoCompoundConfig{DaemonAddress: defaultListen}
	_, _ = parser.AddCommand(autoCompoundSubCmd, "Sends a QuantumDAG compound transactions automatically",
		"Sends a QuantumDAG compound transactions automatically", spamConf)

	sendConf := &sendConfig{DaemonAddress: defaultListen}
	_, _ = parser.AddCommand(sendSubCmd, "Sends a QuantumDAG transaction to a public address",
		"Sends a QuantumDAG transaction to a public address", sendConf)

	protectConf := &protectConfig{DaemonAddress: defaultListen}
	_, _ = parser.AddCommand(protectSubCmd, "Moves QDAG not yet protected by ML-DSA to a new ML-DSA-44 address of the wallet",
		"Shows the QDAG on the wallet's Schnorr or ECDSA addresses, then, after you confirm (or with --yes), moves it to "+
			"a new post-quantum ML-DSA-44 address of the same wallet, in as many transactions as needed, and reports what is "+
			"left. QDAG already on ML-DSA addresses of any level is never moved. Confirming covers the listed addresses, not "+
			"only the amount shown: coins on them that become spendable, and payments that arrive on them, during the run "+
			"can move too. Each "+
			"transaction pays the wallet's normal fee. Each confirmed run uses a new ML-DSA-44 address. Requires ML-DSA-44 "+
			"to be active on the network. Not for multisig, imported or watch-only wallets. Stop auto-compound first. It "+
			"checks that the wallet daemon runs on this keys file, with the same signature type, by its addresses; these do "+
			"not tell apart networks that share an address prefix (the testnets; mainnet and devnet), so start the daemon on "+
			"the network given to protect. The daemon decides which network funds move on. On any network, each transaction "+
			"pays only its fee and the new address this wallet's mnemonic was just shown to sign for, so the wrong network "+
			"cannot send funds to anyone else. If interrupted after creating a transaction, its "+
			"inputs may stay reserved until a refresh after 60 minutes, or a daemon restart.", protectConf)

	voteConf := &voteConfig{DaemonAddress: defaultListen}
	voteCommand, _ := parser.AddCommand(voteSubCmd, "Votes on a poll by sending QDAG with vote payload (disabled)",
		"Votes on a poll by sending QDAG with vote payload to the voting platform. Disabled until QuantumDAG has one", voteConf)
	if voteCommand != nil {
		voteCommand.Hidden = votingAddress == ""
	}

	sweepConf := &sweepConfig{DaemonAddress: defaultListen}
	_, _ = parser.AddCommand(sweepSubCmd, "Sends all funds associated with the given schnorr private key to a new address of the current wallet",
		"Sends all funds associated with the given schnorr private key to a newly created external (i.e. not a change) address of the "+
			"keyfile that is under the daemon's contol. Can be used with a private key generated with the genkeypair utilily "+
			"to send funds to your main wallet.", sweepConf)

	createUnsignedTransactionConf := &createUnsignedTransactionConfig{DaemonAddress: defaultListen}
	_, _ = parser.AddCommand(createUnsignedTransactionSubCmd, "Create an unsigned QuantumDAG transaction",
		"Create an unsigned QuantumDAG transaction", createUnsignedTransactionConf)

	signConf := &signConfig{}
	_, _ = parser.AddCommand(signSubCmd, "Sign the given partially signed transaction",
		"Sign the given partially signed transaction", signConf)

	broadcastConf := &broadcastConfig{DaemonAddress: defaultListen}
	_, _ = parser.AddCommand(broadcastSubCmd, "Broadcast the given transaction",
		"Broadcast the given transaction", broadcastConf)

	parseConf := &parseConfig{}
	_, _ = parser.AddCommand(parseSubCmd, "Parse the given transaction and print its contents",
		"Parse the given transaction and print its contents", parseConf)

	showAddressesConf := &showAddressesConfig{DaemonAddress: defaultListen}
	_, _ = parser.AddCommand(showAddressesSubCmd, "Shows all generated public addresses of the current wallet",
		"Shows all generated public addresses of the current wallet", showAddressesConf)

	newAddressConf := &newAddressConfig{DaemonAddress: defaultListen}
	_, _ = parser.AddCommand(newAddressSubCmd, "Generates new public address of the current wallet and shows it",
		"Generates new public address of the current wallet and shows it", newAddressConf)

	dumpUnencryptedDataConf := &dumpUnencryptedDataConfig{}
	_, _ = parser.AddCommand(dumpUnencryptedDataSubCmd, "Prints the unencrypted wallet data",
		"Prints the unencrypted wallet data including its private keys. Anyone that sees it can access "+
			"the funds. Use only on safe environment.", dumpUnencryptedDataConf)

	importPrivateKeyConf := &importPrivateKeyConfig{}
	_, _ = parser.AddCommand(importPrivateKeySubCmd, "Creates a wallet from a Schnorr private key, such as one from genkeypair",
		"Creates a keys file holding only the given Schnorr private key - such as one printed by the genkeypair "+
			"utility - encrypted with a new password, like create does for a new wallet. Run the daemon on that keys file "+
			"to use it; it is a wallet of its own, separate from any qdagwallet wallet.", importPrivateKeyConf)

	importWebWalletConf := &importWebWalletConfig{}
	_, _ = parser.AddCommand(importWebWalletSubCmd, "Creates a wallet from a QDAG web wallet",
		"Creates a keys file holding only a QDAG web wallet (github.com/QuantumDAG/qdag-wallet), from its mnemonic "+
			"or from an encrypted export, encrypted with a new password, like create does for a new wallet. The web "+
			"wallet derives every address with hardened derivation, so a fixed number of receive and change addresses "+
			"is imported (--num-addresses); import it again with a larger number to extend it. Run the daemon on that "+
			"keys file to use it; it is a wallet of its own, separate from any qdagwallet wallet.", importWebWalletConf)
	mldsaKeysConfs := make(map[string]mldsaKeysConfig)
	for _, level := range mldsa.Levels {
		addMLDSAKeysCommands(parser, level, mldsaKeysConfs)
	}

	startDaemonConf := &startDaemonConfig{
		RPCServer: defaultRPCServer,
		Listen:    defaultListen,
	}
	_, _ = parser.AddCommand(startDaemonSubCmd, "Start the wallet daemon", "Start the wallet daemon", startDaemonConf)
	_, _ = parser.AddCommand(versionSubCmd, "Get the wallet version", "Get the wallet version", &versionConfig{})
	getDaemonVersionConf := &getDaemonVersionConfig{DaemonAddress: defaultListen}
	_, _ = parser.AddCommand(getDaemonVersionSubCmd, "Get the wallet daemon version", "Get the wallet daemon version", getDaemonVersionConf)

	_, err := parser.Parse()
	if err != nil {
		var flagsErr *flags.Error
		if ok := errors.As(err, &flagsErr); ok && flagsErr.Type == flags.ErrHelp {
			os.Exit(0)
		}
		os.Exit(1)
		return "", nil
	}

	switch parser.Command.Active.Name {
	case createSubCmd:
		combineNetworkFlags(&createConf.NetworkFlags, &cfg.NetworkFlags)
		err := createConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = createConf
	case balanceSubCmd:
		combineNetworkFlags(&balanceConf.NetworkFlags, &cfg.NetworkFlags)
		err := balanceConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = balanceConf
	case utxosSubCmd:
		combineNetworkFlags(&utxosConf.NetworkFlags, &cfg.NetworkFlags)
		err := utxosConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = utxosConf
	case autoCompoundSubCmd:
		combineNetworkFlags(&spamConf.NetworkFlags, &cfg.NetworkFlags)
		err := spamConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = spamConf
	case sendSubCmd:
		combineNetworkFlags(&sendConf.NetworkFlags, &cfg.NetworkFlags)
		err := sendConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		err = validateSendConfig(sendConf)
		if err != nil {
			printErrorAndExit(err)
		}
		config = sendConf
	case protectSubCmd:
		combineNetworkFlags(&protectConf.NetworkFlags, &cfg.NetworkFlags)
		if err := protectConf.ResolveNetwork(parser); err != nil {
			printErrorAndExit(err)
		}
		if err := validateProtectLimit(protectConf.Limit); err != nil {
			printErrorAndExit(err)
		}
		config = protectConf
	case voteSubCmd:
		combineNetworkFlags(&voteConf.NetworkFlags, &cfg.NetworkFlags)
		err := voteConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = voteConf
	case sweepSubCmd:
		combineNetworkFlags(&sweepConf.NetworkFlags, &cfg.NetworkFlags)
		err := sweepConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = sweepConf
	case createUnsignedTransactionSubCmd:
		combineNetworkFlags(&createUnsignedTransactionConf.NetworkFlags, &cfg.NetworkFlags)
		err := createUnsignedTransactionConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		err = validateCreateUnsignedTransactionConf(createUnsignedTransactionConf)
		if err != nil {
			printErrorAndExit(err)
		}
		config = createUnsignedTransactionConf
	case signSubCmd:
		combineNetworkFlags(&signConf.NetworkFlags, &cfg.NetworkFlags)
		err := signConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = signConf
	case broadcastSubCmd:
		combineNetworkFlags(&broadcastConf.NetworkFlags, &cfg.NetworkFlags)
		err := broadcastConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = broadcastConf
	case parseSubCmd:
		combineNetworkFlags(&parseConf.NetworkFlags, &cfg.NetworkFlags)
		err := parseConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = parseConf
	case showAddressesSubCmd:
		combineNetworkFlags(&showAddressesConf.NetworkFlags, &cfg.NetworkFlags)
		err := showAddressesConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = showAddressesConf
	case newAddressSubCmd:
		combineNetworkFlags(&newAddressConf.NetworkFlags, &cfg.NetworkFlags)
		err := newAddressConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = newAddressConf
	case dumpUnencryptedDataSubCmd:
		combineNetworkFlags(&dumpUnencryptedDataConf.NetworkFlags, &cfg.NetworkFlags)
		err := dumpUnencryptedDataConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = dumpUnencryptedDataConf
	case importPrivateKeySubCmd:
		combineNetworkFlags(&importPrivateKeyConf.NetworkFlags, &cfg.NetworkFlags)
		err := importPrivateKeyConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = importPrivateKeyConf
	case importWebWalletSubCmd:
		combineNetworkFlags(&importWebWalletConf.NetworkFlags, &cfg.NetworkFlags)
		err := importWebWalletConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		err = validateImportWebWalletConfig(importWebWalletConf)
		if err != nil {
			printErrorAndExit(err)
		}
		config = importWebWalletConf
	case startDaemonSubCmd:
		combineNetworkFlags(&startDaemonConf.NetworkFlags, &cfg.NetworkFlags)
		err := startDaemonConf.ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = startDaemonConf
	case versionSubCmd:
	case getDaemonVersionSubCmd:
		config = getDaemonVersionConf
	default:
		mldsaKeysConf, ok := mldsaKeysConfs[parser.Command.Active.Name]
		if !ok {
			break
		}
		if generateConf, ok := mldsaKeysConf.(*generateMLDSAKeysConfig); ok {
			generateConf.countSet = parser.Command.Active.FindOptionByLongName("count").IsSet()
		}
		combineNetworkFlags(mldsaKeysConf.networkFlags(), &cfg.NetworkFlags)
		err := mldsaKeysConf.networkFlags().ResolveNetwork(parser)
		if err != nil {
			printErrorAndExit(err)
		}
		config = mldsaKeysConf
	}

	return parser.Command.Active.Name, config
}

// addMLDSAKeysCommands registers the key pool commands of one ML-DSA level, and their configurations in
// confs by command name.
func addMLDSAKeysCommands(parser *flags.Parser, level mldsa.Level, confs map[string]mldsaKeysConfig) {
	add := func(name, short, long string, conf mldsaKeysConfig) {
		_, _ = parser.AddCommand(name, short, long, conf)
		confs[name] = conf
	}
	add(generateMLDSAKeysSubCmd(level), fmt.Sprintf("Generates the wallet's post-quantum %s keys", level),
		fmt.Sprintf("Derives %[1]s keys from the wallet's mnemonic(s) and stores their public key hashes in the keys file, "+
			"so the daemon can create and watch %[1]s addresses. New wallets get 500 per key chain "+
			"automatically; run this for an older wallet, or to go beyond that. %[1]s addresses share their "+
			"indexes with the wallet's other addresses, so without --count it covers 500 indexes past the highest "+
			"one the wallet has used, up to the last addressable index. Use --count explicitly for large extensions. "+
			"Stop the daemon first. "+
			"Multisig cosigners must export and import the result again afterwards.", level),
		&generateMLDSAKeysConfig{level: level})
	add(exportMLDSAKeysSubCmd(level), fmt.Sprintf("Exports this multisig wallet's %s keys for the other cosigners", level),
		fmt.Sprintf("Writes the %[1]s public key hashes this multisig wallet holds to a file. Every cosigner of an %[1]s "+
			"multisig needs every other cosigner's file, because %[1]s keys cannot be derived from extended public keys. "+
			"The file holds no secrets.", level),
		&exportMLDSAKeysConfig{level: level})
	add(importMLDSAKeysSubCmd(level), fmt.Sprintf("Imports a cosigner's %s keys into this multisig wallet", level),
		fmt.Sprintf("Adds the %s public key hashes from another cosigner's %s file. Stop the daemon first.",
			level, exportMLDSAKeysSubCmd(level)),
		&importMLDSAKeysConfig{level: level})
}

func validateCreateUnsignedTransactionConf(conf *createUnsignedTransactionConfig) error {
	if (!conf.IsSendAll && conf.SendAmount == "") ||
		(conf.IsSendAll && conf.SendAmount != "") {

		return errors.New("exactly one of '--send-amount' or '--send-all' must be specified")
	}
	return nil
}

func validateSendConfig(conf *sendConfig) error {
	if (!conf.IsSendAll && conf.SendAmount == "") ||
		(conf.IsSendAll && conf.SendAmount != "") {

		return errors.New("exactly one of '--send-amount' or '--send-all' must be specified")
	}
	return nil
}

// protect checks --limit before it starts, because a bad value would otherwise surface only from the
// builders, after a receive address was taken. 10,000,000 is the node's own bound (GetUTXOsByAddresses).
func validateProtectLimit(limit string) error {
	if limit == "" {
		return nil
	}
	value, err := strconv.ParseUint(limit, 10, 32)
	if err != nil || value > 10_000_000 {
		return errors.Errorf("invalid --limit %q: give a number of UTXOs from 0 (the node's default limit) to 10000000", limit)
	}
	return nil
}

func combineNetworkFlags(dst, src *config.NetworkFlags) {
	dst.Testnet = dst.Testnet || src.Testnet
	dst.Simnet = dst.Simnet || src.Simnet
	dst.Devnet = dst.Devnet || src.Devnet
	if dst.OverrideDAGParamsFile == "" {
		dst.OverrideDAGParamsFile = src.OverrideDAGParamsFile
	}
}
