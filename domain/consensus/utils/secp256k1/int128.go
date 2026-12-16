package secp256k1

import "math/bits"

// u128 stands in for the C code's uint128_t.
type u128 struct {
	hi, lo uint64
}

func mulU128(a, b uint64) u128 {
	hi, lo := bits.Mul64(a, b)
	return u128{hi, lo}
}

func sumMul2(a0, b0, a1, b1 uint64) u128 {
	hi0, lo0 := bits.Mul64(a0, b0)
	hi1, lo1 := bits.Mul64(a1, b1)
	lo, carry := bits.Add64(lo0, lo1, 0)
	hi, _ := bits.Add64(hi0, hi1, carry)
	return u128{hi, lo}
}

func sumMul3(a0, b0, a1, b1, a2, b2 uint64) u128 {
	hi0, lo0 := bits.Mul64(a0, b0)
	hi1, lo1 := bits.Mul64(a1, b1)
	hi2, lo2 := bits.Mul64(a2, b2)

	lo01, carry01 := bits.Add64(lo0, lo1, 0)
	lo, carry := bits.Add64(lo01, lo2, 0)
	hi01, _ := bits.Add64(hi0, hi1, 0)
	hi, _ := bits.Add64(hi01, hi2, 0)
	hi, _ = bits.Add64(hi, carry01+carry, 0)
	return u128{hi, lo}
}

// sumMul4 groups independent products before propagating their carries.
func sumMul4(a0, b0, a1, b1, a2, b2, a3, b3 uint64) u128 {
	hi0, lo0 := bits.Mul64(a0, b0)
	hi1, lo1 := bits.Mul64(a1, b1)
	hi2, lo2 := bits.Mul64(a2, b2)
	hi3, lo3 := bits.Mul64(a3, b3)

	lo01, carry01 := bits.Add64(lo0, lo1, 0)
	lo23, carry23 := bits.Add64(lo2, lo3, 0)
	lo, carry := bits.Add64(lo01, lo23, 0)

	hi01, _ := bits.Add64(hi0, hi1, 0)
	hi23, _ := bits.Add64(hi2, hi3, 0)
	hi, _ := bits.Add64(hi01, hi23, 0)
	hi, _ = bits.Add64(hi, carry01+carry23+carry, 0)

	return u128{hi, lo}
}

// addMul returns x + a*b.
func (x u128) addMul(a, b uint64) u128 {
	hi, lo := bits.Mul64(a, b)
	lo, carry := bits.Add64(x.lo, lo, 0)
	hi, _ = bits.Add64(x.hi, hi, carry)
	return u128{hi, lo}
}

// add64 returns x + a.
func (x u128) add64(a uint64) u128 {
	lo, carry := bits.Add64(x.lo, a, 0)
	return u128{x.hi + carry, lo}
}

func (x u128) add(y u128) u128 {
	lo, carry := bits.Add64(x.lo, y.lo, 0)
	hi, _ := bits.Add64(x.hi, y.hi, carry)
	return u128{hi, lo}
}

// rsh52 returns x >> 52.
func (x u128) rsh52() u128 {
	return u128{x.hi >> 52, x.lo>>52 | x.hi<<12}
}

// rsh64 returns x >> 64.
func (x u128) rsh64() u128 {
	return u128{0, x.hi}
}

// i128 stands in for the C code's int128_t, in two's complement.
type i128 struct {
	hi, lo uint64
}

// mulI128 returns a*b as a signed 128-bit product. It is constant time.
func mulI128(a, b int64) i128 {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	// The unsigned product of the two's complement encodings is off by 2^64*b when a < 0 and by
	// 2^64*a when b < 0.
	hi -= uint64(a>>63) & uint64(b)
	hi -= uint64(b>>63) & uint64(a)
	return i128{hi, lo}
}

// addMul returns x + a*b.
func (x i128) addMul(a, b int64) i128 {
	p := mulI128(a, b)
	lo, carry := bits.Add64(x.lo, p.lo, 0)
	hi, _ := bits.Add64(x.hi, p.hi, carry)
	return i128{hi, lo}
}

// sar62 returns x >> 62, an arithmetic (sign-extending) shift.
func (x i128) sar62() i128 {
	return i128{uint64(int64(x.hi) >> 62), x.lo>>62 | x.hi<<2}
}

// low returns the low 64 bits of x, as the C cast (int64_t)x does.
func (x i128) low() int64 {
	return int64(x.lo)
}
