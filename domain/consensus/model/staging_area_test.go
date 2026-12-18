package model

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/pkg/errors"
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

// recordingDBTransaction is a DBTransaction that is not safe for concurrent use, like the real ones: it
// records puts in a plain map, so the race detector catches unsynchronized access.
type recordingDBTransaction struct {
	DBTransaction
	puts map[string]string
}

func (tx *recordingDBTransaction) Put(key DBKey, value []byte) error {
	tx.puts[string(key.Bytes())] = string(value)
	return nil
}

type testDBKey string

func (k testDBKey) Bytes() []byte    { return []byte(k) }
func (k testDBKey) Bucket() DBBucket { return nil }
func (k testDBKey) Suffix() []byte   { return []byte(k) }

type writingStagingShard struct {
	prefix string
	count  int
	err    error
}

func (s *writingStagingShard) Commit(dbTx DBTransaction) error {
	for i := range s.count {
		key := testDBKey(s.prefix + "/" + string(rune('a'+i%26)) + string(rune('0'+i/26)))
		if err := dbTx.Put(key, []byte(s.prefix)); err != nil {
			return err
		}
	}
	return s.err
}

func TestCommitWritesEveryShard(t *testing.T) {
	stagingArea := NewStagingArea()
	const shardCount, writesPerShard = 40, 50
	for i := range shardCount {
		prefix := string(rune('A' + i))
		stagingArea.GetOrCreateShard(StagingShardID(i+1), func() StagingShard {
			return &writingStagingShard{prefix: prefix, count: writesPerShard}
		})
	}
	dbTx := &recordingDBTransaction{puts: make(map[string]string)}
	if err := stagingArea.Commit(dbTx); err != nil {
		t.Fatalf("Commit: %+v", err)
	}
	if len(dbTx.puts) != shardCount*writesPerShard {
		t.Fatalf("got %d puts, want %d", len(dbTx.puts), shardCount*writesPerShard)
	}
	for key, value := range dbTx.puts {
		if key[:1] != value {
			t.Fatalf("key %q holds %q, written by another shard", key, value)
		}
	}
	if err := stagingArea.Commit(dbTx); err == nil {
		t.Fatal("a second Commit of the same staging area succeeded")
	}
}

func TestCommitReturnsAShardError(t *testing.T) {
	stagingArea := NewStagingArea()
	shardErr := errors.New("shard failed")
	for i := range 8 {
		var err error
		if i == 5 {
			err = shardErr
		}
		stagingArea.GetOrCreateShard(StagingShardID(i+1), func() StagingShard {
			return &writingStagingShard{prefix: string(rune('A' + i)), count: 3, err: err}
		})
	}
	err := stagingArea.Commit(&recordingDBTransaction{puts: make(map[string]string)})
	if !errors.Is(err, shardErr) {
		t.Fatalf("Commit returned %v, want %v", err, shardErr)
	}
	if stagingArea.isCommitted {
		t.Fatal("a failed Commit marked the staging area committed")
	}
}
