//go:build cgo

package muhash

import (
	"math/rand"
	"strconv"
	"testing"

	cmuhash "github.com/kaspanet/go-muhash"
)

// This file compares the package against github.com/kaspanet/go-muhash, the cgo implementation
// the node used before, which needs cgo to build.

type muhashPair struct {
	pure *MuHash
	cgo  *cmuhash.MuHash
}

func newMuhashPair() muhashPair {
	return muhashPair{pure: NewMuHash(), cgo: cmuhash.NewMuHash()}
}

func (p muhashPair) check(t *testing.T, context string) {
	t.Helper()
	pureSer, cgoSer := p.pure.Clone().Serialize(), p.cgo.Clone().Serialize()
	if [SerializedMuHashSize]byte(*pureSer) != [cmuhash.SerializedMuHashSize]byte(*cgoSer) {
		t.Fatalf("%s: serialized %s, the cgo package %s", context, pureSer, cgoSer)
	}
	pureHash, cgoHash := p.pure.Clone().Finalize(), p.cgo.Clone().Finalize()
	if [HashSize]byte(pureHash) != [cmuhash.HashSize]byte(cgoHash) {
		t.Fatalf("%s: finalized %s, the cgo package %s", context, pureHash, cgoHash)
	}
}

func TestMatchesCgoMuHash(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewSource(42))
	randomData := func() []byte {
		b := make([]byte, r.Intn(200))
		r.Read(b)
		return b
	}

	pairs := []muhashPair{newMuhashPair(), newMuhashPair(), newMuhashPair()}
	for step := 0; step < 3000; step++ {
		p := pairs[r.Intn(len(pairs))]
		switch op := r.Intn(10); {
		case op < 4:
			data := randomData()
			p.pure.Add(data)
			p.cgo.Add(data)
		case op < 7:
			data := randomData()
			p.pure.Remove(data)
			p.cgo.Remove(data)
		case op < 8:
			other := pairs[r.Intn(len(pairs))]
			p.pure.Combine(other.pure)
			p.cgo.Combine(other.cgo)
		case op < 9:
			// Serialize normalizes in place; both must keep working afterwards.
			p.pure.Serialize()
			p.cgo.Serialize()
		default:
			// Round-trip the pure serialization through both deserializers.
			ser := p.pure.Clone().Serialize()
			pure, err := DeserializeMuHash(ser)
			if err != nil {
				t.Fatalf("step %d: deserializing: %v", step, err)
			}
			cgoSer := cmuhash.SerializedMuHash(*ser)
			c, err := cmuhash.DeserializeMuHash(&cgoSer)
			if err != nil {
				t.Fatalf("step %d: the cgo package rejected %s: %v", step, ser, err)
			}
			p.pure, p.cgo = pure, c
		}
		if step%50 == 0 {
			for i, q := range pairs {
				q.check(t, "step "+strconv.Itoa(step)+" set "+strconv.Itoa(i))
			}
		}
	}
	for i, q := range pairs {
		q.check(t, "end set "+strconv.Itoa(i))
	}
}

// TestMatchesCgoMuHashDeserialize checks that both packages accept and reject the same
// serializations, near the modulus included.
func TestMatchesCgoMuHashDeserialize(t *testing.T) {
	t.Parallel()
	be := prime.Bytes()
	var p SerializedMuHash
	for i := range be {
		p[i] = be[len(be)-1-i]
	}
	cases := []SerializedMuHash{{}, {1}, p}
	for _, delta := range []byte{1, 2, 0x10, 0xff} {
		below, above := p, p
		below[0] -= delta
		above[0] += delta
		cases = append(cases, below, above)
	}
	var max SerializedMuHash
	for i := range max {
		max[i] = 0xff
	}
	cases = append(cases, max)

	for _, c := range cases {
		pure, pureErr := DeserializeMuHash(&c)
		cgoSer := cmuhash.SerializedMuHash(c)
		cgo, cgoErr := cmuhash.DeserializeMuHash(&cgoSer)
		if (pureErr == nil) != (cgoErr == nil) {
			t.Fatalf("%s: error %v, the cgo package %v", c.String()[:16], pureErr, cgoErr)
		}
		if pureErr == nil {
			pure.Add([]byte("x"))
			cgo.Add([]byte("x"))
			muhashPair{pure, cgo}.check(t, "deserialized "+c.String()[:16])
		}
	}
}

func FuzzMatchesCgoMuHash(f *testing.F) {
	f.Add([]byte("a"), []byte("b"), uint8(0))
	f.Fuzz(func(t *testing.T, a, b []byte, ops uint8) {
		p := newMuhashPair()
		for i := 0; i < 8; i++ {
			data := a
			if i%2 == 1 {
				data = b
			}
			if ops&(1<<i) != 0 {
				p.pure.Remove(data)
				p.cgo.Remove(data)
			} else {
				p.pure.Add(data)
				p.cgo.Add(data)
			}
		}
		p.check(t, "fuzz")
	})
}
