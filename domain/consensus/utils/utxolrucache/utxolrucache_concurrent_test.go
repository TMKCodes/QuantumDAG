package utxolrucache

import (
	"sync"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

func TestConcurrentAccess(t *testing.T) {
	const (
		goroutineCount = 16
		operations     = 200
		cacheCapacity  = 64
	)

	cache := New(cacheCapacity, false)
	var wg sync.WaitGroup
	for goroutineIndex := range goroutineCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for operationIndex := range operations {
				outpoint := &externalapi.DomainOutpoint{
					Index: uint32(goroutineIndex*operations + operationIndex),
				}
				cache.Add(outpoint, nil)
				cache.Get(outpoint)
				cache.Has(outpoint)
				cache.Len()
			}
		}()
	}
	wg.Wait()

	if got := cache.Len(); got > cacheCapacity {
		t.Fatalf("cache length = %d, exceeds capacity %d", got, cacheCapacity)
	}
}
