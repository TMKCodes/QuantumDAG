package secp256k1

import "math/bits"

// This file ports libsecp256k1's scalar arithmetic (scalar_4x64_impl.h, portable branch, and
// scalar_impl.h). A scalar is an integer modulo the group order
// n = FFFFFFFF FFFFFFFF FFFFFFFF FFFFFFFE BAAEDCE6 AF48A03B BFD25E8C D0364141, in 4 little-endian
// 64-bit limbs, always fully reduced.

// scalar is secp256k1_scalar.
type scalar struct {
	d [4]uint64
}

// Limbs of the secp256k1 order.
const (
	scN0 = 0xBFD25E8CD0364141
	scN1 = 0xBAAEDCE6AF48A03B
	scN2 = 0xFFFFFFFFFFFFFFFE
	scN3 = 0xFFFFFFFFFFFFFFFF

	// Limbs of 2^256 minus the secp256k1 order.
	scNC0 = ^uint64(scN0) + 1
	scNC1 = ^uint64(scN1)
	scNC2 = 1

	// Limbs of half the secp256k1 order.
	scNH0 = 0xDFE92F46681B20A0
	scNH1 = 0x5D576E7357A4501D
	scNH2 = 0xFFFFFFFFFFFFFFFF
	scNH3 = 0x7FFFFFFFFFFFFFFF
)

// scalarConst is SECP256K1_SCALAR_CONST: 8 32-bit words, most significant first.
func scalarConst(d7, d6, d5, d4, d3, d2, d1, d0 uint32) scalar {
	return scalar{d: [4]uint64{
		uint64(d1)<<32 | uint64(d0),
		uint64(d3)<<32 | uint64(d2),
		uint64(d5)<<32 | uint64(d4),
		uint64(d7)<<32 | uint64(d6),
	}}
}

var scalarOne = scalar{d: [4]uint64{1, 0, 0, 0}}

func (r *scalar) clear() {
	r.d = [4]uint64{}
}

func (r *scalar) setInt(v uint32) {
	r.d = [4]uint64{uint64(v), 0, 0, 0}
}

// getBits is secp256k1_scalar_get_bits: count bits (< 64) at offset, which must not cross a limb.
func (a *scalar) getBits(offset, count uint) uint64 {
	return (a.d[offset>>6] >> (offset & 0x3F)) & ((uint64(1) << count) - 1)
}

// getBitsVar is secp256k1_scalar_get_bits_var: count bits (< 64) at offset.
func (a *scalar) getBitsVar(offset, count uint) uint64 {
	if (offset+count-1)>>6 == offset>>6 {
		return a.getBits(offset, count)
	}
	return ((a.d[offset>>6] >> (offset & 0x3F)) | (a.d[(offset>>6)+1] << (64 - (offset & 0x3F)))) &
		((uint64(1) << count) - 1)
}

// checkOverflow is secp256k1_scalar_check_overflow: whether a >= n, in constant time.
func (a *scalar) checkOverflow() uint64 {
	var yes, no uint64
	no |= b2u(a.d[3] < scN3) // No need for a > check.
	no |= b2u(a.d[2] < scN2)
	yes |= b2u(a.d[2] > scN2) &^ no
	no |= b2u(a.d[1] < scN1)
	yes |= b2u(a.d[1] > scN1) &^ no
	yes |= b2u(a.d[0] >= scN0) &^ no
	return yes
}

// reduce is secp256k1_scalar_reduce: subtract n when overflow is 1.
func (r *scalar) reduce(overflow uint64) uint64 {
	t := u128{0, r.d[0]}.addMul(overflow, scNC0)
	r.d[0] = t.lo
	t = t.rsh64().add64(r.d[1]).addMul(overflow, scNC1)
	r.d[1] = t.lo
	t = t.rsh64().add64(r.d[2]).addMul(overflow, scNC2)
	r.d[2] = t.lo
	t = t.rsh64().add64(r.d[3])
	r.d[3] = t.lo
	return overflow
}

// add is secp256k1_scalar_add: r = a + b mod n. It returns whether the sum overflowed.
func (r *scalar) add(a, b *scalar) uint64 {
	t := u128{0, a.d[0]}.add64(b.d[0])
	r.d[0] = t.lo
	t = t.rsh64().add64(a.d[1]).add64(b.d[1])
	r.d[1] = t.lo
	t = t.rsh64().add64(a.d[2]).add64(b.d[2])
	r.d[2] = t.lo
	t = t.rsh64().add64(a.d[3]).add64(b.d[3])
	r.d[3] = t.lo
	overflow := t.hi + r.checkOverflow()
	r.reduce(overflow)
	return overflow
}

// caddBit is secp256k1_scalar_cadd_bit: add 2^bit to r when flag. The result must not overflow.
func (r *scalar) caddBit(bit uint, flag bool) {
	if !flag {
		bit += 0x100 // forcing (bit >> 6) > 3 makes this a noop
	}
	t := u128{0, r.d[0]}.add64(b2u((bit>>6) == 0) << (bit & 0x3F))
	r.d[0] = t.lo
	t = t.rsh64().add64(r.d[1]).add64(b2u((bit>>6) == 1) << (bit & 0x3F))
	r.d[1] = t.lo
	t = t.rsh64().add64(r.d[2]).add64(b2u((bit>>6) == 2) << (bit & 0x3F))
	r.d[2] = t.lo
	t = t.rsh64().add64(r.d[3]).add64(b2u((bit>>6) == 3) << (bit & 0x3F))
	r.d[3] = t.lo
}

// setB32 is secp256k1_scalar_set_b32: read 32 big-endian bytes, reduce them modulo n, and report
// whether they were n or more.
func (r *scalar) setB32(b []byte) (overflow bool) {
	_ = b[31]
	r.d[0] = uint64(b[31]) | uint64(b[30])<<8 | uint64(b[29])<<16 | uint64(b[28])<<24 |
		uint64(b[27])<<32 | uint64(b[26])<<40 | uint64(b[25])<<48 | uint64(b[24])<<56
	r.d[1] = uint64(b[23]) | uint64(b[22])<<8 | uint64(b[21])<<16 | uint64(b[20])<<24 |
		uint64(b[19])<<32 | uint64(b[18])<<40 | uint64(b[17])<<48 | uint64(b[16])<<56
	r.d[2] = uint64(b[15]) | uint64(b[14])<<8 | uint64(b[13])<<16 | uint64(b[12])<<24 |
		uint64(b[11])<<32 | uint64(b[10])<<40 | uint64(b[9])<<48 | uint64(b[8])<<56
	r.d[3] = uint64(b[7]) | uint64(b[6])<<8 | uint64(b[5])<<16 | uint64(b[4])<<24 |
		uint64(b[3])<<32 | uint64(b[2])<<40 | uint64(b[1])<<48 | uint64(b[0])<<56
	return r.reduce(r.checkOverflow()) != 0
}

// setB32Seckey is secp256k1_scalar_set_b32_seckey: valid when 0 < b < n.
func (r *scalar) setB32Seckey(b []byte) bool {
	overflow := r.setB32(b)
	return !overflow && !r.isZero()
}

// getB32 is secp256k1_scalar_get_b32.
func (a *scalar) getB32(bin []byte) {
	_ = bin[31]
	for i := 0; i < 4; i++ {
		limb := a.d[3-i]
		for j := 0; j < 8; j++ {
			bin[i*8+j] = byte(limb >> (56 - 8*j))
		}
	}
}

func (a *scalar) isZero() bool {
	return (a.d[0] | a.d[1] | a.d[2] | a.d[3]) == 0
}

func (a *scalar) isOne() bool {
	return ((a.d[0] ^ 1) | a.d[1] | a.d[2] | a.d[3]) == 0
}

// negate is secp256k1_scalar_negate: r = -a mod n.
func (r *scalar) negate(a *scalar) {
	nonzero := uint64(0xFFFFFFFFFFFFFFFF) * b2u(!a.isZero())
	t := u128{0, ^a.d[0]}.add64(scN0 + 1)
	r.d[0] = t.lo & nonzero
	t = t.rsh64().add64(^a.d[1]).add64(scN1)
	r.d[1] = t.lo & nonzero
	t = t.rsh64().add64(^a.d[2]).add64(scN2)
	r.d[2] = t.lo & nonzero
	t = t.rsh64().add64(^a.d[3]).add64(scN3)
	r.d[3] = t.lo & nonzero
}

// isHigh is secp256k1_scalar_is_high: whether a > n/2.
func (a *scalar) isHigh() bool {
	var yes, no uint64
	no |= b2u(a.d[3] < scNH3)
	yes |= b2u(a.d[3] > scNH3) &^ no
	no |= b2u(a.d[2] < scNH2) &^ yes // No need for a > check.
	no |= b2u(a.d[1] < scNH1) &^ yes
	yes |= b2u(a.d[1] > scNH1) &^ no
	yes |= b2u(a.d[0] > scNH0) &^ no
	return yes != 0
}

// condNegate is secp256k1_scalar_cond_negate: negate r when flag. It returns -1 if negated, else 1.
func (r *scalar) condNegate(flag bool) int {
	// If flag = 0, mask = 00...00 and this is a no-op;
	// if flag = 1, mask = 11...11 and this is identical to secp256k1_scalar_negate.
	mask := b2u(!flag) - 1
	nonzero := b2u(r.isZero()) - 1
	t := u128{0, r.d[0] ^ mask}.add64((scN0 + 1) & mask)
	r.d[0] = t.lo & nonzero
	t = t.rsh64().add64(r.d[1] ^ mask).add64(scN1 & mask)
	r.d[1] = t.lo & nonzero
	t = t.rsh64().add64(r.d[2] ^ mask).add64(scN2 & mask)
	r.d[2] = t.lo & nonzero
	t = t.rsh64().add64(r.d[3] ^ mask).add64(scN3 & mask)
	r.d[3] = t.lo & nonzero
	return 2*int(b2u(mask == 0)) - 1
}

// acc is the 192-bit accumulator (c0,c1,c2) of the muladd/sumadd/extract macros.
type acc struct {
	c0, c1, c2 uint64
}

// muladd adds a*b to the accumulator. c2 must never overflow.
func (c *acc) muladd(a, b uint64) {
	th, tl := bits.Mul64(a, b) // th is at most 0xFFFFFFFFFFFFFFFE
	var carry uint64
	c.c0, carry = bits.Add64(c.c0, tl, 0)
	th += carry // at most 0xFFFFFFFFFFFFFFFF
	c.c1, carry = bits.Add64(c.c1, th, 0)
	c.c2 += carry
}

// muladdFast adds a*b to the accumulator. c1 must never overflow.
func (c *acc) muladdFast(a, b uint64) {
	th, tl := bits.Mul64(a, b)
	var carry uint64
	c.c0, carry = bits.Add64(c.c0, tl, 0)
	th += carry
	c.c1 += th
}

// sumadd adds a to the accumulator. c2 must never overflow.
func (c *acc) sumadd(a uint64) {
	var carry uint64
	c.c0, carry = bits.Add64(c.c0, a, 0)
	c.c1, carry = bits.Add64(c.c1, carry, 0)
	c.c2 += carry
}

// sumaddFast adds a to the accumulator. c1 must never overflow, c2 must be zero.
func (c *acc) sumaddFast(a uint64) {
	var carry uint64
	c.c0, carry = bits.Add64(c.c0, a, 0)
	c.c1 += carry
}

// extract returns the lowest 64 bits and shifts the accumulator right by 64 bits.
func (c *acc) extract() uint64 {
	n := c.c0
	c.c0 = c.c1
	c.c1 = c.c2
	c.c2 = 0
	return n
}

// extractFast is extract when c2 is zero.
func (c *acc) extractFast() uint64 {
	n := c.c0
	c.c0 = c.c1
	c.c1 = 0
	return n
}

// reduce512 is secp256k1_scalar_reduce_512 (portable branch): r = l mod n.
func (r *scalar) reduce512(l *[8]uint64) {
	n0, n1, n2, n3 := l[4], l[5], l[6], l[7]

	// Reduce 512 bits into 385.
	// m[0..6] = l[0..3] + n[0..3] * SECP256K1_N_C.
	c := acc{c0: l[0]}
	c.muladdFast(n0, scNC0)
	m0 := c.extractFast()
	c.sumaddFast(l[1])
	c.muladd(n1, scNC0)
	c.muladd(n0, scNC1)
	m1 := c.extract()
	c.sumadd(l[2])
	c.muladd(n2, scNC0)
	c.muladd(n1, scNC1)
	c.sumadd(n0)
	m2 := c.extract()
	c.sumadd(l[3])
	c.muladd(n3, scNC0)
	c.muladd(n2, scNC1)
	c.sumadd(n1)
	m3 := c.extract()
	c.muladd(n3, scNC1)
	c.sumadd(n2)
	m4 := c.extract()
	c.sumaddFast(n3)
	m5 := c.extractFast()
	m6 := uint64(uint32(c.c0))

	// Reduce 385 bits into 258.
	// p[0..4] = m[0..3] + m[4..6] * SECP256K1_N_C.
	c = acc{c0: m0}
	c.muladdFast(m4, scNC0)
	p0 := c.extractFast()
	c.sumaddFast(m1)
	c.muladd(m5, scNC0)
	c.muladd(m4, scNC1)
	p1 := c.extract()
	c.sumadd(m2)
	c.muladd(m6, scNC0)
	c.muladd(m5, scNC1)
	c.sumadd(m4)
	p2 := c.extract()
	c.sumaddFast(m3)
	c.muladdFast(m6, scNC1)
	c.sumaddFast(m5)
	p3 := c.extractFast()
	p4 := uint64(uint32(c.c0 + m6))

	// Reduce 258 bits into 256.
	// r[0..3] = p[0..3] + p[4] * SECP256K1_N_C.
	t := u128{0, p0}.addMul(scNC0, p4)
	r.d[0] = t.lo
	t = t.rsh64().add64(p1).addMul(scNC1, p4)
	r.d[1] = t.lo
	t = t.rsh64().add64(p2).add64(p4)
	r.d[2] = t.lo
	t = t.rsh64().add64(p3)
	r.d[3] = t.lo

	// Final reduction of r.
	r.reduce(t.hi + r.checkOverflow())
}

// mul512 is secp256k1_scalar_mul_512 (portable branch): l = a*b.
func scalarMul512(l *[8]uint64, a, b *scalar) {
	// 160 bit accumulator.
	var c acc

	// l[0..7] = a[0..3] * b[0..3].
	c.muladdFast(a.d[0], b.d[0])
	l[0] = c.extractFast()
	c.muladd(a.d[0], b.d[1])
	c.muladd(a.d[1], b.d[0])
	l[1] = c.extract()
	c.muladd(a.d[0], b.d[2])
	c.muladd(a.d[1], b.d[1])
	c.muladd(a.d[2], b.d[0])
	l[2] = c.extract()
	c.muladd(a.d[0], b.d[3])
	c.muladd(a.d[1], b.d[2])
	c.muladd(a.d[2], b.d[1])
	c.muladd(a.d[3], b.d[0])
	l[3] = c.extract()
	c.muladd(a.d[1], b.d[3])
	c.muladd(a.d[2], b.d[2])
	c.muladd(a.d[3], b.d[1])
	l[4] = c.extract()
	c.muladd(a.d[2], b.d[3])
	c.muladd(a.d[3], b.d[2])
	l[5] = c.extract()
	c.muladdFast(a.d[3], b.d[3])
	l[6] = c.extractFast()
	l[7] = c.c0
}

// mul is secp256k1_scalar_mul: r = a*b mod n.
func (r *scalar) mul(a, b *scalar) {
	var l [8]uint64
	scalarMul512(&l, a, b)
	r.reduce512(&l)
}

// split128 is secp256k1_scalar_split_128: k = r1 + r2*2^128.
func scalarSplit128(r1, r2, k *scalar) {
	r1.d = [4]uint64{k.d[0], k.d[1], 0, 0}
	r2.d = [4]uint64{k.d[2], k.d[3], 0, 0}
}

func scalarEq(a, b *scalar) bool {
	return ((a.d[0] ^ b.d[0]) | (a.d[1] ^ b.d[1]) | (a.d[2] ^ b.d[2]) | (a.d[3] ^ b.d[3])) == 0
}

// mulShiftVar is secp256k1_scalar_mul_shift_var: r = round(a*b / 2^shift), shift >= 256.
func (r *scalar) mulShiftVar(a, b *scalar, shift uint) {
	var l [8]uint64
	scalarMul512(&l, a, b)
	shiftlimbs := shift >> 6
	shiftlow := shift & 0x3F
	shifthigh := 64 - shiftlow
	limb := func(i uint) uint64 { return l[i+shiftlimbs] }
	r.d[0], r.d[1], r.d[2], r.d[3] = 0, 0, 0, 0
	if shift < 512 {
		r.d[0] = limb(0) >> shiftlow
		if shift < 448 && shiftlow != 0 {
			r.d[0] |= limb(1) << shifthigh
		}
	}
	if shift < 448 {
		r.d[1] = limb(1) >> shiftlow
		if shift < 384 && shiftlow != 0 {
			r.d[1] |= limb(2) << shifthigh
		}
	}
	if shift < 384 {
		r.d[2] = limb(2) >> shiftlow
		if shift < 320 && shiftlow != 0 {
			r.d[2] |= limb(3) << shifthigh
		}
	}
	if shift < 320 {
		r.d[3] = limb(3) >> shiftlow
	}
	r.caddBit(0, (l[(shift-1)>>6]>>((shift-1)&0x3f))&1 == 1)
}

// cmov is secp256k1_scalar_cmov: r = a when flag, in constant time.
func (r *scalar) cmov(a *scalar, flag bool) {
	mask0 := b2u(flag) + ^uint64(0)
	mask1 := ^mask0
	r.d[0] = r.d[0]&mask0 | a.d[0]&mask1
	r.d[1] = r.d[1]&mask0 | a.d[1]&mask1
	r.d[2] = r.d[2]&mask0 | a.d[2]&mask1
	r.d[3] = r.d[3]&mask0 | a.d[3]&mask1
}

// fromSigned62 is secp256k1_scalar_from_signed62.
func (r *scalar) fromSigned62(a *signed62) {
	a0, a1, a2, a3, a4 := uint64(a.v[0]), uint64(a.v[1]), uint64(a.v[2]), uint64(a.v[3]), uint64(a.v[4])

	r.d[0] = a0 | a1<<62
	r.d[1] = a1>>2 | a2<<60
	r.d[2] = a2>>4 | a3<<58
	r.d[3] = a3>>6 | a4<<56
}

// toSigned62 is secp256k1_scalar_to_signed62.
func (a *scalar) toSigned62(r *signed62) {
	const M62 = ^uint64(0) >> 2
	a0, a1, a2, a3 := a.d[0], a.d[1], a.d[2], a.d[3]

	r.v[0] = int64(a0 & M62)
	r.v[1] = int64((a0>>62 | a1<<2) & M62)
	r.v[2] = int64((a1>>60 | a2<<4) & M62)
	r.v[3] = int64((a2>>58 | a3<<6) & M62)
	r.v[4] = int64(a3 >> 56)
}

var modinfoScalar = modinfo{
	modulus:      signed62{v: [5]int64{0x3FD25E8CD0364141, 0x2ABB739ABD2280EE, -0x15, 0, 256}},
	modulusInv62: 0x34F20099AA774EC1,
}

// inverse is secp256k1_scalar_inverse: r = 1/x mod n in constant time (0 maps to 0).
func (r *scalar) inverse(x *scalar) {
	var s signed62
	x.toSigned62(&s)
	modinv64(&s, &modinfoScalar)
	r.fromSigned62(&s)
}

// inverseVar is secp256k1_scalar_inverse_var: r = 1/x mod n in variable time (0 maps to 0).
func (r *scalar) inverseVar(x *scalar) {
	var s signed62
	x.toSigned62(&s)
	modinv64Var(&s, &modinfoScalar)
	r.fromSigned62(&s)
}

// The GLV endomorphism: lambda*(x, y) = (beta*x, y).
var scalarLambda = scalarConst(
	0x5363AD4C, 0xC05C30E0, 0xA5261C02, 0x8812645A,
	0x122E22EA, 0x20816678, 0xDF02967C, 0x1B23BD72,
)

var (
	scalarMinusB1 = scalarConst(
		0x00000000, 0x00000000, 0x00000000, 0x00000000,
		0xE4437ED6, 0x010E8828, 0x6F547FA9, 0x0ABFE4C3,
	)
	scalarMinusB2 = scalarConst(
		0xFFFFFFFF, 0xFFFFFFFF, 0xFFFFFFFF, 0xFFFFFFFE,
		0x8A280AC5, 0x0774346D, 0xD765CDA8, 0x3DB1562C,
	)
	scalarG1 = scalarConst(
		0x3086D221, 0xA7D46BCD, 0xE86C90E4, 0x9284EB15,
		0x3DAA8A14, 0x71E8CA7F, 0xE893209A, 0x45DBB031,
	)
	scalarG2 = scalarConst(
		0xE4437ED6, 0x010E8828, 0x6F547FA9, 0x0ABFE4C4,
		0x221208AC, 0x9DF506C6, 0x1571B4AE, 0x8AC47F71,
	)
)

// scalarSplitLambda is secp256k1_scalar_split_lambda: find r1, r2 with r1 + r2*lambda == k (mod
// n), both about 128 bits (as signed values mod n).
func scalarSplitLambda(r1, r2, k *scalar) {
	var c1, c2 scalar
	// these _var calls are constant time since the shift amount is constant
	c1.mulShiftVar(k, &scalarG1, 384)
	c2.mulShiftVar(k, &scalarG2, 384)
	c1.mul(&c1, &scalarMinusB1)
	c2.mul(&c2, &scalarMinusB2)
	r2.add(&c1, &c2)
	r1.mul(r2, &scalarLambda)
	r1.negate(r1)
	r1.add(r1, k)
}
