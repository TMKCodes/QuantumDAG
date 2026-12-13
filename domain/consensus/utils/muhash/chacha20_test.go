package muhash

import (
	"math/rand"
	"testing"

	"golang.org/x/crypto/blake2b"
	"golang.org/x/crypto/chacha20"
)

// referenceDataToElement is the element derivation as github.com/kaspanet/go-muhash wrote it, on
// golang.org/x/crypto's ChaCha20.
func referenceDataToElement(t testing.TB, data []byte) num3072 {
	blake, err := blake2b.New256([]byte("MuHashElement"))
	if err != nil {
		t.Fatal(err)
	}
	blake.Write(data)
	var hashed [HashSize]byte
	blake.Sum(hashed[:0])
	var zeros12 [12]byte
	stream, err := chacha20.NewUnauthenticatedCipher(hashed[:], zeros12[:])
	if err != nil {
		t.Fatal(err)
	}
	var elementBytes [elementByteSize]byte
	stream.XORKeyStream(elementBytes[:], elementBytes[:])
	var out num3072
	bytesToLimbs(&elementBytes, &out)
	return out
}

func TestChacha20ElementMatchesXCrypto(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewSource(3))
	for i := 0; i < 2000; i++ {
		var key [32]byte
		r.Read(key[:])
		if i == 0 {
			key = [32]byte{}
		}
		var zeros12 [12]byte
		stream, err := chacha20.NewUnauthenticatedCipher(key[:], zeros12[:])
		if err != nil {
			t.Fatal(err)
		}
		var elementBytes [elementByteSize]byte
		stream.XORKeyStream(elementBytes[:], elementBytes[:])
		var want, got num3072
		bytesToLimbs(&elementBytes, &want)
		chacha20Element(&key, &got)
		if got != want {
			t.Fatalf("key %x: keystream differs from x/crypto", key)
		}
	}
}

func TestDataToElementMatchesReference(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewSource(4))
	// Lengths around the blake2b block size (128) and the empty input, where a pooled keyed hasher
	// that was not reset properly would go wrong first.
	lengths := []int{0, 1, 31, 32, 33, 63, 64, 65, 127, 128, 129, 255, 256, 257, 1000}
	for i := 0; i < 500; i++ {
		lengths = append(lengths, r.Intn(400))
	}
	for _, n := range lengths {
		data := make([]byte, n)
		r.Read(data)
		var got num3072
		dataToElement(data, &got)
		if want := referenceDataToElement(t, data); got != want {
			t.Fatalf("%d-byte data %x: element differs from the reference derivation", n, data)
		}
	}
}

func TestNormalizeAfterNormalize(t *testing.T) {
	t.Parallel()
	m := NewMuHash()
	m.Add([]byte("a"))
	m.Remove([]byte("b"))
	first := *m.Serialize()
	if m.denominator != oneNum3072() {
		t.Fatal("Serialize left a denominator other than one")
	}
	if second := *m.Serialize(); second != first {
		t.Fatalf("serializing twice gave %s then %s", first, second)
	}
	if m.Finalize() != m.Clone().Finalize() {
		t.Fatal("Finalize changed the set")
	}
}

func BenchmarkDataToElement(b *testing.B) {
	data := make([]byte, 100)
	var out num3072
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dataToElement(data, &out)
	}
}

func BenchmarkDataToElementReference(b *testing.B) {
	data := make([]byte, 100)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		referenceDataToElement(b, data)
	}
}
