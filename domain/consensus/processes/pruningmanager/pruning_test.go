package pruningmanager_test

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database"
	"github.com/QuantumDAG/QDAG/v2/internal/ci"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
)

type jsonBlock struct {
	ID      string   `json:"ID"`
	Parents []string `json:"Parents"`
}

type testJSON struct {
	MergeSetSizeLimit uint64       `json:"mergeSetSizeLimit"`
	FinalityDepth     uint64       `json:"finalityDepth"`
	Blocks            []*jsonBlock `json:"blocks"`
}

func TestPruning(t *testing.T) {
	ci.SkipLongTest(t, "Skipping IBD test (Takes way too long to execute in CI)")
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		// Improve the performance of the test a little
		consensusConfig.DisableDifficultyAdjustment = true
		// The test data and the expected pruning points were made with K=18. K enters the pruning depth
		// (4*MergeSetSizeLimit*K + 2*K + ...), and at the 10 BPS networks' K the DAG file's depth
		// exceeds its 2,026 blocks: the pruning point would stay at genesis and nothing would be pruned.
		consensusConfig.K = 18
		// The test block builder derives the header version from DAA score vs POWScores.
		// With POWScores=max, all blocks produced here are version 1; keep the forced version
		// consistent so coinbase subsidy rules match the built headers.
		err := filepath.Walk("./testdata", func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}

			jsonFile, err := os.Open(path)
			if err != nil {
				t.Fatalf("TestPruning : failed opening json file %s: %s", path, err)
			}
			defer jsonFile.Close()

			test := &testJSON{}
			decoder := json.NewDecoder(jsonFile)
			decoder.DisallowUnknownFields()
			err = decoder.Decode(&test)
			if err != nil {
				t.Fatalf("TestPruning: failed decoding json: %v", err)
			}

			targetTimePerBlock := consensusConfig.TargetTimePerBlock
			if targetTimePerBlock <= 0 {
				t.Fatalf("TestPruning: invalid target time per block %s", targetTimePerBlock)
			}
			if test.FinalityDepth > math.MaxInt64 {
				t.Fatalf("TestPruning: finality depth %d exceeds int64", test.FinalityDepth)
			}
			finalityDepth, err := strconv.ParseInt(strconv.FormatUint(test.FinalityDepth, 10), 10, 64)
			if err != nil {
				t.Fatalf("TestPruning: failed converting finality depth %d: %v", test.FinalityDepth, err)
			}
			maxFinalityDepth := math.MaxInt64 / int64(targetTimePerBlock)
			if finalityDepth > maxFinalityDepth {
				t.Fatalf("TestPruning: finality depth %d overflows duration", test.FinalityDepth)
			}
			consensusConfig.FinalityDuration = time.Duration(finalityDepth) * targetTimePerBlock
			consensusConfig.MergeSetSizeLimit = test.MergeSetSizeLimit
			consensusConfig.DifficultyAdjustmentWindowSize = 400

			factory := consensus.NewFactory()
			factory.SetTestLevelDBCacheSize(128)
			tc, teardown, err := factory.NewTestConsensus(consensusConfig, "TestPruning")
			if err != nil {
				t.Fatalf("Error setting up consensus: %+v", err)
			}
			defer teardown(false)

			blockIDToHash := map[string]*externalapi.DomainHash{
				"0": consensusConfig.GenesisHash,
			}

			blockHashToID := map[externalapi.DomainHash]string{
				*consensusConfig.GenesisHash: "0",
			}

			stagingArea := model.NewStagingArea()

			// Recorded as the blocks are added, because pruning deletes them from the stores.
			daaScores := map[externalapi.DomainHash]uint64{*consensusConfig.GenesisHash: 0}
			selectedParents := map[externalapi.DomainHash]*externalapi.DomainHash{}

			previousPruningPoint, previousCandidate := consensusConfig.GenesisHash, consensusConfig.GenesisHash
			for _, dagBlock := range test.Blocks {
				if dagBlock.ID == "0" {
					continue
				}
				parentHashes := make([]*externalapi.DomainHash, 0, len(dagBlock.Parents))
				for _, parentID := range dagBlock.Parents {
					parentHash, ok := blockIDToHash[parentID]
					if !ok {
						t.Fatalf("No hash was found for block with ID %s", parentID)
					}
					parentHashes = append(parentHashes, parentHash)
				}

				blockHash, _, err := tc.AddBlock(parentHashes, nil, nil)
				if err != nil {
					t.Fatalf("AddBlock: %+v", err)
				}

				blockIDToHash[dagBlock.ID] = blockHash
				blockHashToID[*blockHash] = dagBlock.ID

				pruningPointCandidate, err := tc.PruningStore().PruningPointCandidate(tc.DatabaseContext(), stagingArea)
				if database.IsNotFoundError(err) {
					pruningPointCandidate = consensusConfig.GenesisHash
				} else if err != nil {
					return err
				}

				daaScores[*blockHash], err = tc.DAABlocksStore().DAAScore(tc.DatabaseContext(), stagingArea, blockHash)
				if err != nil {
					t.Fatalf("DAAScore: %+v", err)
				}
				ghostdagData, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), stagingArea, blockHash, false)
				if err != nil {
					t.Fatalf("GHOSTDAGDataStore.Get: %+v", err)
				}
				selectedParents[*blockHash] = ghostdagData.SelectedParent()

				currentPruningPoint, err := tc.PruningPoint()
				if err != nil {
					t.Fatalf("PruningPoint: %+v", err)
				}
				checkPruningPointStep(t, tc, "pruning point", dagBlock.ID, previousPruningPoint, currentPruningPoint)
				checkPruningPointStep(t, tc, "pruning point candidate", dagBlock.ID, previousCandidate, pruningPointCandidate)
				previousPruningPoint, previousCandidate = currentPruningPoint, pruningPointCandidate
			}

			pruningPoint, err := tc.PruningPoint()
			if err != nil {
				t.Fatalf("PruningPoint: %+v", err)
			}

			virtualGHOSTDAGData, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), stagingArea, model.VirtualBlockHash, false)
			if err != nil {
				t.Fatalf("GHOSTDAGDataStore.Get of virtual: %+v", err)
			}
			expectedPruningPoint := pruningPointOfChain(virtualGHOSTDAGData.SelectedParent(), daaScores, selectedParents,
				consensusConfig.PruningDepth(), consensusConfig.FinalityDepth())
			if expectedPruningPoint.Equal(consensusConfig.GenesisHash) {
				t.Fatalf("%s: the pruning point never moves, so this test checks nothing", info.Name())
			}
			if !expectedPruningPoint.Equal(pruningPoint) {
				t.Fatalf("%s: Expected pruning point to be %s but got %s", info.Name(),
					blockHashToID[*expectedPruningPoint], blockHashToID[*pruningPoint])
			}
			// A chain has no ties for block hashes to break, so its pruning point can be pinned.
			const chainPruningPointID = "1582"
			if info.Name() == "chain-for-test-pruning.json" && blockHashToID[*pruningPoint] != chainPruningPointID {
				t.Fatalf("%s: Expected pruning point to be %s but got %s", info.Name(),
					chainPruningPointID, blockHashToID[*pruningPoint])
			}

			// We expect blocks that are within the difficulty adjustment window size of
			// the pruning point and its anticone to not get pruned
			unprunedBlockHashesBelowPruningPoint := make(map[externalapi.DomainHash]struct{})
			pruningPointAndItsAnticone, err := tc.PruningPointAndItsAnticone()
			if err != nil {
				t.Fatalf("pruningPointAndItsAnticone: %+v", err)
			}
			for _, blockHash := range pruningPointAndItsAnticone {
				unprunedBlockHashesBelowPruningPoint[*blockHash] = struct{}{}
				blockWindow, err := tc.DAGTraversalManager().BlockWindow(stagingArea, blockHash, consensusConfig.DifficultyAdjustmentWindowSize)
				if err != nil {
					t.Fatalf("BlockWindow: %+v", err)
				}
				for _, windowBlockHash := range blockWindow {
					unprunedBlockHashesBelowPruningPoint[*windowBlockHash] = struct{}{}
				}
			}

			for _, jsonBlock := range test.Blocks {
				id := jsonBlock.ID
				blockHash := blockIDToHash[id]

				isPruningPointAncestorOfBlock, err := tc.DAGTopologyManager().IsAncestorOf(stagingArea, pruningPoint, blockHash)
				if err != nil {
					t.Fatalf("IsAncestorOf: %+v", err)
				}

				expectsBlock := true
				if !isPruningPointAncestorOfBlock {
					isBlockAncestorOfPruningPoint, err := tc.DAGTopologyManager().IsAncestorOf(stagingArea, blockHash, pruningPoint)
					if err != nil {
						t.Fatalf("IsAncestorOf: %+v", err)
					}

					if isBlockAncestorOfPruningPoint {
						if _, ok := unprunedBlockHashesBelowPruningPoint[*blockHash]; !ok {
							expectsBlock = false
						}
					} else {
						virtualInfo, err := tc.GetVirtualInfo()
						if err != nil {
							t.Fatalf("GetVirtualInfo: %+v", err)
						}

						isInPastOfVirtual := false
						for _, virtualParent := range virtualInfo.ParentHashes {
							isAncestorOfVirtualParent, err := tc.DAGTopologyManager().IsAncestorOf(
								stagingArea, blockHash, virtualParent)
							if err != nil {
								t.Fatalf("IsAncestorOf: %+v", err)
							}

							if isAncestorOfVirtualParent {
								isInPastOfVirtual = true
								break
							}
						}

						if !isInPastOfVirtual {
							if _, ok := unprunedBlockHashesBelowPruningPoint[*blockHash]; !ok {
								expectsBlock = false
							}
						}
					}

				}

				hasBlock, err := tc.BlockStore().HasBlock(tc.DatabaseContext(), stagingArea, blockHash)
				if err != nil {
					t.Fatalf("HasBlock: %+v", err)
				}

				if expectsBlock != hasBlock {
					t.Fatalf("expected hasBlock to be %t for block %s but got %t", expectsBlock, id, hasBlock)
				}
			}

			return nil
		})
		if err != nil {
			t.Fatalf("Walk: %+v", err)
		}
	})
}

// checkPruningPointStep checks a pruning point, or a candidate for one, after a block was added. It has to be on the
// selected chain, and deep enough when it is chosen. One that was chosen earlier is kept when virtual moves to a tip
// that has seen fewer blocks, and is then less deep for a while, which IsValidPruningPoint rightly refuses.
func checkPruningPointStep(t *testing.T, tc testapi.TestConsensus, name, addedBlockID string,
	previous, current *externalapi.DomainHash,
) {
	t.Helper()

	stagingArea := model.NewStagingArea()
	headersSelectedTip, err := tc.HeaderTipsStore().HeadersSelectedTip(tc.DatabaseContext(), stagingArea)
	if err != nil {
		t.Fatalf("HeadersSelectedTip: %+v", err)
	}
	isInSelectedChain, err := tc.DAGTopologyManager().IsInSelectedParentChainOf(stagingArea, current, headersSelectedTip)
	if err != nil {
		t.Fatalf("IsInSelectedParentChainOf: %+v", err)
	}
	if !isInSelectedChain {
		t.Fatalf("after block %s the %s is not on the selected chain", addedBlockID, name)
	}

	if current.Equal(previous) {
		return
	}
	isValid, err := tc.IsValidPruningPoint(current)
	if err != nil {
		t.Fatalf("IsValidPruningPoint: %+v", err)
	}
	if !isValid {
		t.Fatalf("after block %s the new %s is not a valid pruning point", addedBlockID, name)
	}
}

// pruningPointOfChain returns the pruning point that the selected chain of tip implies: from genesis up to the
// pruning depth below the tip, the pruning point moves to the first block of every new finality interval. Which
// blocks are on the chain can depend on block hashes, which change with the genesis and the coinbase rules, so the
// expected pruning point of a DAG with ties is calculated instead of pinned.
func pruningPointOfChain(tip *externalapi.DomainHash, daaScores map[externalapi.DomainHash]uint64,
	selectedParents map[externalapi.DomainHash]*externalapi.DomainHash, pruningDepth, finalityDepth uint64,
) *externalapi.DomainHash {
	var chain []*externalapi.DomainHash
	for block := tip; block != nil; block = selectedParents[*block] {
		chain = append(chain, block)
	}
	slices.Reverse(chain)

	pruningPoint := chain[0]
	for _, block := range chain {
		if daaScores[*block]+pruningDepth > daaScores[*tip] {
			break
		}
		if daaScores[*block]/finalityDepth > daaScores[*pruningPoint]/finalityDepth {
			pruningPoint = block
		}
	}
	return pruningPoint
}
