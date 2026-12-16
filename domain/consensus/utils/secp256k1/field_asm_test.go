//go:build (amd64 || arm64) && gc

package secp256k1

import (
	"math/rand"
	"testing"
)

func TestFeMulInnerAsmMatchesGo(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	const limbMask = uint64(1<<56 - 8)
	const topLimbMask = uint64(1<<52 - 8)

	for i := 0; i < 10000; i++ {
		a, b := [5]uint64{}, [5]uint64{}
		for j := 0; j < 4; j++ {
			a[j] = rng.Uint64() & limbMask
			b[j] = rng.Uint64() & limbMask
		}
		a[4] = rng.Uint64() & topLimbMask
		b[4] = rng.Uint64() & topLimbMask

		want, got := [5]uint64{}, [5]uint64{}
		feMulInnerGo(&want, &a, &b)
		feMulInner(&got, &a, &b)
		if got != want {
			t.Fatalf("multiplication mismatch at iteration %d: got %x, want %x", i, got, want)
		}
	}
}

func TestFeMulInnerAsmSupportsAliasing(t *testing.T) {
	a := [5]uint64{0x123456789, 0xabcdef012345, 0x123456789abc, 0xfedcba987654, 0x123456789}
	b := [5]uint64{0xfedcba9876, 0x123456789abc, 0xabcdef012345, 0x9876543210, 0x123456789}

	for _, alias := range []string{"a", "b"} {
		goResult, asmResult := a, a
		input := b
		if alias == "a" {
			feMulInnerGo(&goResult, &goResult, &input)
			feMulInner(&asmResult, &asmResult, &input)
		} else {
			input = a
			feMulInnerGo(&goResult, &input, &goResult)
			feMulInner(&asmResult, &input, &asmResult)
		}
		if asmResult != goResult {
			t.Fatalf("multiplication mismatch when result aliases %s: got %x, want %x", alias, asmResult, goResult)
		}
	}
}

func TestFeSqrInnerAsmMatchesGo(t *testing.T) {
	rng := rand.New(rand.NewSource(84))
	const limbMask = uint64(1<<56 - 8)
	const topLimbMask = uint64(1<<52 - 8)

	for i := 0; i < 10000; i++ {
		a := [5]uint64{}
		for j := 0; j < 4; j++ {
			a[j] = rng.Uint64() & limbMask
		}
		a[4] = rng.Uint64() & topLimbMask

		want, got := [5]uint64{}, [5]uint64{}
		feSqrInnerGo(&want, &a)
		feSqrInner(&got, &a)
		if got != want {
			t.Fatalf("squaring mismatch at iteration %d: got %x, want %x", i, got, want)
		}
	}
}

func TestFeSqrInnerAsmSupportsAliasing(t *testing.T) {
	got := [5]uint64{0x123456789, 0xabcdef012345, 0x123456789abc, 0xfedcba987654, 0x123456789}
	want := got
	feSqrInnerGo(&want, &want)
	feSqrInner(&got, &got)
	if got != want {
		t.Fatalf("squaring mismatch when result aliases input: got %x, want %x", got, want)
	}
}
