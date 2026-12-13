package muhash

import (
	"math/big"
	"math/bits"
)

const (
	// limbs is the number of 64-bit words in a num3072.
	limbs = elementByteSize / 8

	// primeDiff is 2^3072 - p, so 2^3072 ≡ primeDiff (mod p).
	primeDiff = 1103717

	maxLimb = ^uint64(0)
)

// prime is p = 2^3072 - 1103717, the largest 3072-bit safe prime, the modulus of the MuHash group.
var prime = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 3072), big.NewInt(primeDiff))

// num3072 is an integer modulo p in little-endian 64-bit limbs. Its value may lie anywhere in
// [0, 2^3072); it is reduced to [0, p) only where a canonical value is needed (normalize,
// inverse). The limb size is fixed at 64 bits on every platform: Go's bits.Mul64 and
// bits.Add64 are exact everywhere, so the serialized bytes do not depend on GOARCH.
type num3072 [limbs]uint64

func oneNum3072() num3072 {
	return num3072{1}
}

// isOverflow reports whether x >= p, which is only possible when every limb above the lowest
// is all ones and the lowest is above 2^64 - 1 - primeDiff.
func (x *num3072) isOverflow() bool {
	if x[0] <= maxLimb-primeDiff {
		return false
	}
	for i := 1; i < limbs; i++ {
		if x[i] != maxLimb {
			return false
		}
	}
	return true
}

// fullReduce sets x to x - p, computed as x + primeDiff mod 2^3072. Callers use it only when
// x >= p, or when x's true value had a carry out of 2^3072, so it lands in the same class mod p.
func (x *num3072) fullReduce() {
	low, high := uint64(primeDiff), uint64(0)
	for i := 0; i < limbs; i++ {
		low, high = addnextract2(low, high, x[i], &x[i])
	}
}

// addnextract2 adds a to [low,high], stores the lowest limb in *n, and returns [low,high] shifted
// down one limb.
func addnextract2(low, high, a uint64, n *uint64) (uint64, uint64) {
	var carry uint64
	low, carry = bits.Add64(low, a, 0)
	high, carry = bits.Add64(high, 0, carry)
	*n = low
	return high, carry
}

// muladd3 adds a*b to the 192-bit accumulator [c0,c1,c2].
func muladd3(c0, c1, c2, a, b uint64) (uint64, uint64, uint64) {
	hi, lo := bits.Mul64(a, b)
	var carry uint64
	c0, carry = bits.Add64(c0, lo, 0)
	c1, carry = bits.Add64(c1, hi, carry)
	// An Add64 rather than c2 + carry keeps the carry in the flags (ADC) instead of
	// materializing it (SETCS, MOVZX, ADD): about a sixth of mul's time.
	c2, _ = bits.Add64(c2, 0, carry)
	return c0, c1, c2
}

// mul sets x to x*y mod p, with the result in [0, 2^3072) but not necessarily below p. x and y
// may be the same number. It is the product-scanning multiplication with interleaved reduction
// of Bitcoin Core's MuHash (and of the C code in github.com/kaspanet/go-muhash): column N+j of the
// 6144-bit product is folded into column j by multiplying it by primeDiff, since
// 2^3072 ≡ primeDiff (mod p).
func (x *num3072) mul(y *num3072) {
	var c0, c1, c2 uint64
	var tmp num3072

	// yr is y reversed, so that every column of the product pairs x[a:b] with yr[c:d] element by
	// element, which lets the compiler drop the bounds checks in the inner loops. It is a copy, so
	// x may be y.
	var yr num3072
	for i := range yr {
		yr[i] = y[limbs-1-i]
	}

	// Compute limbs 0..N-2 of x*y into tmp, including one reduction.
	for j := 0; j < limbs-1; j++ {
		// [l0,l1,l2] = column N+j of the product: sum over i in [j+1, N) of x[i]*y[N+j-i],
		// where y[N+j-i] is yr[i-j-1].
		xs := x[j+1:]
		ys := yr[:len(xs)]
		l1, l0 := bits.Mul64(xs[0], ys[0])
		var l2 uint64
		for i := 1; i < len(xs); i++ {
			l0, l1, l2 = muladd3(l0, l1, l2, xs[i], ys[i])
		}

		// [c0,c1,c2] += primeDiff * [l0,l1,l2]. c2 is zero here.
		hi0, lo0 := bits.Mul64(l0, primeDiff)
		var carry uint64
		c0, carry = bits.Add64(c0, lo0, 0)
		hi0 += carry
		hi1, lo1 := bits.Mul64(l1, primeDiff)
		c1, carry = bits.Add64(c1, lo1, 0)
		hi1 += carry
		c1, carry = bits.Add64(c1, hi0, 0)
		hi1 += carry
		c2 = hi1 + l2*primeDiff

		// [c0,c1,c2] += column j of the product: sum over i in [0, j] of x[i]*y[j-i], where
		// y[j-i] is yr[N-1-j+i].
		xs = x[:j+1]
		ys = yr[limbs-1-j:]
		ys = ys[:len(xs)]
		for i := range xs {
			c0, c1, c2 = muladd3(c0, c1, c2, xs[i], ys[i])
		}

		tmp[j], c0, c1, c2 = c0, c1, c2, 0
	}

	// Compute limb N-1 of x*y into tmp.
	if c2 != 0 {
		panic("muhash: carry out of the reduced product")
	}
	for i := 0; i < limbs; i++ {
		c0, c1, c2 = muladd3(c0, c1, c2, x[i], yr[i])
	}
	tmp[limbs-1], c0, c1 = c0, c1, c2

	// Perform a second reduction: [c0,c1] *= primeDiff, then add it to tmp.
	hi, lo := bits.Mul64(c0, primeDiff)
	c0 = lo
	c1 = hi + c1*primeDiff
	for j := 0; j < limbs; j++ {
		c0, c1 = addnextract2(c0, c1, tmp[j], &x[j])
	}

	if c1 != 0 || c0 > 1 {
		panic("muhash: carry out of the second reduction")
	}

	// Perform up to two more reductions: if x is at least p, or if the sum carried out of 2^3072.
	if x.isOverflow() {
		x.fullReduce()
	}
	if c0 != 0 {
		x.fullReduce()
	}
}

// canonicalize reduces x into [0, p).
func (x *num3072) canonicalize() {
	if x.isOverflow() {
		x.fullReduce()
	}
}

// inverse returns x^-1 mod p, or zero when x ≡ 0 (mod p), the only value without an inverse.
func (x *num3072) inverse() num3072 {
	c := *x
	c.canonicalize()
	n := c.toBig()
	var res num3072
	if n.ModInverse(n, prime) == nil {
		return res
	}
	res.setBig(n)
	return res
}

// divide sets x to x/y mod p, reduced into [0, p).
func (x *num3072) divide(y *num3072) {
	inv := y.inverse()
	x.canonicalize()
	x.mul(&inv)
	x.canonicalize()
}

func (x *num3072) toBig() *big.Int {
	words := make([]big.Word, limbs*64/bits.UintSize)
	for i, limb := range x {
		if bits.UintSize == 64 {
			words[i] = big.Word(limb)
		} else {
			words[2*i] = big.Word(uint32(limb))
			words[2*i+1] = big.Word(limb >> 32)
		}
	}
	return new(big.Int).SetBits(words)
}

// setBig sets x to n, which must be in [0, 2^3072).
func (x *num3072) setBig(n *big.Int) {
	*x = num3072{}
	for i, word := range n.Bits() {
		if bits.UintSize == 64 {
			x[i] = uint64(word)
		} else {
			x[i/2] |= uint64(word) << (32 * (i % 2))
		}
	}
}
