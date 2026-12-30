package blockprocessor_test

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig/dagtest"
)

// TestHeadersProofSyncOfSeeds syncs a node from a random wide DAG for each seed in QDAG_SYNC_SEEDS, a comma-separated
// list, and checks both nodes' pruning point lists. It is skipped without the variable, because some seeds still fail:
// k6 with seed 32, k0 with seeds 3 and 11, and k0-no-launch-phase with seeds 1, 6 and 11. See "Open problem before the
// launch" in docs/mainnet-launch.md.
//
//	QDAG_SYNC_SEEDS=1,3,6,11,32 go test ./domain/consensus/processes/blockprocessor -run TestHeadersProofSyncOfSeeds -v
func TestHeadersProofSyncOfSeeds(t *testing.T) {
	seeds := os.Getenv("QDAG_SYNC_SEEDS")
	if seeds == "" {
		t.Skip("QDAG_SYNC_SEEDS is not set")
	}
	for _, variant := range []struct {
		name          string
		k0            bool
		noLaunchPhase bool
	}{{name: "k6"}, {name: "k0", k0: true}, {name: "k0-no-launch-phase", k0: true, noLaunchPhase: true}} {
		for field := range strings.SplitSeq(seeds, ",") {
			seed, err := strconv.ParseInt(strings.TrimSpace(field), 10, 64)
			if err != nil {
				t.Fatalf("QDAG_SYNC_SEEDS: %+v", err)
			}
			t.Run(fmt.Sprintf("%s/%d", variant.name, seed), func(t *testing.T) {
				cfg := &consensus.Config{Params: dagtest.MainnetParams()}
				cfg.SkipProofOfWork = true
				headersProofTestConfig(cfg)
				width := 5
				if variant.k0 {
					cfg.K, cfg.MergeSetSizeLimit, width = 0, 30, 7
				}
				if variant.noLaunchPhase {
					cfg.DeflationaryPhaseDaaScore, cfg.PreDeflationaryPhaseBaseSubsidy = 0, 0
				}
				factory := consensus.NewFactory()
				syncer, teardownSyncer, err := factory.NewTestConsensus(cfg, "SyncSeedsSyncer")
				if err != nil {
					t.Fatalf("NewTestConsensus: %+v", err)
				}
				defer teardownSyncer(false)
				buildWideDAG(t, syncer, cfg.GenesisHash, seed, width)
				valid, err := syncer.PruningManager().ArePruningPointsInValidChain(model.NewStagingArea())
				if err != nil || !valid {
					t.Errorf("the syncer's own pruning point list: valid %t, error %+v", valid, err)
				}

				syncee, teardownSyncee := syncThroughHeadersProof(t, factory, cfg, syncer, "SyncSeedsSyncee")
				defer teardownSyncee(false)
				assertSynceeMatchesSyncer(t, seed, syncer, syncee)
				valid, err = syncee.PruningManager().ArePruningPointsInValidChain(model.NewStagingArea())
				if err != nil || !valid {
					t.Errorf("the syncee's pruning point list: valid %t, error %+v", valid, err)
				}
			})
		}
	}
}
