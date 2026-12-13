package consensusstatemanager_test

import (
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/consensusstatemanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/pkg/errors"
)

type mismatchReport struct {
	blockHash *externalapi.DomainHash
	report    string
}

// TestHaltOnUTXOCommitmentMismatch pins Config.OnUTXOCommitmentMismatch: a block whose computed UTXO
// multiset does not match its header's commitment stops resolution through the hook and leaves
// nothing committed - no DisqualifiedFromChain status, no multiset - so a restart, or an upgrade
// carrying a fix, verifies it again instead of finding it disqualified. Other UTXO rule failures
// still disqualify, and without the hook a commitment mismatch still disqualifies too.
func TestHaltOnUTXOCommitmentMismatch(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		t.Run("live insertion halts and commits nothing", func(t *testing.T) {
			tc, reports, teardown := newHaltingTestConsensus(t, consensusConfig, "TestHaltOnUTXOCommitmentMismatch_live")
			defer teardown(false)
			tip := addChain(t, tc, consensusConfig.GenesisHash, 3)
			bad := buildWithTamperedHeader(t, tc, tip, tamperUTXOCommitment)
			badHash := consensushashing.BlockHash(bad)

			err := tc.ValidateAndInsertBlock(bad, true, true)
			assertHalted(t, err, *reports, badHash)

			// The insertion's staging area was discarded whole, the block included.
			if _, err := tc.BlockStatusStore().Get(tc.DatabaseContext(), model.NewStagingArea(), badHash); !database.IsNotFoundError(err) {
				t.Fatalf("expected no stored status for the halted block, got err=%v", err)
			}
			assertNoMultiset(t, tc, badHash)
			assertVirtualSelectedParent(t, tc, tip)
		})

		t.Run("resolving a stored block halts and leaves it pending", func(t *testing.T) {
			tc, reports, teardown := newHaltingTestConsensus(t, consensusConfig, "TestHaltOnUTXOCommitmentMismatch_resolve")
			defer teardown(false)
			tip := addChain(t, tc, consensusConfig.GenesisHash, 3)
			bad := buildWithTamperedHeader(t, tc, tip, tamperUTXOCommitment)
			badHash := consensushashing.BlockHash(bad)

			// As IBD does: insert the body without a virtual update, then resolve virtual.
			if err := tc.ValidateAndInsertBlock(bad, false, true); err != nil {
				t.Fatalf("inserting the body without a virtual update: %+v", err)
			}
			for attempt := 1; attempt <= 2; attempt++ {
				_, _, err := tc.ResolveVirtualWithMaxParam(10)
				assertHalted(t, err, (*reports)[attempt-1:], badHash)
				if len(*reports) != attempt {
					t.Fatalf("attempt %d: expected the block to be verified again and reported again, got %d reports",
						attempt, len(*reports))
				}
				assertStatus(t, tc, badHash, externalapi.StatusUTXOPendingVerification)
				assertNoMultiset(t, tc, badHash)
				assertVirtualSelectedParent(t, tc, tip)
			}
		})

		t.Run("other UTXO rule failures still disqualify", func(t *testing.T) {
			tc, reports, teardown := newHaltingTestConsensus(t, consensusConfig, "TestHaltOnUTXOCommitmentMismatch_other")
			defer teardown(false)
			tip := addChain(t, tc, consensusConfig.GenesisHash, 3)
			bad := buildWithTamperedHeader(t, tc, tip, tamperAcceptedIDMerkleRoot)
			badHash := consensushashing.BlockHash(bad)

			if err := tc.ValidateAndInsertBlock(bad, true, true); err != nil {
				t.Fatalf("expected a bad accepted ID merkle root to disqualify, not fail: %+v", err)
			}
			if len(*reports) != 0 {
				t.Fatalf("expected no halt for a non-commitment failure, got %d reports", len(*reports))
			}
			assertStatus(t, tc, badHash, externalapi.StatusDisqualifiedFromChain)
		})

		t.Run("without the hook a commitment mismatch disqualifies", func(t *testing.T) {
			factory := consensus.NewFactory()
			tc, teardown, err := factory.NewTestConsensus(consensusConfig, "TestHaltOnUTXOCommitmentMismatch_nohook")
			if err != nil {
				t.Fatalf("Error setting up consensus: %+v", err)
			}
			defer teardown(false)
			tip := addChain(t, tc, consensusConfig.GenesisHash, 3)
			bad := buildWithTamperedHeader(t, tc, tip, tamperUTXOCommitment)

			if err := tc.ValidateAndInsertBlock(bad, true, true); err != nil {
				t.Fatalf("expected the block to be disqualified, not fail: %+v", err)
			}
			assertStatus(t, tc, consensushashing.BlockHash(bad), externalapi.StatusDisqualifiedFromChain)
		})
	})
}

func newHaltingTestConsensus(t *testing.T, consensusConfig *consensus.Config, name string) (
	testapi.TestConsensus, *[]mismatchReport, func(keepDataDir bool),
) {
	t.Helper()
	reports := &[]mismatchReport{}
	config := *consensusConfig
	config.OnUTXOCommitmentMismatch = func(blockHash *externalapi.DomainHash, report string) {
		*reports = append(*reports, mismatchReport{blockHash, report})
	}
	tc, teardown, err := consensus.NewFactory().NewTestConsensus(&config, name)
	if err != nil {
		t.Fatalf("Error setting up consensus: %+v", err)
	}
	return tc, reports, teardown
}

func addChain(t *testing.T, tc testapi.TestConsensus, from *externalapi.DomainHash, length int) *externalapi.DomainHash {
	t.Helper()
	tip := from
	for i := range length {
		var err error
		tip, _, err = tc.AddBlock([]*externalapi.DomainHash{tip}, nil, nil)
		if err != nil {
			t.Fatalf("AddBlock %d: %+v", i, err)
		}
	}
	return tip
}

func tamperUTXOCommitment(h externalapi.BlockHeader) (acceptedIDMerkleRoot, utxoCommitment *externalapi.DomainHash) {
	return h.AcceptedIDMerkleRoot(), flipFirstByte(h.UTXOCommitment())
}

func tamperAcceptedIDMerkleRoot(h externalapi.BlockHeader) (acceptedIDMerkleRoot, utxoCommitment *externalapi.DomainHash) {
	return flipFirstByte(h.AcceptedIDMerkleRoot()), h.UTXOCommitment()
}

func flipFirstByte(hash *externalapi.DomainHash) *externalapi.DomainHash {
	bytes := hash.ByteArray()
	bytes[0] ^= 0xff
	return externalapi.NewDomainHashFromByteArray(bytes)
}

// buildWithTamperedHeader builds a valid block on parent and rewrites one of its UTXO-dependent
// header fields, so that it fails exactly one verifyUTXO check.
func buildWithTamperedHeader(t *testing.T, tc testapi.TestConsensus, parent *externalapi.DomainHash,
	tamper func(externalapi.BlockHeader) (*externalapi.DomainHash, *externalapi.DomainHash),
) *externalapi.DomainBlock {
	t.Helper()
	block, _, err := tc.BuildBlockWithParents([]*externalapi.DomainHash{parent}, nil, nil)
	if err != nil {
		t.Fatalf("BuildBlockWithParents: %+v", err)
	}
	h := block.Header
	acceptedIDMerkleRoot, utxoCommitment := tamper(h)
	block.Header = blockheader.NewImmutableBlockHeader(h.Version(), h.Parents(), h.HashMerkleRoot(),
		acceptedIDMerkleRoot, utxoCommitment, h.TimeInMilliseconds(), h.Bits(), h.Nonce(), h.DAAScore(),
		h.BlueScore(), h.BlueWork(), h.PruningPoint())
	return block
}

func assertHalted(t *testing.T, err error, reports []mismatchReport, badHash *externalapi.DomainHash) {
	t.Helper()
	if !errors.Is(err, consensusstatemanager.ErrHaltedOnUTXOCommitmentMismatch) {
		t.Fatalf("expected ErrHaltedOnUTXOCommitmentMismatch, got %+v", err)
	}
	if errors.As(err, &ruleerrors.RuleError{}) {
		t.Fatalf("the halt must not be a RuleError, or the block's sender is banned as invalid: %+v", err)
	}
	if len(reports) != 1 || !reports[0].blockHash.Equal(badHash) {
		t.Fatalf("expected one report for %s, got %+v", badHash, reports)
	}
	if !strings.Contains(reports[0].report, "check utxo-commitment") {
		t.Fatalf("expected the report to carry the disqualification report, got %q", reports[0].report)
	}
	// The header's commitment was tampered with, so the debug section must show the selected parent's
	// multiset, every element of the replay, and a replay that reproduces the computed multiset but not the
	// header.
	for _, want := range []string{
		"--- UTXO commitment mismatch debug ---",
		"virtual: selected parent",
		"selected parent multiset: stored",
		"selected parent multiset serialized:",
		"  + ",
		"multiset elements in all",
		"equals computed true, matches header false",
		"replay with each merge-set block's own DAA score:",
		// Only the header was tampered with, so this node's restored pasts are sound: the selected parent's
		// rebuilt set is its header's, and the block's rebuilt set is the one it computed.
		"selected parent's past restored from virtual's UTXO set and the diff chain:",
		"matches its header true, matches its stored multiset true",
		"this block's past restored from virtual's UTXO set:",
		"--- unaccepted merge-set transactions, in acceptance order ---",
		"merge-set transactions not accepted:",
		"0 inputs of this block's own transactions are absent from its past",
	} {
		if !strings.Contains(reports[0].report, want) {
			t.Fatalf("expected the halt report to contain %q, got %q", want, reports[0].report)
		}
	}
	if strings.Contains(reports[0].report, "-> this node's restored past") {
		t.Fatalf("a sound restored past must not be flagged as damaged: %q", reports[0].report)
	}
}

func assertStatus(t *testing.T, tc testapi.TestConsensus, blockHash *externalapi.DomainHash, expected externalapi.BlockStatus) {
	t.Helper()
	status, err := tc.BlockStatusStore().Get(tc.DatabaseContext(), model.NewStagingArea(), blockHash)
	if err != nil {
		t.Fatalf("BlockStatus(%s): %+v", blockHash, err)
	}
	if status != expected {
		t.Fatalf("expected %s to be %s, got %s", blockHash, expected, status)
	}
}

func assertNoMultiset(t *testing.T, tc testapi.TestConsensus, blockHash *externalapi.DomainHash) {
	t.Helper()
	if _, err := tc.MultisetStore().Get(tc.DatabaseContext(), model.NewStagingArea(), blockHash); !database.IsNotFoundError(err) {
		t.Fatalf("expected no stored multiset for %s, got err=%v", blockHash, err)
	}
}

func assertVirtualSelectedParent(t *testing.T, tc testapi.TestConsensus, expected *externalapi.DomainHash) {
	t.Helper()
	virtualGHOSTDAGData, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), model.NewStagingArea(), model.VirtualBlockHash, false)
	if err != nil {
		t.Fatalf("virtual GHOSTDAG data: %+v", err)
	}
	if !virtualGHOSTDAGData.SelectedParent().Equal(expected) {
		t.Fatalf("expected virtual to stay on %s, got %s", expected, virtualGHOSTDAGData.SelectedParent())
	}
}
