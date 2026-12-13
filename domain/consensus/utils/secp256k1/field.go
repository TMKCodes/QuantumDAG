package secp256k1

// This file ports libsecp256k1's field arithmetic (field_5x52_impl.h, field_5x52_int128_impl.h and
// field_impl.h, as vendored in github.com/kaspanet/go-secp256k1 v0.0.7) to Go. It keeps the C
// structure line by line: the representation, the lazy reduction and the order of operations are
// the same, so the code can be read against the C.
//
// A field element is 5 uint64 limbs in base 2^52, modulo
// p = 2^256 - 2^32 - 977 = FFFFFFFF FFFFFFFF FFFFFFFF FFFFFFFF FFFFFFFF FFFFFFFF FFFFFFFE FFFFFC2F.
// Limbs may exceed 52 bits: an element of magnitude M has each limb at most M*(2^53-1), except the
// top one, at most M*(2^49-1). The C code tracks magnitudes only in VERIFY builds; like a release
// build, this port does not track them, and every caller keeps within the bounds the C code
// documents.

// fe is secp256k1_fe.
type fe struct {
	n [5]uint64
}

// feStorage is secp256k1_fe_storage: a normalized element packed into 4 limbs of 64 bits.
type feStorage struct {
	n [4]uint64
}

const (
	feM52 = 0xFFFFFFFFFFFFF
	feM48 = 0x0FFFFFFFFFFFF
	// feP0 is the low limb of p.
	feP0 = 0xFFFFEFFFFFC2F
)

// feConst builds an element from 8 32-bit words, most significant first (SECP256K1_FE_CONST).
func feConst(d7, d6, d5, d4, d3, d2, d1, d0 uint32) fe {
	return fe{n: [5]uint64{
		uint64(d0) | (uint64(d1)&0xFFFFF)<<32,
		uint64(d1)>>20 | uint64(d2)<<12 | (uint64(d3)&0xFF)<<44,
		uint64(d3)>>8 | (uint64(d4)&0xFFFFFFF)<<24,
		uint64(d4)>>28 | uint64(d5)<<4 | (uint64(d6)&0xFFFF)<<36,
		uint64(d6)>>16 | uint64(d7)<<16,
	}}
}

var (
	feOne    = feConst(0, 0, 0, 0, 0, 0, 0, 1)
	feConstB = feConst(0, 0, 0, 0, 0, 0, 0, 7)
)

// normalize is secp256k1_fe_normalize: fully reduce to [0, p), in constant time.
func (r *fe) normalize() {
	t0, t1, t2, t3, t4 := r.n[0], r.n[1], r.n[2], r.n[3], r.n[4]

	// Reduce t4 at the start so there will be at most a single carry from the first pass.
	x := t4 >> 48
	t4 &= feM48

	// The first pass ensures the magnitude is 1, ...
	t0 += x * 0x1000003D1
	t1 += t0 >> 52
	t0 &= feM52
	t2 += t1 >> 52
	t1 &= feM52
	m := t1
	t3 += t2 >> 52
	t2 &= feM52
	m &= t2
	t4 += t3 >> 52
	t3 &= feM52
	m &= t3

	// ... except for a possible carry at bit 48 of t4 (i.e. bit 256 of the field element).
	// At most a single final reduction is needed; check if the value is >= the field characteristic.
	x = t4>>48 | b2u(t4 == feM48)&b2u(m == feM52)&b2u(t0 >= feP0)

	// Apply the final reduction (for constant-time behaviour, we do it always).
	t0 += x * 0x1000003D1
	t1 += t0 >> 52
	t0 &= feM52
	t2 += t1 >> 52
	t1 &= feM52
	t3 += t2 >> 52
	t2 &= feM52
	t4 += t3 >> 52
	t3 &= feM52

	// Mask off the possible multiple of 2^256 from the final reduction.
	t4 &= feM48

	r.n = [5]uint64{t0, t1, t2, t3, t4}
}

// normalizeWeak is secp256k1_fe_normalize_weak: reduce to magnitude 1, not necessarily below p.
func (r *fe) normalizeWeak() {
	t0, t1, t2, t3, t4 := r.n[0], r.n[1], r.n[2], r.n[3], r.n[4]

	x := t4 >> 48
	t4 &= feM48

	t0 += x * 0x1000003D1
	t1 += t0 >> 52
	t0 &= feM52
	t2 += t1 >> 52
	t1 &= feM52
	t3 += t2 >> 52
	t2 &= feM52
	t4 += t3 >> 52
	t3 &= feM52

	r.n = [5]uint64{t0, t1, t2, t3, t4}
}

// normalizeVar is secp256k1_fe_normalize_var: normalize in variable time.
func (r *fe) normalizeVar() {
	t0, t1, t2, t3, t4 := r.n[0], r.n[1], r.n[2], r.n[3], r.n[4]

	x := t4 >> 48
	t4 &= feM48

	t0 += x * 0x1000003D1
	t1 += t0 >> 52
	t0 &= feM52
	t2 += t1 >> 52
	t1 &= feM52
	m := t1
	t3 += t2 >> 52
	t2 &= feM52
	m &= t2
	t4 += t3 >> 52
	t3 &= feM52
	m &= t3

	x = t4>>48 | b2u(t4 == feM48)&b2u(m == feM52)&b2u(t0 >= feP0)

	if x != 0 {
		t0 += 0x1000003D1
		t1 += t0 >> 52
		t0 &= feM52
		t2 += t1 >> 52
		t1 &= feM52
		t3 += t2 >> 52
		t2 &= feM52
		t4 += t3 >> 52
		t3 &= feM52

		t4 &= feM48
	}

	r.n = [5]uint64{t0, t1, t2, t3, t4}
}

// normalizesToZero is secp256k1_fe_normalizes_to_zero: whether r is 0 mod p, in constant time.
func (r *fe) normalizesToZero() bool {
	t0, t1, t2, t3, t4 := r.n[0], r.n[1], r.n[2], r.n[3], r.n[4]

	// z0 tracks a possible raw value of 0, z1 tracks a possible raw value of P.
	x := t4 >> 48
	t4 &= feM48

	t0 += x * 0x1000003D1
	t1 += t0 >> 52
	t0 &= feM52
	z0 := t0
	z1 := t0 ^ 0x1000003D0
	t2 += t1 >> 52
	t1 &= feM52
	z0 |= t1
	z1 &= t1
	t3 += t2 >> 52
	t2 &= feM52
	z0 |= t2
	z1 &= t2
	t4 += t3 >> 52
	t3 &= feM52
	z0 |= t3
	z1 &= t3
	z0 |= t4
	z1 &= t4 ^ 0xF000000000000

	return (b2u(z0 == 0) | b2u(z1 == feM52)) != 0
}

// normalizesToZeroVar is secp256k1_fe_normalizes_to_zero_var.
func (r *fe) normalizesToZeroVar() bool {
	t0 := r.n[0]
	t4 := r.n[4]

	x := t4 >> 48

	t0 += x * 0x1000003D1

	z0 := t0 & feM52
	z1 := z0 ^ 0x1000003D0

	// Fast return path should catch the majority of cases.
	if z0 != 0 && z1 != feM52 {
		return false
	}

	t1 := r.n[1]
	t2 := r.n[2]
	t3 := r.n[3]

	t4 &= feM48

	t1 += t0 >> 52
	t2 += t1 >> 52
	t1 &= feM52
	z0 |= t1
	z1 &= t1
	t3 += t2 >> 52
	t2 &= feM52
	z0 |= t2
	z1 &= t2
	t4 += t3 >> 52
	t3 &= feM52
	z0 |= t3
	z1 &= t3
	z0 |= t4
	z1 &= t4 ^ 0xF000000000000

	return z0 == 0 || z1 == feM52
}

func (r *fe) setInt(a uint64) {
	r.n = [5]uint64{a, 0, 0, 0, 0}
}

// isZero requires r normalized.
func (r *fe) isZero() bool {
	return (r.n[0] | r.n[1] | r.n[2] | r.n[3] | r.n[4]) == 0
}

// isOdd requires r normalized.
func (r *fe) isOdd() bool {
	return r.n[0]&1 == 1
}

func (r *fe) clear() {
	r.n = [5]uint64{}
}

// feCmpVar is secp256k1_fe_cmp_var. Both inputs must be normalized.
func feCmpVar(a, b *fe) int {
	for i := 4; i >= 0; i-- {
		if a.n[i] > b.n[i] {
			return 1
		}
		if a.n[i] < b.n[i] {
			return -1
		}
	}
	return 0
}

// setB32 is secp256k1_fe_set_b32: it reads 32 big-endian bytes and returns false when they are p
// or more (r is then set, unreduced).
func (r *fe) setB32(a []byte) bool {
	_ = a[31]
	r.n[0] = uint64(a[31]) | uint64(a[30])<<8 | uint64(a[29])<<16 | uint64(a[28])<<24 |
		uint64(a[27])<<32 | uint64(a[26])<<40 | uint64(a[25]&0xF)<<48
	r.n[1] = uint64((a[25]>>4)&0xF) | uint64(a[24])<<4 | uint64(a[23])<<12 | uint64(a[22])<<20 |
		uint64(a[21])<<28 | uint64(a[20])<<36 | uint64(a[19])<<44
	r.n[2] = uint64(a[18]) | uint64(a[17])<<8 | uint64(a[16])<<16 | uint64(a[15])<<24 |
		uint64(a[14])<<32 | uint64(a[13])<<40 | uint64(a[12]&0xF)<<48
	r.n[3] = uint64((a[12]>>4)&0xF) | uint64(a[11])<<4 | uint64(a[10])<<12 | uint64(a[9])<<20 |
		uint64(a[8])<<28 | uint64(a[7])<<36 | uint64(a[6])<<44
	r.n[4] = uint64(a[5]) | uint64(a[4])<<8 | uint64(a[3])<<16 | uint64(a[2])<<24 |
		uint64(a[1])<<32 | uint64(a[0])<<40
	return !(r.n[4] == feM48 && (r.n[3]&r.n[2]&r.n[1]) == feM52 && r.n[0] >= feP0)
}

// getB32 is secp256k1_fe_get_b32: write a normalized element as 32 big-endian bytes.
func (a *fe) getB32(r []byte) {
	_ = r[31]
	r[0] = byte(a.n[4] >> 40)
	r[1] = byte(a.n[4] >> 32)
	r[2] = byte(a.n[4] >> 24)
	r[3] = byte(a.n[4] >> 16)
	r[4] = byte(a.n[4] >> 8)
	r[5] = byte(a.n[4])
	r[6] = byte(a.n[3] >> 44)
	r[7] = byte(a.n[3] >> 36)
	r[8] = byte(a.n[3] >> 28)
	r[9] = byte(a.n[3] >> 20)
	r[10] = byte(a.n[3] >> 12)
	r[11] = byte(a.n[3] >> 4)
	r[12] = byte((a.n[2]>>48)&0xF) | byte((a.n[3]&0xF)<<4)
	r[13] = byte(a.n[2] >> 40)
	r[14] = byte(a.n[2] >> 32)
	r[15] = byte(a.n[2] >> 24)
	r[16] = byte(a.n[2] >> 16)
	r[17] = byte(a.n[2] >> 8)
	r[18] = byte(a.n[2])
	r[19] = byte(a.n[1] >> 44)
	r[20] = byte(a.n[1] >> 36)
	r[21] = byte(a.n[1] >> 28)
	r[22] = byte(a.n[1] >> 20)
	r[23] = byte(a.n[1] >> 12)
	r[24] = byte(a.n[1] >> 4)
	r[25] = byte((a.n[0]>>48)&0xF) | byte((a.n[1]&0xF)<<4)
	r[26] = byte(a.n[0] >> 40)
	r[27] = byte(a.n[0] >> 32)
	r[28] = byte(a.n[0] >> 24)
	r[29] = byte(a.n[0] >> 16)
	r[30] = byte(a.n[0] >> 8)
	r[31] = byte(a.n[0])
}

// negate is secp256k1_fe_negate: r = -a, where a has magnitude at most m. The result has
// magnitude m+1.
func (r *fe) negate(a *fe, m uint64) {
	r.n[0] = feP0*2*(m+1) - a.n[0]
	r.n[1] = feM52*2*(m+1) - a.n[1]
	r.n[2] = feM52*2*(m+1) - a.n[2]
	r.n[3] = feM52*2*(m+1) - a.n[3]
	r.n[4] = feM48*2*(m+1) - a.n[4]
}

// mulInt is secp256k1_fe_mul_int: r *= a.
func (r *fe) mulInt(a uint64) {
	r.n[0] *= a
	r.n[1] *= a
	r.n[2] *= a
	r.n[3] *= a
	r.n[4] *= a
}

// add is secp256k1_fe_add: r += a.
func (r *fe) add(a *fe) {
	r.n[0] += a.n[0]
	r.n[1] += a.n[1]
	r.n[2] += a.n[2]
	r.n[3] += a.n[3]
	r.n[4] += a.n[4]
}

// mul is secp256k1_fe_mul: r = a*b. Inputs of magnitude at most 8; the result has magnitude 1.
// Unlike the C function, b may alias r.
func (r *fe) mul(a, b *fe) {
	feMulInner(&r.n, &a.n, &b.n)
}

// sqr is secp256k1_fe_sqr: r = a^2. Input of magnitude at most 8; the result has magnitude 1.
func (r *fe) sqr(a *fe) {
	feSqrInner(&r.n, &a.n)
}

// feMulInner is secp256k1_fe_mul_inner from field_5x52_int128_impl.h.
//
// [... a b c] is a shorthand for ... + a<<104 + b<<52 + c<<0 mod n. Note that [x 0 0 0 0 0] = [x*R].
func feMulInner(r *[5]uint64, a, b *[5]uint64) {
	a0, a1, a2, a3, a4 := a[0], a[1], a[2], a[3], a[4]
	b0, b1, b2, b3, b4 := b[0], b[1], b[2], b[3], b[4]
	const M, R = feM52, 0x1000003D10

	// [... a b c] is a shorthand for ... + a<<104 + b<<52 + c<<0 mod n.
	d := mulU128(a0, b3).addMul(a1, b2).addMul(a2, b1).addMul(a3, b0)
	// [d 0 0 0] = [p3 0 0 0]
	c := mulU128(a4, b4)
	// [c 0 0 0 0 d 0 0 0] = [p8 0 0 0 0 p3 0 0 0]
	d = d.addMul(c.lo&M, R)
	c = c.rsh52()
	// [(c<<12) 0 0 0 0 0 d 0 0 0] = [p8 0 0 0 0 p3 0 0 0]
	t3 := d.lo & M
	d = d.rsh52()
	// [(c<<12) 0 0 0 0 d t3 0 0 0] = [p8 0 0 0 0 p3 0 0 0]

	d = d.addMul(a0, b4).addMul(a1, b3).addMul(a2, b2).addMul(a3, b1).addMul(a4, b0)
	// [(c<<12) 0 0 0 0 d t3 0 0 0] = [p8 0 0 0 p4 p3 0 0 0]
	d = d.addMul(c.lo, R)
	// [d t3 0 0 0] = [p8 0 0 0 p4 p3 0 0 0]
	t4 := d.lo & M
	d = d.rsh52()
	// [d t4 t3 0 0 0] = [p8 0 0 0 p4 p3 0 0 0]
	tx := t4 >> 48
	t4 &= M >> 4
	// [d t4+(tx<<48) t3 0 0 0] = [p8 0 0 0 p4 p3 0 0 0]

	c = mulU128(a0, b0)
	// [d t4+(tx<<48) t3 0 0 c] = [p8 0 0 0 p4 p3 0 0 p0]
	d = d.addMul(a1, b4).addMul(a2, b3).addMul(a3, b2).addMul(a4, b1)
	// [d t4+(tx<<48) t3 0 0 c] = [p8 0 0 p5 p4 p3 0 0 p0]
	u0 := d.lo & M
	d = d.rsh52()
	// [d u0 t4+(tx<<48) t3 0 0 c] = [p8 0 0 p5 p4 p3 0 0 p0]
	// [d 0 t4+(tx<<48)+(u0<<52) t3 0 0 c] = [p8 0 0 p5 p4 p3 0 0 p0]
	u0 = u0<<4 | tx
	// [d 0 t4+(u0<<48) t3 0 0 c] = [p8 0 0 p5 p4 p3 0 0 p0]
	c = c.addMul(u0, R>>4)
	// [d 0 t4 t3 0 0 c] = [p8 0 0 p5 p4 p3 0 0 p0]
	r0 := c.lo & M
	c = c.rsh52()
	// [d 0 t4 t3 0 c r0] = [p8 0 0 p5 p4 p3 0 0 p0]

	c = c.addMul(a0, b1).addMul(a1, b0)
	// [d 0 t4 t3 0 c r0] = [p8 0 0 p5 p4 p3 0 p1 p0]
	d = d.addMul(a2, b4).addMul(a3, b3).addMul(a4, b2)
	// [d 0 t4 t3 0 c r0] = [p8 0 p6 p5 p4 p3 0 p1 p0]
	c = c.addMul(d.lo&M, R)
	d = d.rsh52()
	// [d 0 0 t4 t3 0 c r0] = [p8 0 p6 p5 p4 p3 0 p1 p0]
	r1 := c.lo & M
	c = c.rsh52()
	// [d 0 0 t4 t3 c r1 r0] = [p8 0 p6 p5 p4 p3 0 p1 p0]

	c = c.addMul(a0, b2).addMul(a1, b1).addMul(a2, b0)
	// [d 0 0 t4 t3 c r1 r0] = [p8 0 p6 p5 p4 p3 p2 p1 p0]
	d = d.addMul(a3, b4).addMul(a4, b3)
	// [d 0 0 t4 t3 c t1 r0] = [p8 p7 p6 p5 p4 p3 p2 p1 p0]
	c = c.addMul(d.lo&M, R)
	d = d.rsh52()
	// [d 0 0 0 t4 t3 c r1 r0] = [p8 p7 p6 p5 p4 p3 p2 p1 p0]

	r2 := c.lo & M
	c = c.rsh52()
	// [d 0 0 0 t4 t3+c r2 r1 r0] = [p8 p7 p6 p5 p4 p3 p2 p1 p0]
	c = c.addMul(d.lo, R).add64(t3)
	// [t4 c r2 r1 r0] = [p8 p7 p6 p5 p4 p3 p2 p1 p0]
	r3 := c.lo & M
	c = c.rsh52()
	// [t4+c r3 r2 r1 r0] = [p8 p7 p6 p5 p4 p3 p2 p1 p0]
	c = c.add64(t4)
	// [c r3 r2 r1 r0] = [p8 p7 p6 p5 p4 p3 p2 p1 p0]
	r[0], r[1], r[2], r[3], r[4] = r0, r1, r2, r3, c.lo
}

// feSqrInner is secp256k1_fe_sqr_inner from field_5x52_int128_impl.h.
func feSqrInner(r *[5]uint64, a *[5]uint64) {
	a0, a1, a2, a3, a4 := a[0], a[1], a[2], a[3], a[4]
	const M, R = feM52, 0x1000003D10

	d := mulU128(a0*2, a3).addMul(a1*2, a2)
	// [d 0 0 0] = [p3 0 0 0]
	c := mulU128(a4, a4)
	// [c 0 0 0 0 d 0 0 0] = [p8 0 0 0 0 p3 0 0 0]
	d = d.addMul(c.lo&M, R)
	c = c.rsh52()
	// [(c<<12) 0 0 0 0 0 d 0 0 0] = [p8 0 0 0 0 p3 0 0 0]
	t3 := d.lo & M
	d = d.rsh52()
	// [(c<<12) 0 0 0 0 d t3 0 0 0] = [p8 0 0 0 0 p3 0 0 0]

	a4 *= 2
	d = d.addMul(a0, a4).addMul(a1*2, a3).addMul(a2, a2)
	// [(c<<12) 0 0 0 0 d t3 0 0 0] = [p8 0 0 0 p4 p3 0 0 0]
	d = d.addMul(c.lo, R)
	// [d t3 0 0 0] = [p8 0 0 0 p4 p3 0 0 0]
	t4 := d.lo & M
	d = d.rsh52()
	// [d t4 t3 0 0 0] = [p8 0 0 0 p4 p3 0 0 0]
	tx := t4 >> 48
	t4 &= M >> 4
	// [d t4+(tx<<48) t3 0 0 0] = [p8 0 0 0 p4 p3 0 0 0]

	c = mulU128(a0, a0)
	// [d t4+(tx<<48) t3 0 0 c] = [p8 0 0 0 p4 p3 0 0 p0]
	d = d.addMul(a1, a4).addMul(a2*2, a3)
	// [d t4+(tx<<48) t3 0 0 c] = [p8 0 0 p5 p4 p3 0 0 p0]
	u0 := d.lo & M
	d = d.rsh52()
	// [d u0 t4+(tx<<48) t3 0 0 c] = [p8 0 0 p5 p4 p3 0 0 p0]
	// [d 0 t4+(tx<<48)+(u0<<52) t3 0 0 c] = [p8 0 0 p5 p4 p3 0 0 p0]
	u0 = u0<<4 | tx
	// [d 0 t4+(u0<<48) t3 0 0 c] = [p8 0 0 p5 p4 p3 0 0 p0]
	c = c.addMul(u0, R>>4)
	// [d 0 t4 t3 0 0 c] = [p8 0 0 p5 p4 p3 0 0 p0]
	r0 := c.lo & M
	c = c.rsh52()
	// [d 0 t4 t3 0 c r0] = [p8 0 0 p5 p4 p3 0 0 p0]

	a0 *= 2
	c = c.addMul(a0, a1)
	// [d 0 t4 t3 0 c r0] = [p8 0 0 p5 p4 p3 0 p1 p0]
	d = d.addMul(a2, a4).addMul(a3, a3)
	// [d 0 t4 t3 0 c r0] = [p8 0 p6 p5 p4 p3 0 p1 p0]
	c = c.addMul(d.lo&M, R)
	d = d.rsh52()
	// [d 0 0 t4 t3 0 c r0] = [p8 0 p6 p5 p4 p3 0 p1 p0]
	r1 := c.lo & M
	c = c.rsh52()
	// [d 0 0 t4 t3 c r1 r0] = [p8 0 p6 p5 p4 p3 0 p1 p0]

	c = c.addMul(a0, a2).addMul(a1, a1)
	// [d 0 0 t4 t3 c r1 r0] = [p8 0 p6 p5 p4 p3 p2 p1 p0]
	d = d.addMul(a3, a4)
	// [d 0 0 t4 t3 c r1 r0] = [p8 p7 p6 p5 p4 p3 p2 p1 p0]
	c = c.addMul(d.lo&M, R)
	d = d.rsh52()
	// [d 0 0 0 t4 t3 c r1 r0] = [p8 p7 p6 p5 p4 p3 p2 p1 p0]
	r2 := c.lo & M
	c = c.rsh52()
	// [d 0 0 0 t4 t3+c r2 r1 r0] = [p8 p7 p6 p5 p4 p3 p2 p1 p0]

	c = c.addMul(d.lo, R).add64(t3)
	// [t4 c r2 r1 r0] = [p8 p7 p6 p5 p4 p3 p2 p1 p0]
	r3 := c.lo & M
	c = c.rsh52()
	// [t4+c r3 r2 r1 r0] = [p8 p7 p6 p5 p4 p3 p2 p1 p0]
	c = c.add64(t4)
	// [c r3 r2 r1 r0] = [p8 p7 p6 p5 p4 p3 p2 p1 p0]
	r[0], r[1], r[2], r[3], r[4] = r0, r1, r2, r3, c.lo
}

// cmov is secp256k1_fe_cmov: r = a when flag, in constant time.
func (r *fe) cmov(a *fe, flag bool) {
	mask0 := b2u(flag) + ^uint64(0)
	mask1 := ^mask0
	r.n[0] = r.n[0]&mask0 | a.n[0]&mask1
	r.n[1] = r.n[1]&mask0 | a.n[1]&mask1
	r.n[2] = r.n[2]&mask0 | a.n[2]&mask1
	r.n[3] = r.n[3]&mask0 | a.n[3]&mask1
	r.n[4] = r.n[4]&mask0 | a.n[4]&mask1
}

// cmov is secp256k1_fe_storage_cmov.
func (r *feStorage) cmov(a *feStorage, flag bool) {
	mask0 := b2u(flag) + ^uint64(0)
	mask1 := ^mask0
	r.n[0] = r.n[0]&mask0 | a.n[0]&mask1
	r.n[1] = r.n[1]&mask0 | a.n[1]&mask1
	r.n[2] = r.n[2]&mask0 | a.n[2]&mask1
	r.n[3] = r.n[3]&mask0 | a.n[3]&mask1
}

// toStorage is secp256k1_fe_to_storage. a must be normalized.
func (a *fe) toStorage(r *feStorage) {
	r.n[0] = a.n[0] | a.n[1]<<52
	r.n[1] = a.n[1]>>12 | a.n[2]<<40
	r.n[2] = a.n[2]>>24 | a.n[3]<<28
	r.n[3] = a.n[3]>>36 | a.n[4]<<16
}

// fromStorage is secp256k1_fe_from_storage.
func (r *fe) fromStorage(a *feStorage) {
	r.n[0] = a.n[0] & feM52
	r.n[1] = a.n[0]>>52 | (a.n[1]<<12)&feM52
	r.n[2] = a.n[1]>>40 | (a.n[2]<<24)&feM52
	r.n[3] = a.n[2]>>28 | (a.n[3]<<36)&feM52
	r.n[4] = a.n[3] >> 16
}

// fromSigned62 is secp256k1_fe_from_signed62.
func (r *fe) fromSigned62(a *signed62) {
	const M52 = ^uint64(0) >> 12
	a0, a1, a2, a3, a4 := uint64(a.v[0]), uint64(a.v[1]), uint64(a.v[2]), uint64(a.v[3]), uint64(a.v[4])

	r.n[0] = a0 & M52
	r.n[1] = (a0>>52 | a1<<10) & M52
	r.n[2] = (a1>>42 | a2<<20) & M52
	r.n[3] = (a2>>32 | a3<<30) & M52
	r.n[4] = a3>>22 | a4<<40
}

// toSigned62 is secp256k1_fe_to_signed62. a must be normalized.
func (a *fe) toSigned62(r *signed62) {
	const M62 = ^uint64(0) >> 2
	a0, a1, a2, a3, a4 := a.n[0], a.n[1], a.n[2], a.n[3], a.n[4]

	r.v[0] = int64((a0 | a1<<52) & M62)
	r.v[1] = int64((a1>>10 | a2<<42) & M62)
	r.v[2] = int64((a2>>20 | a3<<32) & M62)
	r.v[3] = int64((a3>>30 | a4<<22) & M62)
	r.v[4] = int64(a4 >> 40)
}

var modinfoFe = modinfo{
	modulus:      signed62{v: [5]int64{-0x1000003D1, 0, 0, 0, 256}},
	modulusInv62: 0x27C7F6E22DDACACF,
}

// inv is secp256k1_fe_inv: r = 1/x in constant time (0 maps to 0).
func (r *fe) inv(x *fe) {
	tmp := *x
	tmp.normalize()
	var s signed62
	tmp.toSigned62(&s)
	modinv64(&s, &modinfoFe)
	r.fromSigned62(&s)
}

// invVar is secp256k1_fe_inv_var: r = 1/x in variable time (0 maps to 0).
func (r *fe) invVar(x *fe) {
	tmp := *x
	tmp.normalizeVar()
	var s signed62
	tmp.toSigned62(&s)
	modinv64Var(&s, &modinfoFe)
	r.fromSigned62(&s)
}

// feEqual is secp256k1_fe_equal: whether a == b mod p. a must have magnitude 1.
func feEqual(a, b *fe) bool {
	var na fe
	na.negate(a, 1)
	na.add(b)
	return na.normalizesToZero()
}

// feEqualVar is secp256k1_fe_equal_var.
func feEqualVar(a, b *fe) bool {
	var na fe
	na.negate(a, 1)
	na.add(b)
	return na.normalizesToZeroVar()
}

// sqrt is secp256k1_fe_sqrt: r = a^((p+1)/4). It returns whether that is a square root of a,
// which is the case exactly when a is a square. a must have magnitude at most 8.
func (r *fe) sqrt(a *fe) bool {
	// The binary representation of (p + 1)/4 has 3 blocks of 1s, with lengths in
	// { 2, 22, 223 }. Use an addition chain to calculate 2^n - 1 for each block:
	// 1, [2], 3, 6, 9, 11, [22], 44, 88, 176, 220, [223]
	var x2, x3, x6, x9, x11, x22, x44, x88, x176, x220, x223, t1 fe

	x2.sqr(a)
	x2.mul(&x2, a)

	x3.sqr(&x2)
	x3.mul(&x3, a)

	x6 = x3
	for j := 0; j < 3; j++ {
		x6.sqr(&x6)
	}
	x6.mul(&x6, &x3)

	x9 = x6
	for j := 0; j < 3; j++ {
		x9.sqr(&x9)
	}
	x9.mul(&x9, &x3)

	x11 = x9
	for j := 0; j < 2; j++ {
		x11.sqr(&x11)
	}
	x11.mul(&x11, &x2)

	x22 = x11
	for j := 0; j < 11; j++ {
		x22.sqr(&x22)
	}
	x22.mul(&x22, &x11)

	x44 = x22
	for j := 0; j < 22; j++ {
		x44.sqr(&x44)
	}
	x44.mul(&x44, &x22)

	x88 = x44
	for j := 0; j < 44; j++ {
		x88.sqr(&x88)
	}
	x88.mul(&x88, &x44)

	x176 = x88
	for j := 0; j < 88; j++ {
		x176.sqr(&x176)
	}
	x176.mul(&x176, &x88)

	x220 = x176
	for j := 0; j < 44; j++ {
		x220.sqr(&x220)
	}
	x220.mul(&x220, &x44)

	x223 = x220
	for j := 0; j < 3; j++ {
		x223.sqr(&x223)
	}
	x223.mul(&x223, &x3)

	// The final result is then assembled using a sliding window over the blocks.
	t1 = x223
	for j := 0; j < 23; j++ {
		t1.sqr(&t1)
	}
	t1.mul(&t1, &x22)
	for j := 0; j < 6; j++ {
		t1.sqr(&t1)
	}
	t1.mul(&t1, &x2)
	t1.sqr(&t1)
	r.sqr(&t1)

	// Check that a square root was actually calculated.
	t1.sqr(r)
	return feEqual(&t1, a)
}

// b2u converts a bool to 0 or 1.
func b2u(b bool) uint64 {
	if b {
		return 1
	}
	return 0
}
