package flowcontext

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/mempool"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database/ldb"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter"
)

// mempoolUpdateObserver is a domain that records whether a block's transactions reached the mempool.
type mempoolUpdateObserver struct {
	domain.Domain
	updated atomic.Bool
}

func (d *mempoolUpdateObserver) MiningManager() miningmanager.MiningManager {
	return &observedMiningManager{MiningManager: d.Domain.MiningManager(), updated: &d.updated}
}

type observedMiningManager struct {
	miningmanager.MiningManager
	updated *atomic.Bool
}

func (m *observedMiningManager) HandleNewBlockTransactions(transactions []*externalapi.DomainTransaction) (
	[]*externalapi.DomainTransaction, error,
) {
	m.updated.Store(true)
	return m.MiningManager.HandleNewBlockTransactions(transactions)
}

// TestAddBlockAnnouncesBeforeUpdatingTheMempool pins that a submitted block is announced to the peers before its
// transactions are applied to the mempool. The announcement needs the peer list, so while the test holds that
// list's lock AddBlock can get no further than the announcement: the block is in the DAG, and the mempool update
// must not have started.
func TestAddBlockAnnouncesBeforeUpdatingTheMempool(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		db, err := ldb.NewLevelDB(t.TempDir(), 8)
		if err != nil {
			t.Fatalf("NewLevelDB: %+v", err)
		}
		defer db.Close()
		domainInstance, err := domain.New(consensusConfig, mempool.DefaultConfig(&consensusConfig.Params), db)
		if err != nil {
			t.Fatalf("domain.New: %+v", err)
		}
		defer domainInstance.Consensus().Close()
		observer := &mempoolUpdateObserver{Domain: domainInstance}
		flowContext := New(nil, observer, nil, &netadapter.NetAdapter{}, nil)
		flowContext.lastRebroadcastTime = time.Now()

		scriptPublicKey, _ := testutils.OpTrueScript()
		block, err := domainInstance.Consensus().BuildBlock(
			&externalapi.DomainCoinbaseData{ScriptPublicKey: scriptPublicKey, ExtraData: []byte{}}, nil)
		if err != nil {
			t.Fatalf("BuildBlock: %+v", err)
		}
		asReceived(block)
		blockHash := consensushashing.BlockHash(block)

		result := make(chan error, 1)
		func() {
			flowContext.peersMutex.Lock()
			defer flowContext.peersMutex.Unlock()
			go func() { result <- flowContext.AddBlock(block) }()

			for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(time.Millisecond) {
				blockInfo, err := domainInstance.Consensus().GetBlockInfo(blockHash)
				if err != nil {
					t.Fatalf("GetBlockInfo: %+v", err)
				}
				if blockInfo.Exists {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("timed out waiting for the block to be added")
				}
			}
			// Nothing else holds AddBlock back, so an update that came first would start at once.
			time.Sleep(100 * time.Millisecond)
			if observer.updated.Load() {
				t.Fatalf("the mempool was updated before the block was announced")
			}
		}()

		if err := <-result; err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}
		if !observer.updated.Load() {
			t.Fatalf("the mempool was not updated after the block was announced")
		}
	})
}
