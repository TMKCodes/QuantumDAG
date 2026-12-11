package pebble

import (
	"errors"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database"
)

func TestPP42JournalAdmissionRejectsDisabledWALBeforeWrites(t *testing.T) {
	t.Setenv("QDAG_TEST_MODE", "1")
	db, err := OpenPebbleDB(t.TempDir(), 8)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// The generic capability must remain usable, while the durable worker refuses.
	snapshot, err := db.NewSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := snapshot.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckPruningJournalAdmission(); !errors.Is(err, database.ErrJournalRequiresWAL) {
		t.Fatalf("WAL-disabled journal admitted: %v", err)
	}
}
