package utxolrucache

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

func TestConcurrentAccess(t *testing.T) {
	const (
		goroutineCount = 16
		operations     = 200
		cacheCapacity  = 8192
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
				if operationIndex%2 == 0 {
					cache.Remove(outpoint)
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range goroutineCount {
			cache.Clear()
		}
	}()
	wg.Wait()

	if got := cache.Len(); got > cacheCapacity {
		t.Fatalf("cache length = %d, exceeds capacity %d", got, cacheCapacity)
	}
}

func TestCapacityIsDistributedWithoutLoss(t *testing.T) {
	const capacity = 50_000

	cache := New(capacity, false)
	if len(cache.shards) < 2 {
		t.Fatal("expected a production-sized cache to use multiple shards")
	}

	totalShardCapacity := 0
	for i := range cache.shards {
		totalShardCapacity += cache.shards[i].capacity
	}
	if totalShardCapacity != capacity {
		t.Fatalf("total shard capacity = %d, want %d", totalShardCapacity, capacity)
	}

	for i := range capacity * 2 {
		key := &externalapi.DomainOutpoint{Index: uint32(i)}
		cache.Add(key, nil)
	}
	if got := cache.Len(); got != capacity {
		t.Fatalf("cache length = %d, want configured capacity %d", got, capacity)
	}
}

func BenchmarkConcurrentAccess(b *testing.B) {
	const keyCount = 4096

	cache := New(keyCount, true)
	keys := make([]externalapi.DomainOutpoint, keyCount)
	for i := range keys {
		keys[i].Index = uint32(i)
		cache.Add(&keys[i], nil)
	}

	for _, operation := range []struct {
		name string
		run  func(*externalapi.DomainOutpoint)
	}{
		{name: "Get", run: func(key *externalapi.DomainOutpoint) { cache.Get(key) }},
		{name: "Add", run: func(key *externalapi.DomainOutpoint) { cache.Add(key, nil) }},
	} {
		b.Run(operation.name, func(b *testing.B) {
			var workerID atomic.Uint64
			b.RunParallel(func(pb *testing.PB) {
				i := workerID.Add(1) * 127
				for pb.Next() {
					operation.run(&keys[i&(keyCount-1)])
					i++
				}
			})
		})
	}
}
