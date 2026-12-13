package muhash

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math/rand"
	"testing"
)

// The vectors are github.com/kaspanet/go-muhash's, which the network's MuHash commitments were
// computed with.
var testVectors = []struct {
	dataElementHex string
	multisetHash   string
	cumulativeHash string
}{
	{
		"982051fd1e4ba744bbbe680e1fee14677ba1a3c3540bf7b1cdb606e857233e0e00000000010000000100f2052a0100000043410496b538e853519c726a2c91e61ec11600ae1390813a627c66fb8be7947be63c52da7589379515d4e0a604f8141781e62294721166bf621e73a82cbf2342c858eeac",
		"2c379620fdf4ec0ac253cbe4ba82c2bbdc0fedac7fe0e452957d93757bbff5c1",
		"2c379620fdf4ec0ac253cbe4ba82c2bbdc0fedac7fe0e452957d93757bbff5c1",
	},
	{
		"d5fdcc541e25de1c7a5addedf24858b8bb665c9f36ef744ee42c316022c90f9b00000000020000000100f2052a010000004341047211a824f55b505228e4c3d5194c1fcfaa15a456abdf37f9b9d97a4040afc073dee6c89064984f03385237d92167c13e236446b417ab79a0fcae412ae3316b77ac",
		"668bb292ef152c54db0f5714bf45ff8da7b1d41c0c5026ad655b2f9e1be67e21",
		"b15bd1124a6b52e64eda3c3023c587e455a79e748c8c954dd7411d0dbd973863",
	},
	{
		"44f672226090d85db9a9f2fbfe5f0f9609b387af7be5b7fbb7a1767c831c9e9900000000030000000100f2052a0100000043410494b9d3e76c5b1629ecf97fff95d7a4bbdac87cc26099ada28066c6ff1eb9191223cd897194a08d0c2726c5747f1db49e8cf90e75dc3e3550ae9b30086f3cd5aaac",
		"f40b20bdc43ef2f01a173b767cb9c6b8db5602eb535fcb9827385f9b0e3afaf4",
		"e69c6e050410761648ce6276a81c8044b9efb1715ea6f6fb9f8cf7a8c1e80396",
	},
}

func mustDecodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("decoding %q: %v", s, err)
	}
	return b
}

func mustHash(t *testing.T, s string) Hash {
	t.Helper()
	var h Hash
	if err := h.SetBytes(mustDecodeHex(t, s)); err != nil {
		t.Fatal(err)
	}
	return h
}

func elementFromByte(i byte) []byte {
	out := [32]byte{i}
	return out[:]
}

func TestEmptyMuHashHash(t *testing.T) {
	t.Parallel()
	if got := NewMuHash().Finalize(); got != EmptyMuHashHash {
		t.Fatalf("empty MuHash finalized to %s, expected %s", got, EmptyMuHashHash)
	}
}

func TestVectorsMuHashAddRemove(t *testing.T) {
	t.Parallel()
	m := NewMuHash()
	for i, test := range testVectors {
		data := mustDecodeHex(t, test.dataElementHex)

		single := NewMuHash()
		single.Add(data)
		if got, want := single.Finalize(), mustHash(t, test.multisetHash); got != want {
			t.Errorf("vector %d: single-element hash %s, expected %s", i, got, want)
		}

		m.Add(data)
		if got, want := m.Finalize(), mustHash(t, test.cumulativeHash); got != want {
			t.Errorf("vector %d: cumulative hash %s, expected %s", i, got, want)
		}
	}
	for i := len(testVectors) - 1; i > 0; i-- {
		m.Remove(mustDecodeHex(t, testVectors[i].dataElementHex))
		if got, want := m.Finalize(), mustHash(t, testVectors[i-1].cumulativeHash); got != want {
			t.Errorf("after removing vector %d: hash %s, expected %s", i, got, want)
		}
	}
}

func TestVectorsMuHashCombine(t *testing.T) {
	t.Parallel()
	added, removed := NewMuHash(), NewMuHash()
	for _, test := range testVectors {
		added.Add(mustDecodeHex(t, test.dataElementHex))
		removed.Remove(mustDecodeHex(t, test.dataElementHex))
	}
	added.Combine(removed)
	if got := added.Finalize(); got != EmptyMuHashHash {
		t.Fatalf("combining a set with its removal gave %s, expected the empty hash", got)
	}

	// Removing before adding gives the same result as adding before removing.
	m1, m2 := NewMuHash(), NewMuHash()
	m1.Remove(mustDecodeHex(t, testVectors[0].dataElementHex))
	for _, test := range testVectors[1:] {
		m1.Add(mustDecodeHex(t, test.dataElementHex))
		m2.Add(mustDecodeHex(t, test.dataElementHex))
	}
	m2.Remove(mustDecodeHex(t, testVectors[0].dataElementHex))
	if h1, h2 := m1.Finalize(), m2.Finalize(); h1 != h2 {
		t.Fatalf("order changed the hash: %s != %s", h1, h2)
	}
}

func TestNewPreComputed(t *testing.T) {
	t.Parallel()
	const expected = "b557f7cfc13cf9abc31374832715e7bff2cf5859897523337a0ead9dde012974"
	acc := NewMuHash()
	acc.Add(elementFromByte(0))
	acc.Add(elementFromByte(1))
	acc.Remove(elementFromByte(2))
	if got := acc.Finalize().String(); got != expected {
		t.Fatalf("got %s, expected %s", got, expected)
	}
}

func TestMuHashSerialize(t *testing.T) {
	t.Parallel()
	expected := mustDecodeHex(t, "320549a6c6d21fca2540dbde399e795943bcd349d9fbfab287c427fa7aca38e492e9f9104409ff9e9854a8927951b53c608d721a7f8ca45a57bb1804bb97875b09f9677c5b3748ca2bf1c4f3c9ed8d9ea67db91ac9e850480307f89874942cfa6ca7af3d809f30941cf7169e2882299a5db8c7b100aad49f3de983f31011f684721f9b2519616b0b6411173d0cdab081ad94dd06989d706a5a05d700858529f1d9ed06ca6afcc4f4d18ddcec28dddb7ade601bbd3c45967c1d4ecef992b3bf0bbbb230727f9b4a898c6db658c078478dc55db2b3fefca7fbf54d70bad81eef93a84359600e66a5bba3e8334d7586a0fe59c939714c896365e9232ed57c26f70c7dcbdc367244f2c06bd8e28c424e41a6ff040259f7b8cc913669d2d1c3f83fcfc7dafd5c96bed4d81779120e1b23bfcb32ee0abec02fd2643a26c967c73b204825dd685778de3d906b6b721b9858e87161b84574113bf597638ca7552f1c33c68ce9155cd34f0144d9832513056b33db8d6d9bc4b7941071e38dcad7bf32f1f4")
	check := NewMuHash()
	check.Add(elementFromByte(1))
	check.Add(elementFromByte(2))
	serialized := check.Serialize()
	if !bytes.Equal(expected, serialized[:]) {
		t.Fatalf("serialized %s, expected %x", serialized, expected)
	}

	deserialized, err := DeserializeMuHash(serialized)
	if err != nil {
		t.Fatalf("deserializing: %v", err)
	}
	if got, want := deserialized.Finalize(), check.Finalize(); got != want {
		t.Fatalf("deserialized hash %s, expected %s", got, want)
	}

	var overflow SerializedMuHash
	for i := range overflow {
		overflow[i] = 0xff
	}
	if _, err := DeserializeMuHash(&overflow); !errors.Is(err, errOverflow) {
		t.Fatalf("expected %v, got %v", errOverflow, err)
	}

	zeroed := NewMuHash()
	zeroed.numerator.mul(&num3072{}) // multiply by zero
	if got := zeroed.Serialize(); *got != (SerializedMuHash{}) {
		t.Fatalf("a zero MuHash serialized to %s", got)
	}
	if _, err := DeserializeMuHash(&SerializedMuHash{}); err != nil {
		t.Fatalf("deserializing zero: %v", err)
	}
}

func TestDeserializeMuHashRejectsTheModulus(t *testing.T) {
	t.Parallel()
	var data SerializedMuHash
	be := prime.Bytes()
	for i := range be {
		data[i] = be[len(be)-1-i] // little endian
	}
	if _, err := DeserializeMuHash(&data); err == nil {
		t.Fatal("deserialized p itself")
	}
	data[0]--
	if _, err := DeserializeMuHash(&data); err != nil {
		t.Fatalf("p-1 is in the field: %v", err)
	}
}

func TestMuHashReset(t *testing.T) {
	t.Parallel()
	set := NewMuHash()
	set.Add([]byte("data"))
	if set.Finalize() == EmptyMuHashHash {
		t.Fatal("a non-empty set hashed as empty")
	}
	set.Reset()
	if got := set.Finalize(); got != EmptyMuHashHash {
		t.Fatalf("a reset set hashed to %s", got)
	}
}

func TestMuHashAddRemoveRandom(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewSource(1))
	var list [1024][100]byte
	set := NewMuHash()
	for i := range list {
		r.Read(list[i][:])
		set.Add(list[i][:])
	}
	clone := set.Clone()
	if clone.Finalize() == EmptyMuHashHash {
		t.Fatal("a non-empty set hashed as empty")
	}
	for i := range list {
		set.Remove(list[i][:])
	}
	if got := set.Finalize(); got != EmptyMuHashHash {
		t.Fatalf("removing every element left %s", got)
	}
}

func BenchmarkMuHashAdd(b *testing.B) {
	set := NewMuHash()
	data := bytes.Repeat([]byte{0xff}, 100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		set.Add(data)
	}
}

func BenchmarkMuHashFinalize(b *testing.B) {
	r := rand.New(rand.NewSource(0))
	set := MuHash{numerator: randomNum3072(r), denominator: randomNum3072(r)}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		set.Clone().Finalize()
	}
}
