package main

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/pow"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// TestRebuildsShippedGenesisBlocks pins that the tool builds genesis exactly as dagconfig does: fed a
// shipped genesis block's payload extra data, timestamp, bits and nonce, it reproduces that block's hash.
func TestRebuildsShippedGenesisBlocks(t *testing.T) {
	for _, params := range []*dagconfig.Params{&dagconfig.MainnetParams, &dagconfig.TestnetParams, &dagconfig.SimnetParams, &dagconfig.DevnetParams} {
		shipped := params.GenesisBlock
		payload := shipped.Transactions[0].Payload
		spec := &genesisSpec{
			ExtraData:    payload[20:],
			TimeInMillis: shipped.Header.TimeInMilliseconds(),
			Bits:         shipped.Header.Bits(),
			Subsidy:      100_000_000,
		}
		if got := genesisPayload(spec.Subsidy, spec.ExtraData); string(got) != string(payload) {
			t.Fatalf("%s: payload %x, want %x", params.Name, got, payload)
		}
		block := buildGenesis(spec, shipped.Header.Nonce())
		if hash := consensushashing.BlockHash(block); !hash.Equal(params.GenesisHash) {
			t.Errorf("%s: built genesis hash %s, want %s", params.Name, hash, params.GenesisHash)
		}
	}
}

func TestMineAndFormat(t *testing.T) {
	spec := &genesisSpec{
		ExtraData:     []byte("genesisminer test"),
		ExtraDataText: "genesisminer test",
		TimeInMillis:  1_700_000_000_000,
		Bits:          0x207fffff, // about half of all values meet it
		Subsidy:       100_000_000,
		VarPrefix:     "testnet",
	}
	var hashes atomic.Uint64
	result, err := mine(context.Background(), buildGenesis(spec, 0).Header, 0, 4, &hashes)
	if err != nil {
		t.Fatal(err)
	}
	block := buildGenesis(spec, result.Nonce)
	if valid, _ := pow.NewState(block.Header.ToMutable()).CheckProofOfWork(block, true); !valid {
		t.Fatalf("mined nonce %d does not verify", result.Nonce)
	}

	code := formatGo(spec, block)
	for _, want := range []string{
		"var testnetGenesisTxPayload = []byte{",
		"var testnetGenesisBlock = externalapi.DomainBlock{",
		"// genesisminer test",
		"// testnetGenesisHash is " + consensushashing.BlockHash(block).String(),
		"0x207fffff,",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("generated code lacks %q:\n%s", want, code)
		}
	}
}

func TestMineStopsOnCancel(t *testing.T) {
	spec := &genesisSpec{ExtraData: []byte("x"), Bits: 0x03000001} // a target of 1: unreachable
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var hashes atomic.Uint64
	if _, err := mine(ctx, buildGenesis(spec, 0).Header, 0, 2, &hashes); err != context.Canceled {
		t.Fatalf("mine returned %v, want context.Canceled", err)
	}
}
