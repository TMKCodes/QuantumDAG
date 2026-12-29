package pebble

import (
	"encoding/binary"
	"math/rand"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cockroachdb/pebble"
)

// BenchmarkBlockIngest writes what syncing block bodies writes, as fast as the database takes it: per block
// one large incompressible value and a few hundred small ones, all under random keys, in one NoSync commit.
// It reports the ingest rate, the share of time writes were stalled, and the write amplification.
//
// It writes several GiB to QDAG_BENCH_DIR, or the temporary directory if that is not set. What it shows
// depends on the disk and the filesystem: run it where the node keeps its data, with the node stopped, as
//
//	go test ./infrastructure/db/database/pebble -run XXX -bench BlockIngest -benchtime 1x
func BenchmarkBlockIngest(b *testing.B) {
	separateValues := func(opts *pebble.Options) {
		opts.Experimental.ValueSeparationPolicy = func() pebble.ValueSeparationPolicy {
			return pebble.ValueSeparationPolicy{
				Enabled: true, MinimumSize: 4 << 10, MinimumLatencyTolerantSize: 4 << 10,
				MaxBlobReferenceDepth: 10, RewriteMinimumAge: 5 * time.Minute,
				GarbageRatioLowPriority: 0.2, GarbageRatioHighPriority: 0.5,
			}
		}
	}
	setSync := func(sstable, wal int) func(*pebble.Options) {
		return func(opts *pebble.Options) { opts.BytesPerSync, opts.WALBytesPerSync = sstable, wal }
	}
	for _, bc := range []struct {
		name    string
		changes []func(*pebble.Options)
	}{
		{"sst512K-wal1M", []func(*pebble.Options){setSync(512<<10, 1<<20)}},
		{"sst512K-wal8M", []func(*pebble.Options){setSync(512<<10, 8<<20)}},
		{"sst8M-wal1M", []func(*pebble.Options){setSync(8<<20, 1<<20)}},
		{"sst8M-wal8M", []func(*pebble.Options){setSync(8<<20, 8<<20)}},
		{"sst512K-wal1M-separated", []func(*pebble.Options){setSync(512<<10, 1<<20), separateValues}},
		{"sst8M-wal8M-separated", []func(*pebble.Options){setSync(8<<20, 8<<20), separateValues}},
	} {
		b.Run(bc.name, func(b *testing.B) {
			for range b.N {
				benchmarkBlockIngest(b, bc.changes)
			}
		})
	}
}

func benchmarkBlockIngest(b *testing.B, changes []func(*pebble.Options)) {
	const (
		totalBytes  = 2 << 30
		bodyBytes   = 256 << 10
		smallValues = 300
		smallBytes  = 100
		blockBytes  = bodyBytes + smallValues*(smallBytes+32)
	)
	dir, err := os.MkdirTemp(os.Getenv("QDAG_BENCH_DIR"), "block-ingest")
	if err != nil {
		b.Fatal(err)
	}
	defer os.RemoveAll(dir)

	opts := Options(256)
	defer opts.Cache.Unref()
	opts.DisableWAL = false
	for _, change := range changes {
		change(opts)
	}
	var stalledNanoseconds, stallBegan atomic.Int64
	opts.EventListener = &pebble.EventListener{
		WriteStallBegin: func(pebble.WriteStallBeginInfo) { stallBegan.Store(time.Now().UnixNano()) },
		WriteStallEnd:   func() { stalledNanoseconds.Add(time.Now().UnixNano() - stallBegan.Load()) },
	}
	db, err := pebble.Open(dir, opts)
	if err != nil {
		b.Fatal(err)
	}

	random := rand.New(rand.NewSource(1))
	noise := make([]byte, 64<<20)
	random.Read(noise)
	value := func(size int) []byte {
		offset := random.Intn(len(noise) - size)
		return noise[offset : offset+size]
	}
	key := make([]byte, 32)
	newKey := func() []byte {
		for i := 0; i < len(key); i += 8 {
			binary.LittleEndian.PutUint64(key[i:], random.Uint64())
		}
		return key
	}

	b.ResetTimer()
	start := time.Now()
	for written := 0; written < totalBytes; written += blockBytes {
		batch := db.NewBatch()
		if err := batch.Set(newKey(), value(bodyBytes), nil); err != nil {
			b.Fatal(err)
		}
		for range smallValues {
			if err := batch.Set(newKey(), value(smallBytes), nil); err != nil {
				b.Fatal(err)
			}
		}
		if err := batch.Commit(pebble.NoSync); err != nil {
			b.Fatal(err)
		}
		if err := batch.Close(); err != nil {
			b.Fatal(err)
		}
	}
	elapsed := time.Since(start)
	// Finish the work the ingest left behind, so that configurations that defer it are not favoured.
	if err := db.Flush(); err != nil {
		b.Fatal(err)
	}
	settled := time.Now().Add(time.Minute)
	for db.Metrics().Compact.NumInProgress > 0 && time.Now().Before(settled) {
		time.Sleep(50 * time.Millisecond)
	}
	total := time.Since(start)
	b.StopTimer()

	metrics := db.Metrics()
	var tableBytes uint64
	for _, level := range metrics.Levels {
		tableBytes += level.TableBytesFlushed + level.TableBytesCompacted + level.BlobBytesFlushed + level.BlobBytesCompacted
	}
	b.ReportMetric(float64(totalBytes>>20)/elapsed.Seconds(), "ingest-MiB/s")
	b.ReportMetric(100*float64(stalledNanoseconds.Load())/float64(elapsed), "%stalled")
	b.ReportMetric(total.Seconds(), "s-to-settle")
	b.ReportMetric(float64(metrics.WAL.BytesWritten+tableBytes)/float64(totalBytes), "write-amp")
	if err := db.Close(); err != nil {
		b.Fatal(err)
	}
}
