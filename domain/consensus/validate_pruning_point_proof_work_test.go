package consensus_test

import (
	"math/big"
	"math/rand"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/pow"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig/dagtest"
	"github.com/QuantumDAG/QDAG/v2/util/difficulty"
	"github.com/pkg/errors"
)

// TestValidatePruningPointProofRequiresProofWork pins that a proof sharing no blocks with the current
// DAG is accepted only if some level of the proof itself reaches 2m blue blocks. Without that, the
// final comparison looked at the current DAG alone, and a one-header proof with no proof of work was
// accepted by a fresh node and by one whose pruning point had moved. An honest proof is still accepted.
func TestValidatePruningPointProofRequiresProofWork(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, cfg *consensus.Config) {
		finalityDepth := 5
		cfg.FinalityDuration = time.Duration(finalityDepth) * cfg.TargetTimePerBlock
		cfg.K = 0
		cfg.PruningProofM = 1

		factory := consensus.NewFactory()
		syncer, teardownSyncer, err := factory.NewTestConsensus(cfg, "TestValidatePruningPointProofRequiresProofWorkSyncer")
		if err != nil {
			t.Fatalf("NewTestConsensus: %+v", err)
		}
		defer teardownSyncer(false)
		fresh, teardownFresh, err := factory.NewTestConsensus(cfg, "TestValidatePruningPointProofRequiresProofWorkFresh")
		if err != nil {
			t.Fatalf("NewTestConsensus: %+v", err)
		}
		defer teardownFresh(false)

		tip := cfg.GenesisHash
		for i := 0; i < 200; i++ {
			tip, _, err = syncer.AddBlock([]*externalapi.DomainHash{tip}, nil, nil)
			if err != nil {
				t.Fatalf("AddBlock: %+v", err)
			}
		}
		pruningPoint, err := syncer.PruningPoint()
		if err != nil {
			t.Fatalf("PruningPoint: %+v", err)
		}
		if pruningPoint.Equal(cfg.GenesisHash) {
			t.Fatalf("the syncer's pruning point did not move")
		}

		honest, err := syncer.BuildPruningPointProof()
		if err != nil {
			t.Fatalf("BuildPruningPointProof: %+v", err)
		}
		if err := fresh.ValidatePruningPointProof(honest); err != nil {
			t.Fatalf("a fresh node refused an honest proof: %+v", err)
		}

		// One level-0 header with an unknown parent and no proof of work at all.
		genesis := cfg.GenesisBlock.Header
		var unknownParent [32]byte
		unknownParent[0] = 0x42
		forged := blockheader.NewImmutableBlockHeader(genesis.Version(),
			[]externalapi.BlockLevelParents{{externalapi.NewDomainHashFromByteArray(&unknownParent)}},
			genesis.HashMerkleRoot(), genesis.AcceptedIDMerkleRoot(), genesis.UTXOCommitment(),
			genesis.TimeInMilliseconds()+1000, genesis.Bits(), 7, 1, 1, genesis.BlueWork(), genesis.PruningPoint())
		levels := make([][]externalapi.BlockHeader, cfg.MaxBlockLevel+1)
		levels[0] = []externalapi.BlockHeader{forged}
		forgedProof := &externalapi.PruningPointProof{Headers: levels}

		for name, tc := range map[string]interface {
			ValidatePruningPointProof(*externalapi.PruningPointProof) error
		}{"fresh": fresh, "moved pruning point": syncer} {
			err := tc.ValidatePruningPointProof(forgedProof)
			if !errors.Is(err, ruleerrors.ErrPruningProofInsufficientBlueWork) {
				t.Errorf("%s node: expected ErrPruningProofInsufficientBlueWork for a one-header proof, got %v", name, err)
			}
		}
	})
}

// TestHonestPruningPointProofOfWideDAGIsAccepted pins that a proof built from a DAG with many parallel
// blocks still holds 2m blue blocks. The proof lacks the anticone of its root, so a proof rooted at exactly
// depth 2m fell short on about one pruning point in five here, and a new node refused to sync from it.
func TestHonestPruningPointProofOfWideDAGIsAccepted(t *testing.T) {
	for seed := int64(1); seed <= 2; seed++ {
		cfg := &consensus.Config{Params: dagtest.MainnetParams()}
		cfg.SkipProofOfWork = true
		cfg.FinalityDuration = 60 * cfg.TargetTimePerBlock
		cfg.MergeDepth = 60
		cfg.K = 5
		cfg.MergeSetSizeLimit = 50
		cfg.PruningProofM = 20

		factory := consensus.NewFactory()
		syncer, teardownSyncer, err := factory.NewTestConsensus(cfg, "TestHonestPruningPointProofOfWideDAGSyncer")
		if err != nil {
			t.Fatalf("NewTestConsensus: %+v", err)
		}
		defer teardownSyncer(false)
		fresh, teardownFresh, err := factory.NewTestConsensus(cfg, "TestHonestPruningPointProofOfWideDAGFresh")
		if err != nil {
			t.Fatalf("NewTestConsensus: %+v", err)
		}
		defer teardownFresh(false)

		random := rand.New(rand.NewSource(seed))
		tips := []*externalapi.DomainHash{cfg.GenesisHash}
		lastPruningPoint := cfg.GenesisHash
		proofs := 0
		for round := 0; round < 700; round++ {
			width := 1
			if round > 0 {
				width += random.Intn(4)
			}
			for range width {
				parents := tips
				if len(tips) > 1 && random.Intn(3) == 0 {
					parents = tips[:1+random.Intn(len(tips))]
				}
				if _, _, err := syncer.AddBlock(parents, nil, nil); err != nil {
					t.Fatalf("AddBlock: %+v", err)
				}
			}
			tips, err = syncer.Tips()
			if err != nil {
				t.Fatalf("Tips: %+v", err)
			}
			tips = tips[:min(len(tips), 10)]

			pruningPoint, err := syncer.PruningPoint()
			if err != nil {
				t.Fatalf("PruningPoint: %+v", err)
			}
			if pruningPoint.Equal(lastPruningPoint) {
				continue
			}
			lastPruningPoint = pruningPoint
			proof, err := syncer.BuildPruningPointProof()
			if err != nil {
				t.Fatalf("BuildPruningPointProof: %+v", err)
			}
			if err := fresh.ValidatePruningPointProof(proof); err != nil {
				t.Errorf("seed %d, pruning point %s: a fresh node refused an honest proof: %v", seed, pruningPoint, err)
			}
			proofs++
		}
		if proofs < 5 {
			t.Fatalf("seed %d: only %d proofs were checked", seed, proofs)
		}
	}
}

// TestValidatePruningPointProofChecksHeaderProofOfWork pins that a proof header must meet the target of its
// own bits, which the proof's blue work is computed from.
func TestValidatePruningPointProofChecksHeaderProofOfWork(t *testing.T) {
	testutils.ForAllNets(t, false, func(t *testing.T, cfg *consensus.Config) {
		tc, teardown, err := consensus.NewFactory().NewTestConsensus(cfg, "TestValidatePruningPointProofChecksHeaderProofOfWork")
		if err != nil {
			t.Fatalf("NewTestConsensus: %+v", err)
		}
		defer teardown(false)

		genesis := cfg.GenesisBlock.Header
		proofOf := func(bits uint32, nonce uint64) (*externalapi.PruningPointProof, externalapi.BlockHeader) {
			header := blockheader.NewImmutableBlockHeader(genesis.Version(),
				[]externalapi.BlockLevelParents{{cfg.GenesisHash}},
				genesis.HashMerkleRoot(), genesis.AcceptedIDMerkleRoot(), genesis.UTXOCommitment(),
				genesis.TimeInMilliseconds()+1000, bits, nonce, 1, 1, genesis.BlueWork(), genesis.PruningPoint())
			levels := make([][]externalapi.BlockHeader, cfg.MaxBlockLevel+1)
			levels[0] = []externalapi.BlockHeader{header}
			return &externalapi.PruningPointProof{Headers: levels}, header
		}

		hardBits := difficulty.BigToCompact(new(big.Int).Lsh(big.NewInt(1), 100))
		proof, _ := proofOf(hardBits, 7)
		if err := tc.ValidatePruningPointProof(proof); !errors.Is(err, ruleerrors.ErrInvalidPoW) {
			t.Errorf("a header that claims work it did not do: expected ErrInvalidPoW, got %v", err)
		}
		tooEasyBits := difficulty.BigToCompact(new(big.Int).Lsh(cfg.PowMax, 1))
		proof, _ = proofOf(tooEasyBits, 7)
		if err := tc.ValidatePruningPointProof(proof); !errors.Is(err, ruleerrors.ErrTargetTooHigh) {
			t.Errorf("a header easier than the network allows: expected ErrTargetTooHigh, got %v", err)
		}

		// A header that did its work gets past the check and fails for being too short a proof.
		easyBits := difficulty.BigToCompact(cfg.PowMax)
		for nonce := uint64(0); ; nonce++ {
			proof, header := proofOf(easyBits, nonce)
			if pow.ProofOfWorkValue(header).Cmp(difficulty.CompactToBig(easyBits)) > 0 {
				continue
			}
			if err := tc.ValidatePruningPointProof(proof); !errors.Is(err, ruleerrors.ErrPruningProofInsufficientBlueWork) {
				t.Errorf("a header with valid work: expected ErrPruningProofInsufficientBlueWork, got %v", err)
			}
			break
		}
	})
}
