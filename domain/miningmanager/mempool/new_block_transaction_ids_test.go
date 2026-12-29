package mempool

import (
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensusreference"
)

// TestNewBlockTransactionIDsAreHashedBeforeLocking pins that the IDs of a new block's transactions are computed
// without the mempool lock: while the test holds the lock, they still get cached on the transactions.
func TestNewBlockTransactionIDsAreHashedBeforeLocking(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "TestNewBlockTransactionIDsAreHashedBeforeLocking")
		if err != nil {
			t.Fatalf("Error setting up consensus: %+v", err)
		}
		defer teardown(false)
		tcAsConsensus := tc.(externalapi.Consensus)
		tcAsConsensusPointer := &tcAsConsensus
		mp := New(configWithoutInputMinAge(tc.DAGParams()), consensusreference.NewConsensusReference(&tcAsConsensusPointer)).(*mempool)

		transactions := make([]*externalapi.DomainTransaction, 4)
		for i := range transactions {
			transactions[i] = testutils.CreateTransactionWithOutput(uint64(i + 1))
			transactions[i].SetCachedID(nil)
		}

		result := make(chan error, 1)
		func() {
			mp.mtx.Lock()
			defer mp.mtx.Unlock()
			go func() {
				_, err := mp.HandleNewBlockTransactions(transactions)
				result <- err
			}()
			for _, transaction := range transactions[1:] {
				for deadline := time.Now().Add(10 * time.Second); transaction.CachedID() == nil; time.Sleep(time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatalf("a transaction ID is only computed under the mempool lock")
					}
				}
			}
		}()
		if err := <-result; err != nil {
			t.Fatalf("HandleNewBlockTransactions: %+v", err)
		}
	})
}
