package blockprocessor_test

import (
	"testing"

	"github.com/HoosatNetwork/HTND/v2/domain/consensus"
	"github.com/HoosatNetwork/HTND/v2/domain/consensus/model/externalapi"
	"github.com/HoosatNetwork/HTND/v2/domain/consensus/model/testapi"
	"github.com/HoosatNetwork/HTND/v2/domain/consensus/ruleerrors"
	"github.com/HoosatNetwork/HTND/v2/domain/consensus/utils/testutils"
	"github.com/HoosatNetwork/HTND/v2/domain/dagconfig"
	"github.com/pkg/errors"
)

// TestImportedPruningPointIsValidated pins that IsValidPruningPoint runs on every imported pruning point. The syncee
// holds a headers proof and the headers above the syncer's pruning point, and is asked to import its own headers
// selected tip as the pruning point - a block with no depth below the tip. That import is refused with
// ErrUnexpectedPruningPoint, and the real pruning point then imports.
func TestImportedPruningPointIsValidated(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, cfg *consensus.Config) {
		if cfg.Name != dagconfig.MainnetParams.Name {
			return
		}
		headersProofTestConfig(cfg)
		factory := consensus.NewFactory()
		syncer, teardownSyncer, err := factory.NewTestConsensus(cfg, "TestImportedPruningPointGatesSyncer")
		if err != nil {
			t.Fatalf("NewTestConsensus: %+v", err)
		}
		defer teardownSyncer(false)
		buildWideDAG(t, syncer, cfg.GenesisHash, 2, 5)

		pruningPoint, err := syncer.PruningPoint()
		if err != nil {
			t.Fatalf("PruningPoint: %+v", err)
		}
		utxos := pruningPointUTXOs(t, syncer, pruningPoint)
		importAt := func(syncee testapi.TestConsensus, hash *externalapi.DomainHash) error {
			if err := syncee.ClearImportedPruningPointData(); err != nil {
				t.Fatalf("ClearImportedPruningPointData: %+v", err)
			}
			if err := syncee.AppendImportedPruningPointUTXOs(utxos); err != nil {
				t.Fatalf("AppendImportedPruningPointUTXOs: %+v", err)
			}
			return syncee.ValidateAndInsertImportedPruningPoint(hash)
		}
		headersSelectedTip := func(syncee testapi.TestConsensus) *externalapi.DomainHash {
			tip, err := syncee.GetHeadersSelectedTip()
			if err != nil {
				t.Fatalf("GetHeadersSelectedTip: %+v", err)
			}
			return tip
		}

		syncee, teardownSyncee := syncThroughHeadersProof(t, factory, cfg, syncer,
			"TestImportedPruningPointIsValidatedSyncee")
		defer teardownSyncee(false)
		err = importAt(syncee, headersSelectedTip(syncee))
		if !errors.Is(err, ruleerrors.ErrUnexpectedPruningPoint) {
			t.Fatalf("importing the headers selected tip: want ErrUnexpectedPruningPoint, got %+v", err)
		}
		if err := importAt(syncee, pruningPoint); err != nil {
			t.Fatalf("importing the real pruning point: %+v", err)
		}
	})
}
