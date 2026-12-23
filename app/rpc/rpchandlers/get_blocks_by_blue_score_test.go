package rpchandlers

import (
	"math/rand"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// TestBlocksByBlueScore builds a wide random DAG and requires every range of blue scores to have exactly the blocks
// that are in it, merged or not.
func TestBlocksByBlueScore(t *testing.T) {
	config := consensus.Config{Params: dagconfig.SimnetParams}
	config.SkipProofOfWork = true
	tc, teardown, err := consensus.NewFactory().NewTestConsensus(&config, "TestBlocksByBlueScore")
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardown(false)

	random := rand.New(rand.NewSource(1))
	blueScores := map[externalapi.DomainHash]uint64{*config.GenesisHash: 0}
	recent := []*externalapi.DomainHash{config.GenesisHash}
	highest := uint64(0)
	for range 150 {
		// Either everything the last tips have, or a block beside them
		parents, err := tc.Tips()
		if err != nil {
			t.Fatalf("Tips: %+v", err)
		}
		if random.Intn(3) > 0 {
			parents = []*externalapi.DomainHash{recent[len(recent)-1-random.Intn(min(len(recent), 6))]}
		}
		hash, _, err := tc.AddBlock(parents, nil, nil)
		if err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}
		recent = append(recent, hash)
		info, err := tc.GetBlockInfo(hash)
		if err != nil {
			t.Fatalf("GetBlockInfo: %+v", err)
		}
		blueScores[*hash] = info.BlueScore
		highest = max(highest, info.BlueScore)
	}

	for range 100 {
		from := uint64(random.Int63n(int64(highest) + 5))
		to := from + uint64(random.Intn(30))
		blocks, err := blocksByBlueScore(tc, from, to, config.MergeDepth)
		if err != nil {
			t.Fatalf("blocksByBlueScore: %+v", err)
		}
		want := 0
		for _, blueScore := range blueScores {
			if from <= blueScore && blueScore <= to {
				want++
			}
		}
		last := from
		for _, block := range blocks {
			if blueScores[*block.hash] != block.blueScore || block.blueScore < last || block.blueScore > to {
				t.Fatalf("from %d to %d: block %s has blue score %d after %d", from, to, block.hash, block.blueScore, last)
			}
			last = block.blueScore
		}
		if len(blocks) != want {
			t.Fatalf("from %d to %d: %d blocks, want %d", from, to, len(blocks), want)
		}
	}

	latest, err := latestBlocks(tc, 1000)
	if err != nil {
		t.Fatalf("latestBlocks: %+v", err)
	}
	if len(latest) != len(blueScores) || latest[0].blueScore != highest {
		t.Fatalf("%d latest blocks from blue score %d, want %d from %d", len(latest), latest[0].blueScore, len(blueScores), highest)
	}
	if latest, err = latestBlocks(tc, 7); err != nil || len(latest) != 7 {
		t.Fatalf("%d latest blocks, want 7: %+v", len(latest), err)
	}
}
