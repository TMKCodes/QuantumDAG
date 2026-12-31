package dagconfig

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/merkle"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/muhash"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionhelper"
	"github.com/QuantumDAG/QDAG/v2/util"
	"github.com/pkg/errors"
	"golang.org/x/crypto/blake2b"
)

const (
	// NetworkDefinitionFilename is the file next to an executable that makes it run that network.
	NetworkDefinitionFilename = "qdag-network.json"

	// networkDefinitionFormatVersion is part of the consensus commitment. Raise it when a rule that custom
	// networks take from mainnet changes: a network made before then keeps its old programs instead of being
	// split by new ones. Version 2 has MaxBlockLevel 242 instead of 225. Version 3 enforces
	// bounded merge depth from genesis instead of from DAA score 44,334,184. Version 4 pays the rewards of
	// red blocks to the miner of the block that merges them instead of to their own miners. Version 5 has a
	// difficulty window of 2,640 blocks instead of 5,280, and limits how much harder a block can get.
	networkDefinitionFormatVersion = 5
	maxNetworkDefinitionSize       = 64 * 1024

	// customGenesisBits is the difficulty a custom network starts at, until its difficulty window has
	// enough blocks. A fast desktop processor mines about 10 blocks per second at it, so that one ordinary
	// computer can start a network.
	customGenesisBits = 0x1f03ffff

	// customSubsidyYears is how many yearly steps the reward has. The last one is paid from then on.
	customSubsidyYears = 200
	// customSupplyYears is the time within which the supply must fit constants.MaxSompi.
	customSupplyYears = 100

	secondsPerYear = 31_557_600

	maxNetworkNameLength    = 40
	maxGenesisMessageLength = 100
	maxNetworkSeeds         = 16
	maxLaunchBlocks         = 31_557_600 / 12 * 10 // a month
	maxLaunchDelay          = 90 * 24 * time.Hour
)

// NetworkDefinition describes a network that is not built into the code: a fork of QuantumDAG with its own
// genesis, ledger, addresses and emission. Everything else is as on mainnet.
//
// The genesis block commits to every field that is part of consensus, and the network's name holds a part of
// the genesis hash. Nodes with different rules thus have different names, and refuse each other in the
// handshake. The fields that are not consensus - Ticker, the seeds and Website - can change later.
type NetworkDefinition struct {
	FormatVersion int `json:"formatVersion"`
	// Name is the name people read, and ID the one used in file names and the network's name.
	Name          string `json:"name"`
	ID            string `json:"id"`
	Ticker        string `json:"ticker"`
	AddressPrefix string `json:"addressPrefix"`
	P2PPort       uint16 `json:"p2pPort"`
	RPCPort       uint16 `json:"rpcPort"`

	// GenesisTimestamp is in milliseconds. No block can be older, so a time in the future is a launch time.
	GenesisTimestamp int64  `json:"genesisTimestamp"`
	GenesisMessage   string `json:"genesisMessage"`

	// BlockReward is the reward of a block, in sompi, in the first year after the launch blocks.
	BlockReward uint64 `json:"blockReward"`
	// YearlyReductionPermille is how much lower the reward is each year, in thousandths.
	YearlyReductionPermille uint64 `json:"yearlyReductionPermille"`
	// LaunchBlocks blocks at the start pay LaunchBlockReward instead.
	LaunchBlocks      uint64 `json:"launchBlocks"`
	LaunchBlockReward uint64 `json:"launchBlockReward"`

	// DNSSeeds are names of DNS seeders, and SeedNodes are nodes, as host or host:port.
	DNSSeeds  []string `json:"dnsSeeds"`
	SeedNodes []string `json:"seedNodes"`
	Website   string   `json:"website"`
}

// NetworkDefinitionError names the field that is wrong, by its JSON name, so that a form can show it there.
type NetworkDefinitionError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e *NetworkDefinitionError) Error() string {
	return e.Field + ": " + e.Message
}

var (
	networkIDPattern     = regexp.MustCompile(`^[a-z][a-z0-9]{2,19}$`)
	tickerPattern        = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,7}$`)
	addressPrefixPattern = regexp.MustCompile(`^[a-z]{2,20}$`)
	hostPattern          = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	websitePattern       = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:[0-9]+)?(/[A-Za-z0-9._~/-]*)?$`)

	// reservedNames are not available, so that a fork is not taken for the network it came from.
	reservedNames = []string{"quantumdag", "qdag"}
)

func isReservedName(name string) bool {
	for _, reserved := range reservedNames {
		if strings.HasPrefix(name, reserved) {
			return true
		}
	}
	return false
}

func isPlainText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsPrint(r) })
}

// Validate returns everything that is wrong with the definition.
func (d *NetworkDefinition) Validate() []*NetworkDefinitionError {
	var problems []*NetworkDefinitionError
	check := func(ok bool, field, message string) {
		if !ok {
			problems = append(problems, &NetworkDefinitionError{Field: field, Message: message})
		}
	}

	check(d.FormatVersion == networkDefinitionFormatVersion, "formatVersion", "This file needs another version of the software.")

	check(d.Name != "" && strings.TrimSpace(d.Name) == d.Name && utf8.RuneCountInString(d.Name) <= maxNetworkNameLength &&
		isPlainText(d.Name), "name", "Enter a name of 1 to 40 characters.")
	check(!isReservedName(strings.ReplaceAll(strings.ToLower(d.Name), " ", "")), "name",
		"Choose a name that does not start with QuantumDAG or QDAG.")
	check(networkIDPattern.MatchString(d.ID), "id",
		"Use 3 to 20 lowercase letters and digits, starting with a letter.")
	check(!isReservedName(d.ID), "id", "Names starting with quantumdag or qdag are reserved.")
	check(tickerPattern.MatchString(d.Ticker), "ticker", "Use 2 to 8 capital letters and digits, starting with a letter.")
	check(!isReservedName(strings.ToLower(d.Ticker)), "ticker", "QDAG is the ticker of QuantumDAG.")
	check(addressPrefixPattern.MatchString(d.AddressPrefix), "addressPrefix", "Use 2 to 20 lowercase letters.")
	check(!isReservedName(d.AddressPrefix), "addressPrefix", "Prefixes starting with quantumdag or qdag are reserved.")

	check(d.P2PPort >= 1024, "p2pPort", "Use a port from 1024 to 65535.")
	check(d.RPCPort >= 1024, "rpcPort", "Use a port from 1024 to 65535.")
	check(d.P2PPort != d.RPCPort, "rpcPort", "The two ports must differ.")

	check(d.GenesisTimestamp > 0, "genesisTimestamp", "The start time is missing.")
	check(len(d.GenesisMessage) <= maxGenesisMessageLength && isPlainText(d.GenesisMessage), "genesisMessage",
		"Use at most 100 plain characters on one line.")

	check(d.YearlyReductionPermille <= 1000, "yearlyReductionPermille", "Use 0 to 100 percent.")
	check(d.BlockReward > 0, "blockReward", "Enter a reward above 0, or nobody has a reason to mine.")
	check(d.LaunchBlocks <= maxLaunchBlocks, "launchBlocks", "The launch phase can last a month at most.")
	check((d.LaunchBlocks == 0) == (d.LaunchBlockReward == 0), "launchBlockReward",
		"Set both the launch blocks and their reward, or neither.")
	if d.YearlyReductionPermille <= 1000 && d.LaunchBlocks <= maxLaunchBlocks {
		_, fits := d.supplyAfterYears(customSupplyYears)
		check(fits, "blockReward", "Too many coins: at most 17.1 billion can exist in the first 100 years. "+
			"Lower the reward, or reduce it more each year.")
	}

	check(len(d.DNSSeeds) <= maxNetworkSeeds, "dnsSeeds", "Use at most 16.")
	for _, seed := range d.DNSSeeds {
		check(hostPattern.MatchString(seed) && net.ParseIP(seed) == nil, "dnsSeeds", strconv.Quote(seed)+" is not a host name.")
	}
	check(len(d.SeedNodes) <= maxNetworkSeeds, "seedNodes", "Use at most 16.")
	for _, seed := range d.SeedNodes {
		// A wrong P2PPort is reported above.
		_, _, err := splitSeedNode(seed, max(d.P2PPort, 1))
		check(err == nil, "seedNodes", strconv.Quote(seed)+" is not an address such as 203.0.113.5 or node.example.com:4000.")
	}
	check(d.Website == "" || len(d.Website) <= 200 && websitePattern.MatchString(d.Website), "website",
		"Enter an address such as https://example.com.")
	return problems
}

// ValidateLaunch checks what only matters when a network is created: that its start is not in the past or too
// far away.
func (d *NetworkDefinition) ValidateLaunch(now time.Time) []*NetworkDefinitionError {
	start := time.UnixMilli(d.GenesisTimestamp)
	if start.Before(now.Add(-time.Hour)) || start.After(now.Add(maxLaunchDelay)) {
		return []*NetworkDefinitionError{{
			Field: "genesisTimestamp", Message: "Choose a start time within the next 90 days.",
		}}
	}
	return nil
}

func splitSeedNode(seed string, defaultPort uint16) (host, port string, err error) {
	host, port, err = net.SplitHostPort(seed)
	if err != nil {
		host, port = strings.Trim(seed, "[]"), strconv.Itoa(int(defaultPort))
	}
	if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
		return "", "", errors.Errorf("%s has an invalid port", seed)
	}
	if net.ParseIP(host) == nil && !hostPattern.MatchString(host) {
		return "", "", errors.Errorf("%s has an invalid host", seed)
	}
	return host, port, nil
}

func blocksPerSecond() uint64 {
	return uint64(time.Second / MainnetParams.TargetTimePerBlock)
}

// subsidyPerSecondByYear returns the yearly steps of the reward. Integers only: it is consensus.
func (d *NetworkDefinition) subsidyPerSecondByYear() []uint64 {
	table := make([]uint64, 0, customSubsidyYears)
	reward := d.BlockReward
	for len(table) < customSubsidyYears {
		table = append(table, reward*blocksPerSecond())
		if reward == 0 {
			break
		}
		reward = reward * (1000 - d.YearlyReductionPermille) / 1000
	}
	return table
}

// supplyAfterYears returns the sompi that exist when the launch blocks and years more years have passed, and
// false when that is more than constants.MaxSompi.
func (d *NetworkDefinition) supplyAfterYears(years int) (uint64, bool) {
	// Checked by division first, so that nothing below overflows.
	if d.BlockReward > constants.MaxSompi/(secondsPerYear*blocksPerSecond()) {
		return 0, false
	}
	if d.LaunchBlocks > 0 && d.LaunchBlockReward > constants.MaxSompi/d.LaunchBlocks {
		return 0, false
	}
	supply := d.LaunchBlocks * d.LaunchBlockReward
	table := d.subsidyPerSecondByYear()
	for year := range years {
		supply += table[min(year, len(table)-1)] * secondsPerYear
		if supply > constants.MaxSompi {
			return 0, false
		}
	}
	return supply, true
}

// Emission is what a definition's reward schedule adds up to, in sompi.
type Emission struct {
	// LaunchSupply is paid by the launch blocks, FirstYear by the year after them.
	LaunchSupply uint64
	FirstYear    uint64
	// SupplyByYear is what exists after each of the first years, starting with the launch blocks alone.
	SupplyByYear []uint64
	// Final is what exists after the first hundred years, and Endless whether blocks still pay then.
	Final   uint64
	Endless bool
}

// Emission returns the definition's emission. The definition must be valid.
func (d *NetworkDefinition) Emission(years int) *Emission {
	table := d.subsidyPerSecondByYear()
	emission := &Emission{
		LaunchSupply: d.LaunchBlocks * d.LaunchBlockReward,
		FirstYear:    table[0] * secondsPerYear,
		Endless:      table[min(customSupplyYears, len(table)-1)] > 0,
	}
	for year := range years + 1 {
		supply, _ := d.supplyAfterYears(year)
		emission.SupplyByYear = append(emission.SupplyByYear, supply)
	}
	emission.Final, _ = d.supplyAfterYears(customSupplyYears)
	return emission
}

// consensusCommitment hashes the fields that nodes have to agree on.
func (d *NetworkDefinition) consensusCommitment() [blake2b.Size256]byte {
	var buffer bytes.Buffer
	for _, text := range []string{"QDAGNetworkDefinition", d.ID, d.Name, d.AddressPrefix, d.GenesisMessage} {
		_ = binary.Write(&buffer, binary.LittleEndian, uint32(len(text)))
		buffer.WriteString(text)
	}
	_ = binary.Write(&buffer, binary.LittleEndian, []uint64{
		uint64(d.FormatVersion), uint64(d.GenesisTimestamp), customGenesisBits,
		d.BlockReward, d.YearlyReductionPermille, d.LaunchBlocks, d.LaunchBlockReward,
	})
	return blake2b.Sum256(buffer.Bytes())
}

func (d *NetworkDefinition) genesisBlock() *externalapi.DomainBlock {
	payload := make([]byte, 8)                                             // Blue score
	payload = binary.LittleEndian.AppendUint64(payload, 0)                 // Subsidy
	payload = append(payload, 0x00, 0x00 /* script version */, 0x01, 0x00) // OP-FALSE, with its length
	payload = append(payload, d.GenesisMessage...)
	commitment := d.consensusCommitment()
	payload = append(payload, commitment[:]...)

	transactions := []*externalapi.DomainTransaction{transactionhelper.NewSubnetworkTransaction(0,
		[]*externalapi.DomainTransactionInput{}, []*externalapi.DomainTransactionOutput{},
		&subnetworks.SubnetworkIDCoinbase, 0, payload)}
	return &externalapi.DomainBlock{
		Header: blockheader.NewImmutableBlockHeader(
			0,
			[]externalapi.BlockLevelParents{},
			merkle.CalculateHashMerkleRoot(transactions),
			&externalapi.DomainHash{},
			externalapi.NewDomainHashFromByteArray(muhash.EmptyMuHashHash.AsArray()),
			d.GenesisTimestamp,
			customGenesisBits,
			0,
			0,
			0,
			big.NewInt(0),
			&externalapi.DomainHash{},
		),
		Transactions: transactions,
	}
}

func networkName(id string, genesisHash *externalapi.DomainHash) string {
	return id + "-" + hex.EncodeToString(genesisHash.ByteSlice()[:4])
}

// NetworkName returns the name nodes of this network introduce themselves with.
func (d *NetworkDefinition) NetworkName() string {
	return networkName(d.ID, consensushashing.BlockHash(d.genesisBlock()))
}

// Params returns the parameters of the network, and makes its address prefix known to the util package.
func (d *NetworkDefinition) Params() (*Params, error) {
	if problems := d.Validate(); len(problems) > 0 {
		return nil, errors.WithStack(problems[0])
	}
	prefix, err := util.RegisterBech32Prefix(d.AddressPrefix)
	if err != nil {
		return nil, err
	}

	definition := *d
	params := MainnetParams
	params.Definition = &definition
	params.GenesisBlock = d.genesisBlock()
	params.GenesisHash = consensushashing.BlockHash(params.GenesisBlock)
	params.Name = networkName(d.ID, params.GenesisHash)
	params.Net = appmessage.QuantumDAGNet(binary.LittleEndian.Uint32(params.GenesisHash.ByteSlice()))
	params.DefaultPort = strconv.Itoa(int(d.P2PPort))
	params.RPCPort = strconv.Itoa(int(d.RPCPort))
	params.DNSSeeds = definition.DNSSeeds
	params.GRPCSeeds = nil
	params.SeedNodes = nil
	for _, seed := range d.SeedNodes {
		host, port, err := splitSeedNode(seed, d.P2PPort)
		if err != nil {
			return nil, err
		}
		params.SeedNodes = append(params.SeedNodes, net.JoinHostPort(host, port))
	}
	params.Prefix = prefix

	params.SubsidyGenesisReward = 0
	params.PreDeflationaryPhaseBaseSubsidy = d.LaunchBlockReward
	params.DeflationaryPhaseDaaScore = d.LaunchBlocks
	params.SubsidyPerSecondByYear = d.subsidyPerSecondByYear()
	params.DeflationaryPhaseBaseSubsidy = params.SubsidyPerSecondByYear[0]

	// A new network has no headers proof to give, so nodes have to be able to sync from genesis.
	params.DisallowDirectBlocksOnTopOfGenesis = false
	return &params, nil
}

// ParseNetworkDefinition reads a definition from JSON. It does not validate it.
func ParseNetworkDefinition(reader io.Reader) (*NetworkDefinition, error) {
	decoder := json.NewDecoder(io.LimitReader(reader, maxNetworkDefinitionSize))
	// An unknown field may be a rule that this version would not follow.
	decoder.DisallowUnknownFields()
	definition := &NetworkDefinition{}
	if err := decoder.Decode(definition); err != nil {
		return nil, errors.Wrap(err, "this is not a network definition")
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("there is something after the network definition")
	}
	return definition, nil
}

// NewNetworkDefinition returns a definition of the current format with no other field set.
func NewNetworkDefinition() *NetworkDefinition {
	return &NetworkDefinition{FormatVersion: networkDefinitionFormatVersion, DNSSeeds: []string{}, SeedNodes: []string{}}
}

// LoadNetworkDefinition returns the parameters of the network defined in the file at path.
func LoadNetworkDefinition(path string) (*Params, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.WithStack(err)
	}
	defer file.Close()
	definition, err := ParseNetworkDefinition(file)
	if err != nil {
		return nil, errors.Wrap(err, path)
	}
	params, err := definition.Params()
	return params, errors.Wrap(err, path)
}
