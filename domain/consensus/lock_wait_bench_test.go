package consensus

import (
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// BenchmarkConsensusLockWaitDuringAdmission measures how long a caller of the consensus lock, such as block
// validation, waits for it while transactions whose coins are not cached are validated.
func BenchmarkConsensusLockWaitDuringAdmission(b *testing.B) {
	tc, teardown := newPopulationTestConsensus(b)
	defer teardown()
	if _, err := tc.GetVirtualState(); err != nil {
		b.Fatal(err)
	}

	var stop atomic.Bool
	var validated atomic.Int64
	var validators sync.WaitGroup
	for validator := range 4 {
		random := rand.New(rand.NewSource(int64(validator)))
		validators.Go(func() {
			for !stop.Load() {
				outpoints := make([]externalapi.DomainOutpoint, 4)
				for i := range outpoints {
					var id [externalapi.DomainHashSize]byte
					random.Read(id[:])
					outpoints[i].TransactionID = *externalapi.NewDomainTransactionIDFromByteArray(&id)
				}
				_ = tc.ValidateTransactionAndPopulateWithConsensusData(spendingTransaction(outpoints...))
				validated.Add(1)
			}
		})
	}

	var waited time.Duration
	b.ResetTimer()
	start := time.Now()
	for range b.N {
		time.Sleep(time.Millisecond)
		requested := time.Now()
		tc.lock.Lock()
		waited += time.Since(requested)
		tc.lock.Unlock()
	}
	elapsed := time.Since(start)
	b.StopTimer()
	stop.Store(true)
	validators.Wait()
	b.ReportMetric(float64(waited.Microseconds())/float64(b.N), "us-wait/op")
	b.ReportMetric(float64(validated.Load())/elapsed.Seconds(), "tx/s")
}
