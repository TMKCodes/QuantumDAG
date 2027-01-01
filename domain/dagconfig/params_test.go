// Copyright (c) 2016 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package dagconfig

import (
	"math"
	"net"
	"reflect"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/domain/consensus/model/externalapi"
)

func TestNewHashFromStr(t *testing.T) {
	tests := []struct {
		hexStr        string
		expectedHash  *externalapi.DomainHash
		expectedPanic bool
	}{
		{"banana", nil, true},
		{
			"0000000000000000000000000000000000000000000000000000000000000000",
			externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}),
			false,
		},
		{
			"0101010101010101010101010101010101010101010101010101010101010101",
			externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}),
			false,
		},
	}

	for _, test := range tests {
		func() {
			defer func() {
				err := recover()
				if (err != nil) != test.expectedPanic {
					t.Errorf("%s: Expected panic: %t for invalid hash, got %t", test.hexStr, test.expectedPanic, err != nil)
				}
			}()

			result := newHashFromStr(test.hexStr)

			if !result.Equal(test.expectedHash) {
				t.Errorf("%s: Expected hash: %s, but got %s", test.hexStr, test.expectedHash, result)
			}
		}()
	}
}

// newHashFromStr converts the passed big-endian hex string into a externalapi.DomainHash.
// It only differs from the one available in hashes package in that it panics on an error
// since it will only be called from tests.
func newHashFromStr(hexStr string) *externalapi.DomainHash {
	hash, err := externalapi.NewDomainHashFromString(hexStr)
	if err != nil {
		panic(err)
	}
	return hash
}

// TestMustRegisterPanic ensures the mustRegister function panics when used to
// register an invalid network.
func TestMustRegisterPanic(t *testing.T) {
	t.Parallel()

	// Setup a defer to catch the expected panic to ensure it actually
	// paniced.
	defer func() {
		if err := recover(); err == nil {
			t.Error("mustRegister did not panic as expected")
		}
	}()

	// Intentionally try to register duplicate params to force a panic.
	mustRegister(&MainnetParams)
}

// TestSkipProofOfWork ensures all of the hard coded network params don't set SkipProofOfWork as true.
func TestSkipProofOfWork(t *testing.T) {
	allParams := []Params{
		MainnetParams,
		TestnetParams,
		SimnetParams,
		DevnetParams,
	}

	for _, params := range allParams {
		if params.SkipProofOfWork {
			t.Errorf("SkipProofOfWork is enabled for %s. This option should be "+
				"used only for tests.", params.Name)
		}
	}
}

// calculateK estimates the k value for GHOSTDAG based on blocks per second (bps).
// It uses a heuristic that scales k with bps, adjusts for network latency, and ensures
// security against a target hashrate attack (e.g., 47.5%).
// Parameters:
// - bps: Blocks per second (e.g., 1, 5, 10).
// - latencyMs: Network latency in milliseconds (e.g., 500 ms).
// - attackerHashrate: Attacker's hashrate fraction (e.g., 0.475 for 47.5%).
// - errorProb: Error probability for security (e.g., 0.01 for 99% confidence).
// Returns: Estimated k value (rounded up to the nearest integer).
func calculateK(bps float64, latencyMs float64, attackerHashrate float64, errorProb float64) int {
	// Base k value at 1 bps (Kaspa's current setting).
	const baseK = 18
	const baseBps = 1.0

	// Step 1: Security threshold based on GHOSTDAG whitepaper formula.
	// k >= ln(1/epsilon) / ln((1-p)/p), where p is attacker's hashrate fraction.
	securityK := math.Log(1/errorProb) / math.Log((1-attackerHashrate)/attackerHashrate)

	// Step 2: Scale k based on block rate to accommodate more parallel blocks.
	// Rough scaling: k_new = baseK * (bps / baseBps).
	bpsScaling := baseK * (bps / baseBps)

	// Step 3: Adjust for network latency.
	// Blocks in latency window = bps * (latencyMs / 1000).
	latencyBlocks := bps * (latencyMs / 1000)
	// k should be ~15x the number of blocks in the latency window to ensure honest blocks form a k-cluster.
	latencyK := latencyBlocks * 15

	// Step 4: Take the maximum of securityK, bpsScaling, and latencyK to ensure all constraints are met.
	estimatedK := math.Max(securityK, math.Max(bpsScaling, latencyK))

	// Step 5: Round up to the nearest integer and add a safety margin (e.g., 10%).
	return int(math.Ceil(estimatedK * 1.1))
}

// TestCalculateK tests the calculateK function for various bps values.
// It verifies that k values are within expected ranges based\left
func TestCalculateK(t *testing.T) {
	tests := []struct {
		name             string
		bps              float64
		latencyMs        float64
		attackerHashrate float64
		errorProb        float64
		expectedMinK     int
		expectedMaxK     int
	}{
		{
			name:             "1 bps (current Kaspa setting)",
			bps:              1.0,
			latencyMs:        500.0,
			attackerHashrate: 0.475,
			errorProb:        0.01,
			expectedMinK:     45,
			expectedMaxK:     55,
		},
		{
			name:             "5 bps",
			bps:              5.0,
			latencyMs:        500.0,
			attackerHashrate: 0.475,
			errorProb:        0.01,
			expectedMinK:     90,
			expectedMaxK:     110,
		},
		{
			name:             "10 bps",
			bps:              10.0,
			latencyMs:        500.0,
			attackerHashrate: 0.475,
			errorProb:        0.01,
			expectedMinK:     180,
			expectedMaxK:     220,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k := calculateK(tt.bps, tt.latencyMs, tt.attackerHashrate, tt.errorProb)
			if k < tt.expectedMinK || k > tt.expectedMaxK {
				t.Errorf("calculateK(bps=%.1f, latencyMs=%.1f, attackerHashrate=%.3f, errorProb=%.3f) = %d; expected between %d and %d",
					tt.bps, tt.latencyMs, tt.attackerHashrate, tt.errorProb, k, tt.expectedMinK, tt.expectedMaxK)
			}
		})
	}
}

// TestTenBPSDepths pins mainnet's 10 BPS parameters: finality is a fixed hour of blocks, and the
// pruning depth follows from it, K and the merge set size limit.
func TestTenBPSDepths(t *testing.T) {
	params := &MainnetParams
	if params.TargetTimePerBlock != 100*time.Millisecond {
		t.Fatalf("TargetTimePerBlock = %s, want 100ms", params.TargetTimePerBlock)
	}
	if got, want := params.FinalityDepth(), uint64(60*60*10); got != want {
		t.Fatalf("FinalityDepth = %d, want %d", got, want)
	}
	k := uint64(params.K)
	want := 2*params.FinalityDepth()*params.PruningMultiplier + 4*params.MergeSetSizeLimit*k + 2*k + 2
	if got := params.PruningDepth(); got != want {
		t.Fatalf("PruningDepth = %d, want %d", got, want)
	}
	if got := params.PruningDepth(); got != 97682 {
		t.Fatalf("PruningDepth = %d, want 97682", got)
	}
}

// TestTestnetStartsLikeMainnet checks that testnet has mainnet's rules, emission and starting difficulty, so that its
// start is a rehearsal of mainnet's launch.
func TestTestnetStartsLikeMainnet(t *testing.T) {
	if got, want := TestnetParams.GenesisBlock.Header.Bits(), MainnetParams.GenesisBlock.Header.Bits(); got != want {
		t.Errorf("testnet starts at difficulty bits %#x, mainnet at %#x", got, want)
	}

	params := TestnetParams
	params.Name, params.Net, params.Prefix = MainnetParams.Name, MainnetParams.Net, MainnetParams.Prefix
	params.DefaultPort, params.RPCPort, params.SeedNodes = MainnetParams.DefaultPort, MainnetParams.RPCPort, MainnetParams.SeedNodes
	params.GenesisBlock, params.GenesisHash = MainnetParams.GenesisBlock, MainnetParams.GenesisHash
	// Testnet stops at a wrong UTXO commitment, so that it is noticed.
	params.HaltOnUTXOCommitmentMismatch = MainnetParams.HaltOnUTXOCommitmentMismatch
	got, want := reflect.ValueOf(params), reflect.ValueOf(MainnetParams)
	for i := range got.NumField() {
		if !reflect.DeepEqual(got.Field(i).Interface(), want.Field(i).Interface()) {
			t.Errorf("%s is %v on testnet and %v on mainnet", got.Type().Field(i).Name, got.Field(i), want.Field(i))
		}
	}
}

// TestSeedNodes checks that the seed nodes of the built-in networks have a port, without which the node skips them,
// and that the public networks have one: a new node has no other way to find them.
func TestSeedNodes(t *testing.T) {
	for _, params := range []Params{MainnetParams, TestnetParams} {
		if len(params.SeedNodes) == 0 {
			t.Errorf("%s has no seed nodes", params.Name)
		}
		for _, seedNode := range params.SeedNodes {
			host, port, err := net.SplitHostPort(seedNode)
			if err != nil || host == "" || port != params.DefaultPort {
				t.Errorf("%s: seed node %q is not host:%s", params.Name, seedNode, params.DefaultPort)
			}
		}
	}
}
