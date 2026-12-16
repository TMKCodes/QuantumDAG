package model

import (
	"sync"
	"sync/atomic"
	"testing"
)

type testStagingShard struct{}

func (*testStagingShard) Commit(DBTransaction) error { return nil }

func TestGetOrCreateShardConcurrent(t *testing.T) {
	stagingArea := NewStagingArea()
	var createCount int32
	const goroutineCount = 100

	shards := make(chan StagingShard, goroutineCount)
	var wg sync.WaitGroup
	for range goroutineCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			shards <- stagingArea.GetOrCreateShard(1, func() StagingShard {
				atomic.AddInt32(&createCount, 1)
				return &testStagingShard{}
			})
		}()
	}
	wg.Wait()
	close(shards)

	var first StagingShard
	for shard := range shards {
		if first == nil {
			first = shard
			continue
		}
		if shard != first {
			t.Fatal("GetOrCreateShard returned different shards for the same ID")
		}
	}
	if got := atomic.LoadInt32(&createCount); got != 1 {
		t.Fatalf("createFunc called %d times, want 1", got)
	}
}
