package pebble

import "testing"

// TestDatabaseFormatIsPinned pins the format the node writes. Format 24 is the newest one pebble v2.1.7 opens, so
// raising it means that no build with that release can open the database again. Do that on purpose, not because
// the dependency moved.
func TestDatabaseFormatIsPinned(t *testing.T) {
	db, err := OpenPebbleDB(t.TempDir(), 8)
	if err != nil {
		t.Fatalf("OpenPebbleDB: %+v", err)
	}
	defer db.Close()
	if format := db.db.FormatMajorVersion(); format != 24 {
		t.Fatalf("the database has format %d, want 24", format)
	}
}
