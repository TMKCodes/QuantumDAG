package dagconfig

import (
	"bytes"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/util"
)

func testDefinition() *NetworkDefinition {
	definition := NewNetworkDefinition()
	definition.Name, definition.ID, definition.Ticker, definition.AddressPrefix = "Moon Shot", "moonshot", "MOON", "moon"
	definition.P2PPort, definition.RPCPort = 20001, 20000
	definition.GenesisTimestamp, definition.GenesisMessage = 1_800_000_000_000, "Hello"
	definition.BlockReward, definition.YearlyReductionPermille = 5*constants.SompiPerQuantumDAG, 200
	definition.SeedNodes = []string{"203.0.113.5", "node.example.com:4000", "[2001:db8::1]:4000", "2001:db8::2"}
	return definition
}

func TestNetworkDefinitionParams(t *testing.T) {
	definition := testDefinition()
	params, err := definition.Params()
	if err != nil {
		t.Fatalf("Params: %+v", err)
	}
	// A changed derivation would split every network made before the change.
	const expectedName = "moonshot-75b16181"
	if params.Name != expectedName || definition.NetworkName() != expectedName {
		t.Errorf("the network is called %s, want %s", params.Name, expectedName)
	}
	if params.Ticker() != "MOON" || MainnetParams.Ticker() != "QDAG" {
		t.Errorf("wrong tickers %s and %s", params.Ticker(), MainnetParams.Ticker())
	}
	expectedSeeds := "203.0.113.5:20001 node.example.com:4000 [2001:db8::1]:4000 [2001:db8::2]:20001"
	if got := strings.Join(params.SeedNodes, " "); got != expectedSeeds {
		t.Errorf("the seed nodes are %s, want %s", got, expectedSeeds)
	}
	if len(params.DNSSeeds) != 0 || params.DefaultPort != "20001" || params.RPCPort != "20000" {
		t.Errorf("mainnet's identity is left: %v %s %s", params.DNSSeeds, params.DefaultPort, params.RPCPort)
	}
	if MainnetParams.Name != "quantumdag-mainnet" || MainnetParams.Definition != nil || MainnetParams.SubsidyPerSecondByYear != nil {
		t.Errorf("making a network changed mainnet")
	}

	address, err := util.NewAddressPublicKey(make([]byte, util.PublicKeySize), params.Prefix)
	if err != nil {
		t.Fatalf("NewAddressPublicKey: %+v", err)
	}
	if !strings.HasPrefix(address.EncodeAddress(), "moon:") {
		t.Errorf("got the address %s", address)
	}
	if _, err := util.DecodeAddress(address.EncodeAddress(), params.Prefix); err != nil {
		t.Errorf("DecodeAddress: %+v", err)
	}
	if _, err := util.DecodeAddress(address.EncodeAddress(), MainnetParams.Prefix); err == nil {
		t.Errorf("mainnet accepts the address of another network")
	}
}

// TestNetworkNameFollowsConsensus pins which fields make another network. Nodes compare only the name, so a
// consensus field that does not change it would let nodes with different rules connect.
func TestNetworkNameFollowsConsensus(t *testing.T) {
	name := testDefinition().NetworkName()
	for field, change := range map[string]func(*NetworkDefinition){
		"name":                    func(d *NetworkDefinition) { d.Name = "Moon Shop" },
		"addressPrefix":           func(d *NetworkDefinition) { d.AddressPrefix = "noom" },
		"genesisTimestamp":        func(d *NetworkDefinition) { d.GenesisTimestamp++ },
		"genesisMessage":          func(d *NetworkDefinition) { d.GenesisMessage = "" },
		"blockReward":             func(d *NetworkDefinition) { d.BlockReward++ },
		"yearlyReductionPermille": func(d *NetworkDefinition) { d.YearlyReductionPermille++ },
		"launchBlocks":            func(d *NetworkDefinition) { d.LaunchBlocks++ },
		"launchBlockReward":       func(d *NetworkDefinition) { d.LaunchBlockReward++ },
	} {
		definition := testDefinition()
		change(definition)
		if definition.NetworkName() == name {
			t.Errorf("changing %s keeps the network's name", field)
		}
	}
	definition := testDefinition()
	definition.Ticker, definition.Website, definition.P2PPort, definition.RPCPort = "SHOT", "https://example.com", 5001, 5000
	definition.SeedNodes, definition.DNSSeeds = nil, []string{"seed.example.com"}
	if definition.NetworkName() != name {
		t.Errorf("changing what is not consensus makes another network")
	}
}

func TestNetworkDefinitionValidate(t *testing.T) {
	if problems := testDefinition().Validate(); len(problems) != 0 {
		t.Fatalf("a valid definition has the problem %s", problems[0])
	}
	for name, test := range map[string]struct {
		field  string
		change func(*NetworkDefinition)
	}{
		"other format":       {"formatVersion", func(d *NetworkDefinition) { d.FormatVersion = 2 }},
		"no name":            {"name", func(d *NetworkDefinition) { d.Name = "" }},
		"line break":         {"name", func(d *NetworkDefinition) { d.Name = "a\nb" }},
		"QuantumDAG":         {"name", func(d *NetworkDefinition) { d.Name = "Quantum DAG 2" }},
		"script in ID":       {"id", func(d *NetworkDefinition) { d.ID = "a;rm" }},
		"path in ID":         {"id", func(d *NetworkDefinition) { d.ID = "../moon" }},
		"reserved ID":        {"id", func(d *NetworkDefinition) { d.ID = "qdagx" }},
		"lower ticker":       {"ticker", func(d *NetworkDefinition) { d.Ticker = "moon" }},
		"QDAG ticker":        {"ticker", func(d *NetworkDefinition) { d.Ticker = "QDAG" }},
		"mainnet prefix":     {"addressPrefix", func(d *NetworkDefinition) { d.AddressPrefix = "quantumdag" }},
		"digit in prefix":    {"addressPrefix", func(d *NetworkDefinition) { d.AddressPrefix = "moon1" }},
		"low port":           {"p2pPort", func(d *NetworkDefinition) { d.P2PPort = 80 }},
		"same ports":         {"rpcPort", func(d *NetworkDefinition) { d.RPCPort = d.P2PPort }},
		"no time":            {"genesisTimestamp", func(d *NetworkDefinition) { d.GenesisTimestamp = 0 }},
		"long message":       {"genesisMessage", func(d *NetworkDefinition) { d.GenesisMessage = strings.Repeat("a", 101) }},
		"no reward":          {"blockReward", func(d *NetworkDefinition) { d.BlockReward = 0 }},
		"too many coins":     {"blockReward", func(d *NetworkDefinition) { d.BlockReward *= 3 }},
		"overflow":           {"blockReward", func(d *NetworkDefinition) { d.BlockReward = 1 << 62 }},
		"launch overflow":    {"blockReward", func(d *NetworkDefinition) { d.LaunchBlocks, d.LaunchBlockReward = 1<<20, 1<<60 }},
		"growing reward":     {"yearlyReductionPermille", func(d *NetworkDefinition) { d.YearlyReductionPermille = 1001 }},
		"long launch":        {"launchBlocks", func(d *NetworkDefinition) { d.LaunchBlocks = 1 << 40 }},
		"half a launch":      {"launchBlockReward", func(d *NetworkDefinition) { d.LaunchBlocks = 5 }},
		"IP as DNS seed":     {"dnsSeeds", func(d *NetworkDefinition) { d.DNSSeeds = []string{"203.0.113.5"} }},
		"flag as seed node":  {"seedNodes", func(d *NetworkDefinition) { d.SeedNodes = []string{"--x"} }},
		"port 0":             {"seedNodes", func(d *NetworkDefinition) { d.SeedNodes = []string{"203.0.113.5:0"} }},
		"script as website":  {"website", func(d *NetworkDefinition) { d.Website = "javascript:alert(1)" }},
		"newline in website": {"website", func(d *NetworkDefinition) { d.Website = "https://a.b/\nc" }},
	} {
		definition := testDefinition()
		test.change(definition)
		problems := definition.Validate()
		if len(problems) == 0 || problems[0].Field != test.field {
			t.Errorf("%s: got the problems %v, want one of %s", name, problems, test.field)
		}
		if _, err := definition.Params(); err == nil {
			t.Errorf("%s: Params accepted it", name)
		}
	}
}

func TestNetworkDefinitionEmission(t *testing.T) {
	definition := testDefinition()
	definition.LaunchBlocks, definition.LaunchBlockReward = 100, 7*constants.SompiPerQuantumDAG
	if problems := definition.Validate(); len(problems) != 0 {
		t.Fatalf("problem: %s", problems[0])
	}

	// Independently: every year has 315,576,000 blocks and each reward is 4/5 of the last, rounded down.
	expected, reward := big.NewInt(700*constants.SompiPerQuantumDAG), big.NewInt(5*constants.SompiPerQuantumDAG)
	emission := definition.Emission(3)
	for year := range 100 {
		if year <= 3 && expected.Uint64() != emission.SupplyByYear[year] {
			t.Errorf("after %d years %d sompi exist, want %s", year, emission.SupplyByYear[year], expected)
		}
		expected.Add(expected, new(big.Int).Mul(reward, big.NewInt(315_576_000)))
		reward.Div(reward.Mul(reward, big.NewInt(4)), big.NewInt(5))
	}
	if expected.Uint64() != emission.Final || emission.Endless || emission.LaunchSupply != 700*constants.SompiPerQuantumDAG {
		t.Errorf("got %+v, want %s sompi in the end", emission, expected)
	}

	definition.BlockReward, definition.YearlyReductionPermille = constants.SompiPerQuantumDAG/4, 0
	if emission := definition.Emission(1); !emission.Endless {
		t.Errorf("a constant reward ends")
	}
}

func TestLoadNetworkDefinition(t *testing.T) {
	valid, err := json.Marshal(testDefinition())
	if err != nil {
		t.Fatalf("Marshal: %+v", err)
	}
	path := filepath.Join(t.TempDir(), NetworkDefinitionFilename)
	load := func(contents []byte) (*Params, error) {
		if err := os.WriteFile(path, contents, 0o600); err != nil {
			t.Fatalf("WriteFile: %+v", err)
		}
		return LoadNetworkDefinition(path)
	}
	params, err := load(valid)
	if err != nil || params.Name != testDefinition().NetworkName() {
		t.Fatalf("got %+v, %+v", params, err)
	}
	for name, contents := range map[string][]byte{
		"not JSON":        []byte("hello"),
		"cut off":         valid[:len(valid)-5],
		"unknown field":   bytes.Replace(valid, []byte(`{`), []byte(`{"blockTime":1,`), 1),
		"something after": append(bytes.Clone(valid), valid...),
		"invalid":         bytes.Replace(valid, []byte(`"moonshot"`), []byte(`"m"`), 1),
	} {
		if _, err := load(contents); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestValidateLaunch(t *testing.T) {
	definition := testDefinition()
	start := time.UnixMilli(definition.GenesisTimestamp)
	for _, test := range []struct {
		now   time.Time
		valid bool
	}{
		{start, true}, {start.Add(-24 * time.Hour), true}, {start.Add(2 * time.Hour), false}, {start.Add(-100 * 24 * time.Hour), false},
	} {
		if got := len(definition.ValidateLaunch(test.now)) == 0; got != test.valid {
			t.Errorf("a start %s away is valid: %t", start.Sub(test.now), got)
		}
	}
}
