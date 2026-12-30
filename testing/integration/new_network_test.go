package integration

import (
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig/dagtest"
	"github.com/QuantumDAG/QDAG/v2/util"
)

// TestJoinNewNetwork pins that a node with default settings can join a network whose pruning point is
// still genesis. Mainnet, testnet and devnet refused every chain that starts at genesis, and a network that
// young has no headers proof to sync from instead, so nobody but the first miner could follow it.
func TestJoinNewNetwork(t *testing.T) {
	for name, params := range map[string]dagconfig.Params{
		"mainnet": dagtest.MainnetParams(),
		"testnet": dagconfig.TestnetParams,
		"devnet":  dagconfig.DevnetParams,
	} {
		t.Run(name, func(t *testing.T) {
			// The harness's mining addresses are simnet ones.
			params.Prefix = util.Bech32PrefixQuantumDAGSim
			params.AcceptUnroutable = true
			harnesses, teardown := setupHarnesses(t, []*harnessParams{
				{
					p2pAddress: p2pAddress1, rpcAddress: rpcAddress1,
					miningAddress: miningAddress1, miningAddressPrivateKey: miningAddress1PrivateKey,
					overrideDAGParams: &params,
				},
				{
					p2pAddress: p2pAddress2, rpcAddress: rpcAddress2,
					miningAddress: miningAddress2, miningAddressPrivateKey: miningAddress2PrivateKey,
					overrideDAGParams: &params, defaultSyncPolicy: true,
				},
			})
			defer teardown()
			firstMiner, newcomer := harnesses[0], harnesses[1]

			for range 10 {
				mineNextBlock(t, firstMiner)
			}
			connect(t, firstMiner, newcomer)

			for deadline := time.Now().Add(defaultTimeout); ; time.Sleep(200 * time.Millisecond) {
				// Each block gives the newcomer something to hear about.
				mineNextBlock(t, firstMiner)
				expected, err := firstMiner.rpcClient.GetSelectedTipHash()
				if err != nil {
					t.Fatalf("GetSelectedTipHash: %+v", err)
				}
				time.Sleep(200 * time.Millisecond)
				got, err := newcomer.rpcClient.GetSelectedTipHash()
				if err != nil {
					t.Fatalf("GetSelectedTipHash: %+v", err)
				}
				if got.SelectedTipHash == expected.SelectedTipHash {
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("the newcomer is at %s, the network at %s", got.SelectedTipHash, expected.SelectedTipHash)
				}
			}
		})
	}
}
