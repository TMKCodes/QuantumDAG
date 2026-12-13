package model

import (
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// BenchmarkTransactionsOrderedByFeeRate measures one Push and one Remove against a pool already
// holding poolSize transactions, as admission and mining do.
func BenchmarkTransactionsOrderedByFeeRate(b *testing.B) {
	newTransaction := func(i int) *MempoolTransaction {
		payload := make([]byte, 8)
		binary.LittleEndian.PutUint64(payload, uint64(i))
		tx := &externalapi.DomainTransaction{Payload: payload}
		tx.StoreFee(uint64(1000 + i%5000))
		tx.StoreMass(uint64(1000 + i%777))
		return NewMempoolTransaction(tx, IDToTransactionMap{}, false, 0)
	}
	for _, poolSize := range []int{10_000, 100_000, 1_000_000} {
		b.Run(fmt.Sprintf("pool%d", poolSize), func(b *testing.B) {
			ordered := TransactionsOrderedByFeeRate{}
			for i := range poolSize {
				if err := ordered.Push(newTransaction(i)); err != nil {
					b.Fatal(err)
				}
			}
			extra := make([]*MempoolTransaction, b.N)
			for i := range extra {
				extra[i] = newTransaction(poolSize + i)
			}
			b.ResetTimer()
			for i := range b.N {
				if err := ordered.Push(extra[i]); err != nil {
					b.Fatal(err)
				}
				if err := ordered.Remove(extra[i]); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
