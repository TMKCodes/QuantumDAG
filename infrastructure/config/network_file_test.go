package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/jessevdk/go-flags"
)

const testNetworkFile = `{"formatVersion": 1, "name": "Config Test", "id": "configtest", "ticker": "CFG",
	"addressPrefix": "configtest", "p2pPort": 20001, "rpcPort": 20000, "genesisTimestamp": 1800000000000,
	"genesisMessage": "Hello", "blockReward": 100000000, "yearlyReductionPermille": 200}`

func resolveNetwork(networkFlags *NetworkFlags) error {
	return networkFlags.ResolveNetwork(flags.NewParser(networkFlags, flags.None))
}

func TestNetworkFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.json")
	if err := os.WriteFile(path, []byte(testNetworkFile), 0600); err != nil {
		t.Fatal(err)
	}

	networkFlags := &NetworkFlags{NetworkFile: path}
	if err := resolveNetwork(networkFlags); err != nil {
		t.Fatalf("ResolveNetwork: %+v", err)
	}
	if name := networkFlags.NetParams().Name; !strings.HasPrefix(name, "configtest-") {
		t.Errorf("the network file selected %s", name)
	}

	if err := resolveNetwork(&NetworkFlags{NetworkFile: path, Testnet: true}); err == nil {
		t.Errorf("a network file was accepted together with --testnet")
	}
	// Falling back to mainnet would put a fork's user on QuantumDAG.
	if err := resolveNetwork(&NetworkFlags{NetworkFile: path + ".missing"}); err == nil {
		t.Errorf("a missing network file was accepted")
	}
}

func TestNetworkFileNextToExecutable(t *testing.T) {
	networkFlags := &NetworkFlags{}
	if err := resolveNetwork(networkFlags); err != nil {
		t.Fatalf("ResolveNetwork: %+v", err)
	}
	if networkFlags.NetParams() != &dagconfig.MainnetParams {
		t.Fatalf("got %s without a network file, want mainnet", networkFlags.NetParams().Name)
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The test binary lives in a temporary directory of its own.
	path := filepath.Join(filepath.Dir(executable), dagconfig.NetworkDefinitionFilename)
	if err := os.WriteFile(path, []byte(testNetworkFile), 0600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	if err := resolveNetwork(networkFlags); err != nil {
		t.Fatalf("ResolveNetwork: %+v", err)
	}
	if name := networkFlags.NetParams().Name; !strings.HasPrefix(name, "configtest-") {
		t.Errorf("the file next to the program was ignored: got %s", name)
	}
}
