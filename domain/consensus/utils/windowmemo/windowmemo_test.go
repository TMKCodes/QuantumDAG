package windowmemo

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

func hash(b byte) *externalapi.DomainHash {
	var array [externalapi.DomainHashSize]byte
	array[0] = b
	return externalapi.NewDomainHashFromByteArray(&array)
}

func ghostdagData(selectedParent *externalapi.DomainHash, blues, reds []*externalapi.DomainHash) *externalapi.BlockGHOSTDAGData {
	return externalapi.NewBlockGHOSTDAGData(0, nil, selectedParent, blues, reds, nil, 0)
}

// TestKeyDistinguishesWindowInputs pins that the key changes with the selected parent, with either merge
// set, and with where the merge set is split between blues and reds - each changes the window.
func TestKeyDistinguishesWindowInputs(t *testing.T) {
	a, b, c := hash(1), hash(2), hash(3)
	keys := map[string]string{
		"base":             Key(ghostdagData(a, []*externalapi.DomainHash{a, b}, []*externalapi.DomainHash{c})),
		"selected parent":  Key(ghostdagData(b, []*externalapi.DomainHash{a, b}, []*externalapi.DomainHash{c})),
		"blue moved":       Key(ghostdagData(a, []*externalapi.DomainHash{a}, []*externalapi.DomainHash{b, c})),
		"red dropped":      Key(ghostdagData(a, []*externalapi.DomainHash{a, b}, nil)),
		"blues reordered":  Key(ghostdagData(a, []*externalapi.DomainHash{b, a}, []*externalapi.DomainHash{c})),
		"nil parent, same": Key(ghostdagData(nil, []*externalapi.DomainHash{a, b}, []*externalapi.DomainHash{c})),
	}
	seen := map[string]string{}
	for name, key := range keys {
		if other, ok := seen[key]; ok {
			t.Fatalf("%q and %q share a key", name, other)
		}
		seen[key] = name
	}
	if Key(ghostdagData(a, []*externalapi.DomainHash{a, b}, []*externalapi.DomainHash{c})) != keys["base"] {
		t.Fatal("equal inputs gave different keys")
	}
}

// TestMemoKeepsTwoGenerations pins the bound: an entry survives one generation change, and is promoted
// when read, but not two without being read.
func TestMemoKeepsTwoGenerations(t *testing.T) {
	memo := New[int](2)
	memo.Add("a", 1)
	memo.Add("b", 2)
	memo.Add("c", 3) // "a" and "b" move to the previous generation
	if value, ok := memo.Get("a"); !ok || value != 1 {
		t.Fatalf("Get(a) = %d, %v after one generation change, want 1, true", value, ok)
	}
	memo.Add("d", 4) // "c" and the promoted "a" move to the previous generation; "b" is dropped
	if _, ok := memo.Get("b"); ok {
		t.Fatal("an entry not read for two generation changes is still held")
	}
	if value, ok := memo.Get("a"); !ok || value != 1 {
		t.Fatalf("Get(a) = %d, %v after its promotion, want 1, true", value, ok)
	}
}
