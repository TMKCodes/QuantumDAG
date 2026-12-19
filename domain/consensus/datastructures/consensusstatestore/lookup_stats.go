package consensusstatestore

import (
	"sync/atomic"
	"time"
)

// Counters of single-outpoint lookups in virtual's UTXO set, shared by every consensus instance in
// the process. They are diagnostics only: nothing reads them but the block logger, which takes and
// resets them each time it logs. They separate what the cache answers from what reaches the
// database, and among those the coins the database does not hold, which are never cached and so
// cost a database lookup every time they are asked for.
var (
	lookupCacheHits     atomic.Int64
	lookupDBFound       atomic.Int64
	lookupDBNotFound    atomic.Int64
	lookupDBNanoseconds atomic.Int64
)

// VirtualUTXOLookupStats counts virtual UTXO set lookups since the previous TakeVirtualUTXOLookupStats.
type VirtualUTXOLookupStats struct {
	CacheHits  int64
	DBFound    int64
	DBNotFound int64
	// DBTime is the time spent in database reads, summed over every goroutine that made one, so it
	// can exceed the wall time when lookups run in parallel.
	DBTime time.Duration
}

// TakeVirtualUTXOLookupStats returns the lookup counts since the previous call and resets them.
func TakeVirtualUTXOLookupStats() VirtualUTXOLookupStats {
	return VirtualUTXOLookupStats{
		CacheHits:  lookupCacheHits.Swap(0),
		DBFound:    lookupDBFound.Swap(0),
		DBNotFound: lookupDBNotFound.Swap(0),
		DBTime:     time.Duration(lookupDBNanoseconds.Swap(0)),
	}
}
