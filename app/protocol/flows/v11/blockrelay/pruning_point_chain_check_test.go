package blockrelay

import (
	"fmt"
	"math"
	"math/rand"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/app/protocol/protocolerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/pkg/errors"
)

// buildPruningDAG mines rounds of up to width parallel blocks on random subsets of the tips until the
// pruning point has moved for 40 rounds.
func buildPruningDAG(t *testing.T, tc testapi.TestConsensus, genesis *externalapi.DomainHash, seed int64, width int) {
	rng := rand.New(rand.NewSource(seed))
	movedRounds := 0
	for round := 0; movedRounds < 40; round++ {
		if round > 3000 {
			t.Fatalf("seed %d: the pruning point never moved", seed)
		}
		tips, err := tc.Tips()
		if err != nil {
			t.Fatalf("Tips: %+v", err)
		}
		blocks := 1 + rng.Intn(width)
		for i := 0; i < blocks; i++ {
			perm := rng.Perm(len(tips))
			parents := make([]*externalapi.DomainHash, 0, width)
			for _, index := range perm[:1+rng.Intn(min(width, len(tips)))] {
				parents = append(parents, tips[index])
			}
			block, _, err := tc.BuildBlockWithParents(parents, nil, nil)
			if err != nil {
				t.Fatalf("BuildBlockWithParents: %+v", err)
			}
			err = tc.ValidateAndInsertBlock(block, true, true)
			// A random subset of the tips is not a valid parent set when its merge set, measured from the
			// parent DAGKnight selects, is over the limit. A miner's template never is; skip such a block.
			if errors.Is(err, ruleerrors.ErrViolatingMergeLimit) {
				continue
			}
			if err != nil {
				t.Fatalf("ValidateAndInsertBlock: %+v", err)
			}
		}
		err = tc.ResolveVirtual(nil)
		if err != nil {
			t.Fatalf("ResolveVirtual: %+v", err)
		}
		pruningPoint, err := tc.PruningPoint()
		if err != nil {
			t.Fatalf("PruningPoint: %+v", err)
		}
		if !pruningPoint.Equal(genesis) {
			movedRounds++
		}
	}
}

func blockWithTrustedDataFrom(t *testing.T, syncer testapi.TestConsensus, blockHash *externalapi.DomainHash) *externalapi.BlockWithTrustedData {
	block, _, err := syncer.GetBlock(blockHash)
	if err != nil {
		t.Fatalf("GetBlock: %+v", err)
	}
	daaWindowHashes, err := syncer.BlockDAAWindowHashes(blockHash)
	if err != nil {
		t.Fatalf("BlockDAAWindowHashes: %+v", err)
	}
	ghostdagDataHashes, err := syncer.TrustedBlockAssociatedGHOSTDAGDataBlockHashes(blockHash)
	if err != nil {
		t.Fatalf("TrustedBlockAssociatedGHOSTDAGDataBlockHashes: %+v", err)
	}
	result := &externalapi.BlockWithTrustedData{Block: block}
	for i, daaBlockHash := range daaWindowHashes {
		header, err := syncer.TrustedDataDataDAAHeader(blockHash, daaBlockHash, uint64(uint(i)))
		if err != nil {
			t.Fatalf("TrustedDataDataDAAHeader: %+v", err)
		}
		result.DAAWindow = append(result.DAAWindow, header)
	}
	for _, ghostdagDataHash := range ghostdagDataHashes {
		data, err := syncer.TrustedGHOSTDAGData(ghostdagDataHash)
		if err != nil {
			t.Fatalf("TrustedGHOSTDAGData: %+v", err)
		}
		result.GHOSTDAGData = append(result.GHOSTDAGData, &externalapi.BlockGHOSTDAGDataHashPair{Hash: ghostdagDataHash, GHOSTDAGData: data})
	}
	return result
}

// stageHeadersProofSync does the part of a headers-proof IBD that runs before the pruning point is
// accepted: apply the proof, import the pruning points, insert the pruning point and then its
// anticone in anticoneOrder, and insert every header up to the syncer's headers selected tip.
func stageHeadersProofSync(t *testing.T, factory consensus.Factory, cfg *consensus.Config, syncer testapi.TestConsensus,
	name string, anticoneOrder func([]*externalapi.DomainHash) []*externalapi.DomainHash,
) (testapi.TestConsensus, func(bool)) {
	proof, err := syncer.BuildPruningPointProof()
	if err != nil {
		t.Fatalf("BuildPruningPointProof: %+v", err)
	}
	stagingConfig := *cfg
	stagingConfig.SkipAddingGenesis = true
	syncee, teardown, err := factory.NewTestConsensus(&stagingConfig, name)
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	if err := syncee.ApplyPruningPointProof(proof); err != nil {
		t.Fatalf("ApplyPruningPointProof: %+v", err)
	}
	pruningPointHeaders, err := syncer.PruningPointHeaders()
	if err != nil {
		t.Fatalf("PruningPointHeaders: %+v", err)
	}
	if err := syncee.ImportPruningPoints(pruningPointHeaders); err != nil {
		t.Fatalf("ImportPruningPoints: %+v", err)
	}
	pruningPointAndItsAnticone, err := syncer.PruningPointAndItsAnticone()
	if err != nil {
		t.Fatalf("PruningPointAndItsAnticone: %+v", err)
	}
	ordered := append([]*externalapi.DomainHash{pruningPointAndItsAnticone[0]}, anticoneOrder(pruningPointAndItsAnticone[1:])...)
	for _, blockHash := range ordered {
		if err := syncee.ValidateAndInsertBlockWithTrustedData(blockWithTrustedDataFrom(t, syncer, blockHash), false); err != nil {
			t.Fatalf("ValidateAndInsertBlockWithTrustedData: %+v", err)
		}
	}
	pruningPoint, _ := syncer.PruningPoint()
	headersSelectedTip, _ := syncer.GetHeadersSelectedTip()
	hashes, _, err := syncer.GetHashesBetween(pruningPoint, headersSelectedTip, math.MaxUint64, false)
	if err != nil {
		t.Fatalf("GetHashesBetween: %+v", err)
	}
	for _, blockHash := range hashes {
		info, err := syncee.GetBlockInfo(blockHash)
		if err != nil {
			t.Fatalf("GetBlockInfo: %+v", err)
		}
		if info.Exists {
			continue
		}
		header, err := syncer.GetBlockHeader(blockHash)
		if err != nil {
			t.Fatalf("GetBlockHeader: %+v", err)
		}
		if err := syncee.ValidateAndInsertBlock(&externalapi.DomainBlock{Header: header}, false, true); err != nil {
			t.Fatalf("ValidateAndInsertBlock header: %+v", err)
		}
	}
	return syncee, teardown
}

// TestPruningPointOfAnOrderedSyncMeetsTheChain pins the acceptance guard of QDAG-196 on a real consensus:
// a headers-proof sync that inserts the pruning point anticone parent-first, as the IBD flow does, puts
// the pruning point on the selected chain of both the syncer's tip and this node's own headers tip, so
// the guard the IBD flow runs before committing accepts it. The children-first order that used to leave
// the pruning point off the chain is no longer reachable: the always-on header checks reject the
// miscolored headers before the guard runs.
func TestPruningPointOfAnOrderedSyncMeetsTheChain(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, cfg *consensus.Config) {
		if cfg.Name != dagconfig.MainnetParams.Name {
			return
		}
		cfg.FinalityDuration = 15 * cfg.TargetTimePerBlock
		cfg.K = 6
		cfg.MergeSetSizeLimit = 10
		cfg.PruningProofM = 40
		factory := consensus.NewFactory()

		for _, seed := range []int64{1, 13} {
			syncer, teardownSyncer, err := factory.NewTestConsensus(cfg, fmt.Sprintf("OrderedSyncPruningPointSyncer%d", seed))
			if err != nil {
				t.Fatalf("NewTestConsensus: %+v", err)
			}
			buildPruningDAG(t, syncer, cfg.GenesisHash, seed, 5)
			pruningPoint, err := syncer.PruningPoint()
			if err != nil {
				t.Fatalf("PruningPoint: %+v", err)
			}
			syncerTip, err := syncer.GetHeadersSelectedTip()
			if err != nil {
				t.Fatalf("GetHeadersSelectedTip: %+v", err)
			}

			// The order the IBD flow inserts them in.
			parentsFirst := func(anticone []*externalapi.DomainHash) []*externalapi.DomainHash {
				messages := make([]*appmessage.MsgBlockWithTrustedDataV4, 0, len(anticone))
				byHash := make(map[externalapi.DomainHash]*externalapi.DomainHash, len(anticone))
				for _, blockHash := range anticone {
					block, _, err := syncer.GetBlock(blockHash)
					if err != nil {
						t.Fatalf("GetBlock: %+v", err)
					}
					messages = append(messages, &appmessage.MsgBlockWithTrustedDataV4{Block: appmessage.DomainBlockToMsgBlock(block)})
					byHash[*blockHash] = blockHash
				}
				ordered := make([]*externalapi.DomainHash, 0, len(anticone))
				orderedBlocks, err := orderBlocksWithTrustedDataTopologically(messages)
				if err != nil {
					t.Fatalf("orderBlocksWithTrustedDataTopologically: %v", err)
				}
				for _, message := range orderedBlocks {
					ordered = append(ordered, byHash[*consensushashing.BlockHash(appmessage.MsgBlockToDomainBlock(message.Block))])
				}
				return ordered
			}
			fixed, teardownFixed := stageHeadersProofSync(t, factory, cfg, syncer,
				fmt.Sprintf("OrderedSyncPruningPointSyncee%d", seed), parentsFirst)
			synceeTip, err := fixed.GetHeadersSelectedTip()
			if err != nil {
				t.Fatalf("GetHeadersSelectedTip: %+v", err)
			}
			err = checkPruningPointMeetsChains(fixed, pruningPoint, []namedBlock{
				{name: "the syncer's headers selected tip", hash: syncerTip},
				{name: "this node's headers selected tip", hash: synceeTip},
			})
			if err != nil {
				t.Fatalf("seed %d: the pruning point of a correctly ordered sync was refused: %v", seed, err)
			}
			teardownFixed(false)
			teardownSyncer(false)
		}
	})
}

type fakeOwnPruningPoint struct {
	pruningPoint, headersSelectedTip *externalapi.DomainHash
	onChain                          bool
}

func (f *fakeOwnPruningPoint) PruningPoint() (*externalapi.DomainHash, error) {
	return f.pruningPoint, nil
}
func (f *fakeOwnPruningPoint) GetHeadersSelectedTip() (*externalapi.DomainHash, error) {
	return f.headersSelectedTip, nil
}

func (f *fakeOwnPruningPoint) IsInSelectedParentChainOf(_, _ *externalapi.DomainHash) (bool, error) {
	return f.onChain, nil
}

// TestServingRefusesOwnPruningPointOffHeadersChain pins the serving side: a node whose own pruning
// point is not on its headers selected tip's chain refuses to hand out the proof, without asking
// for the requester to be banned; a consistent node serves it.
func TestServingRefusesOwnPruningPointOffHeadersChain(t *testing.T) {
	pruningPoint := externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{1})
	tip := externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{2})

	err := checkOwnPruningPointMeetsHeadersChain(&fakeOwnPruningPoint{pruningPoint, tip, true})
	if err != nil {
		t.Fatalf("a consistent node refused to serve: %v", err)
	}

	err = checkOwnPruningPointMeetsHeadersChain(&fakeOwnPruningPoint{pruningPoint, tip, false})
	protocolErr := &protocolerrors.ProtocolError{}
	if !errors.As(err, protocolErr) {
		t.Fatalf("expected a protocol error, got: %v", err)
	}
	if protocolErr.ShouldBan {
		t.Fatalf("refusing to serve must not ban the requester")
	}
}

// TestCheckPruningPointDepth pins that a pruning point the tip is slightly too low for is refused without a ban, since
// an honest peer's pruning point can move during the sync, and one far from the pruning depth is refused with one.
func TestCheckPruningPointDepth(t *testing.T) {
	const pruningPointDAAScore, pruningDepth, finalityDepth = 1000, 284, 15
	pruningPoint := externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{1})
	for _, test := range []struct {
		tipDAAScore         uint64
		isRefused, isBanned bool
	}{
		{tipDAAScore: 1300},
		{tipDAAScore: 1284},
		{tipDAAScore: 1283, isRefused: true},
		{tipDAAScore: 1270, isRefused: true},
		{tipDAAScore: 1269, isRefused: true, isBanned: true},
		{tipDAAScore: 900, isRefused: true, isBanned: true},
	} {
		err := checkPruningPointDepth(pruningPoint, pruningPointDAAScore, test.tipDAAScore, pruningDepth, finalityDepth)
		if (err != nil) != test.isRefused {
			t.Errorf("tip DAA score %d: refused %t, want %t", test.tipDAAScore, err != nil, test.isRefused)
			continue
		}
		protocolErr := protocolerrors.ProtocolError{}
		if err != nil && (!errors.As(err, &protocolErr) || protocolErr.ShouldBan != test.isBanned) {
			t.Errorf("tip DAA score %d: got %+v, want a protocol error with ban %t", test.tipDAAScore, err, test.isBanned)
		}
	}
}
