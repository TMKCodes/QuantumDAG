package pebble

import (
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database"
	"github.com/pkg/errors"
)

// TestGetMissIsCheapAndStillNotFound pins what Get returns for a missing key: an error that errors.Is and
// database.IsNotFoundError recognize as database.ErrNotFound, whose message names the key, and which costs about
// one allocation. The UTXO index looks up every coin a block creates, so at 2,500 tx/s most of its reads miss, and
// the errors.Wrapf this replaced captured a stack trace and formatted the key for each of them.
func TestGetMissIsCheapAndStillNotFound(t *testing.T) {
	db, err := NewPebbleDB(t.TempDir(), 8)
	if err != nil {
		t.Fatalf("NewPebbleDB: %s", err)
	}
	defer db.Close()
	key := database.MakeBucket([]byte("bucket")).Key([]byte("missing"))

	_, err = db.Get(key)
	if !errors.Is(err, database.ErrNotFound) || !database.IsNotFoundError(err) {
		t.Fatalf("Get of a missing key returned %v, which is not database.ErrNotFound", err)
	}
	if message := err.Error(); !strings.Contains(message, key.String()) || !strings.HasSuffix(message, "not found") {
		t.Fatalf("Get of a missing key returned the message %q", message)
	}
	wrapped := errors.Wrap(err, "outer")
	if !database.IsNotFoundError(wrapped) {
		t.Fatalf("a wrapped miss is not recognized as not found")
	}

	allocs := testing.AllocsPerRun(1000, func() {
		_, _ = db.Get(key)
	})
	t.Logf("a missed Get allocates %.1f times", allocs)
	if allocs > 2 {
		t.Fatalf("a missed Get allocates %.1f times, want at most 2", allocs)
	}
}
