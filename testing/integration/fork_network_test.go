package integration

import (
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/pow"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/util"
)

func forkParams(t *testing.T, blockReward uint64, start time.Time) *dagconfig.Params {
	definition := dagconfig.NewNetworkDefinition()
	definition.Name, definition.ID, definition.Ticker, definition.AddressPrefix = "Moonshot", "moonshot", "MOON", "moon"
	definition.P2PPort, definition.RPCPort = 20001, 20000
	definition.GenesisTimestamp = start.UnixMilli()
	definition.BlockReward, definition.YearlyReductionPermille = blockReward, 500
	definition.LaunchBlocks, definition.LaunchBlockReward = 5, 7*constants.SompiPerQuantumDAG
	params, err := definition.Params()
	if err != nil {
		t.Fatalf("Params: %+v", err)
	}
	// The harness's mining addresses are simnet ones.
	params.Prefix = util.Bech32PrefixQuantumDAGSim
	params.AcceptUnroutable = true
	return params
}

// TestForkNetwork runs a network made from a definition: a second node with default settings follows it, the
// blocks pay what the definition says, and a node of a fork that differs only in its reward stays out.
func TestForkNetwork(t *testing.T) {
	const blockReward = 3 * constants.SompiPerQuantumDAG
	start := time.Now().Add(-time.Minute)
	params := forkParams(t, blockReward, start)
	otherParams := forkParams(t, blockReward+1, start)
	harnesses, teardown := setupHarnesses(t, []*harnessParams{
		{
			p2pAddress: p2pAddress1, rpcAddress: rpcAddress1,
			miningAddress: miningAddress1, miningAddressPrivateKey: miningAddress1PrivateKey,
			overrideDAGParams: params, utxoIndex: true,
		},
		{
			p2pAddress: p2pAddress2, rpcAddress: rpcAddress2,
			miningAddress: miningAddress2, miningAddressPrivateKey: miningAddress2PrivateKey,
			overrideDAGParams: params, defaultSyncPolicy: true,
		},
		{
			p2pAddress: p2pAddress3, rpcAddress: rpcAddress3,
			miningAddress: miningAddress3, miningAddressPrivateKey: miningAddress3PrivateKey,
			overrideDAGParams: otherParams,
		},
	})
	defer teardown()
	founder, newcomer, stranger := harnesses[0], harnesses[1], harnesses[2]

	const blocks = 20
	for range blocks {
		mineNextBlock(t, founder)
	}
	connect(t, founder, newcomer)
	expected, err := founder.rpcClient.GetSelectedTipHash()
	if err != nil {
		t.Fatalf("GetSelectedTipHash: %+v", err)
	}
	for deadline := time.Now().Add(defaultTimeout); ; time.Sleep(100 * time.Millisecond) {
		got, err := newcomer.rpcClient.GetSelectedTipHash()
		if err != nil {
			t.Fatalf("GetSelectedTipHash: %+v", err)
		}
		if got.SelectedTipHash == expected.SelectedTipHash {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the newcomer is at %s, the network at %s", got.SelectedTipHash, expected.SelectedTipHash)
		}
	}

	waitForUTXOIndex(t, founder)
	utxos, err := founder.rpcClient.GetUTXOsByAddresses([]string{miningAddress1}, 0)
	if err != nil {
		t.Fatalf("GetUTXOsByAddresses: %+v", err)
	}
	amounts := make(map[uint64]int)
	for _, entry := range utxos.Entries {
		amounts[entry.UTXOEntry.Amount]++
	}
	// Each block pays its parent's reward. The DAA score of block n is n here, so blocks 1 to 4 are launch blocks.
	if amounts[7*constants.SompiPerQuantumDAG] != 4 || amounts[blockReward] != blocks-1-4 || len(amounts) != 2 {
		t.Errorf("the coins mined are %v", amounts)
	}

	if err := stranger.rpcClient.AddPeer(founder.p2pAddress, false); err != nil {
		t.Fatalf("AddPeer: %+v", err)
	}
	time.Sleep(2 * time.Second)
	peers, err := stranger.rpcClient.GetConnectedPeerInfo()
	if err != nil {
		t.Fatalf("GetConnectedPeerInfo: %+v", err)
	}
	if len(peers.Infos) != 0 {
		t.Errorf("a node with other rules connected")
	}
}

// TestForkLaunchTime pins that a node of a network that starts later runs, and refuses blocks until the start.
func TestForkLaunchTime(t *testing.T) {
	// A block may be ahead of the clock by the timestamp tolerance, so mining works that much earlier.
	tolerance := time.Duration(dagconfig.MainnetParams.TimestampDeviationTolerance) * dagconfig.MainnetParams.TargetTimePerBlock
	params := forkParams(t, constants.SompiPerQuantumDAG, time.Now().Add(tolerance+5*time.Second))
	harness, teardown := setupHarness(t, &harnessParams{
		p2pAddress: p2pAddress1, rpcAddress: rpcAddress1,
		miningAddress: miningAddress1, miningAddressPrivateKey: miningAddress1PrivateKey,
		overrideDAGParams: params,
	})
	defer teardown()

	submit := func() error {
		template, err := harness.rpcClient.GetBlockTemplate(miningAddress1, "")
		if err != nil {
			t.Fatalf("GetBlockTemplate: %+v", err)
		}
		block, err := appmessage.RPCBlockToDomainBlock(template.Block, "")
		if err != nil {
			t.Fatalf("RPCBlockToDomainBlock: %+v", err)
		}
		// The harness skips proof of work, but the request carries a hash.
		_, powHash := pow.NewState(block.Header.ToMutable()).CalculateProofOfWorkValue()
		_, err = harness.rpcClient.SubmitBlockAlsoIfNonDAA(block, powHash.String())
		return err
	}
	if err := submit(); err == nil {
		t.Fatalf("a block was accepted before the start")
	}
	time.Sleep(6 * time.Second)
	if err := submit(); err != nil {
		t.Fatalf("a block was refused after the start: %+v", err)
	}
}
