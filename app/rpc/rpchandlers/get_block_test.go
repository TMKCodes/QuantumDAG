package rpchandlers_test

import (
	"testing"

	"github.com/QuantumDAG/QDAG/app/appmessage"
	"github.com/QuantumDAG/QDAG/app/rpc/rpccontext"
	"github.com/QuantumDAG/QDAG/app/rpc/rpchandlers"
	"github.com/QuantumDAG/QDAG/domain/consensus"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/infrastructure/config"
)

// TestGetBlockOnUnsyncedNode checks that a node that holds only genesis, as every node does at the launch of a
// network, answers GetBlock with the block or with an error. An answer with neither made the RPC client wait for
// its full timeout.
func TestGetBlockOnUnsyncedNode(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "TestGetBlockOnUnsyncedNode")
		if err != nil {
			t.Fatalf("NewTestConsensus: %+v", err)
		}
		defer teardown(false)

		isNearlySynced, err := tc.IsNearlySynced()
		if err != nil {
			t.Fatalf("IsNearlySynced: %+v", err)
		}
		if isNearlySynced {
			t.Fatalf("a node with only genesis counts as synced, so this tests nothing")
		}

		cfg := &config.Config{Flags: &config.Flags{}}
		cfg.ActiveNetParams = &consensusConfig.Params
		context := &rpccontext.Context{Config: cfg, Domain: fakeDomain{tc}}
		getBlock := func(hash string) *appmessage.GetBlockResponseMessage {
			response, err := rpchandlers.HandleGetBlock(context, nil, appmessage.NewGetBlockRequestMessage(hash, true))
			if err != nil {
				t.Fatalf("HandleGetBlock: %+v", err)
			}
			return response.(*appmessage.GetBlockResponseMessage)
		}

		genesisHash := consensusConfig.GenesisHash.String()
		response := getBlock(genesisHash)
		if response.Error != nil {
			t.Fatalf("GetBlock of genesis: %s", response.Error.Message)
		}
		if response.Block == nil || response.Block.VerboseData == nil || response.Block.VerboseData.Hash != genesisHash {
			t.Fatalf("GetBlock of genesis returned %+v", response.Block)
		}

		unknownHash := "00000000000000000000000000000000000000000000000000000000000000ff"
		if response := getBlock(unknownHash); response.Error == nil || response.Block != nil {
			t.Fatalf("GetBlock of an unknown block returned block %v and error %v", response.Block, response.Error)
		}
	})
}
