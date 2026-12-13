package secp256k1

import "math/bits"

// This file ports libsecp256k1's modinv64_impl.h: modular inversion with the safegcd algorithm of
// Bernstein and Yang, in the variant with 62 divsteps per round. See doc/safegcd_implementation.md
// in libsecp256k1 for the explanation the C comments refer to.

// signed62 is secp256k1_modinv64_signed62: a signed number in 5 limbs of 62 bits,
// v[0] + v[1]*2^62 + ... + v[4]*2^248.
type signed62 struct {
	v [5]int64
}

// modinfo is secp256k1_modinv64_modinfo.
type modinfo struct {
	// The modulus in signed62 notation, must be odd and in [3, 2^256].
	modulus signed62
	// modulus^{-1} mod 2^62
	modulusInv62 uint64
}

// trans2x2 is secp256k1_modinv64_trans2x2, the transition matrix [u v; q r].
type trans2x2 struct {
	u, v, q, r int64
}

const m62 = int64(^uint64(0) >> 2)

// modinv64Normalize62 is secp256k1_modinv64_normalize_62: take r from (-2*modulus, modulus) to
// [0, modulus), negated when sign is negative.
func modinv64Normalize62(r *signed62, sign int64, info *modinfo) {
	r0, r1, r2, r3, r4 := r.v[0], r.v[1], r.v[2], r.v[3], r.v[4]

	// In a first step, add the modulus if the input is negative, and then negate if requested.
	// This brings r from range (-2*modulus,modulus) to range (-modulus,modulus). As all input
	// limbs are in range (-2^62,2^62), this cannot overflow an int64_t.
	condAdd := r4 >> 63
	r0 += info.modulus.v[0] & condAdd
	r1 += info.modulus.v[1] & condAdd
	r2 += info.modulus.v[2] & condAdd
	r3 += info.modulus.v[3] & condAdd
	r4 += info.modulus.v[4] & condAdd
	condNegate := sign >> 63
	r0 = (r0 ^ condNegate) - condNegate
	r1 = (r1 ^ condNegate) - condNegate
	r2 = (r2 ^ condNegate) - condNegate
	r3 = (r3 ^ condNegate) - condNegate
	r4 = (r4 ^ condNegate) - condNegate
	// Propagate the top bits, to bring limbs back to range (-2^62,2^62).
	r1 += r0 >> 62
	r0 &= m62
	r2 += r1 >> 62
	r1 &= m62
	r3 += r2 >> 62
	r2 &= m62
	r4 += r3 >> 62
	r3 &= m62

	// In a second step add the modulus again if the result is still negative, bringing
	// r to range [0,modulus).
	condAdd = r4 >> 63
	r0 += info.modulus.v[0] & condAdd
	r1 += info.modulus.v[1] & condAdd
	r2 += info.modulus.v[2] & condAdd
	r3 += info.modulus.v[3] & condAdd
	r4 += info.modulus.v[4] & condAdd
	// And propagate again.
	r1 += r0 >> 62
	r0 &= m62
	r2 += r1 >> 62
	r1 &= m62
	r3 += r2 >> 62
	r2 &= m62
	r4 += r3 >> 62
	r3 &= m62

	r.v = [5]int64{r0, r1, r2, r3, r4}
}

// modinv64Divsteps62 is secp256k1_modinv64_divsteps_62: the transition matrix and eta for 62
// divsteps, in constant time.
func modinv64Divsteps62(eta int64, f0, g0 uint64, t *trans2x2) int64 {
	// u,v,q,r are the elements of the transformation matrix being built up, starting with the
	// identity matrix. Semantically they are signed integers in range [-2^62,2^62], but here
	// represented as unsigned mod 2^64.
	u, v, q, r := uint64(1), uint64(0), uint64(0), uint64(1)
	f, g := f0, g0
	for i := 0; i < 62; i++ {
		c1 := uint64(eta >> 63)
		c2 := -(g & 1)
		x := (f ^ c1) - c1
		y := (u ^ c1) - c1
		z := (v ^ c1) - c1
		g += x & c2
		q += y & c2
		r += z & c2
		c1 &= c2
		eta = (eta ^ int64(c1)) - (int64(c1) + 1)
		f += g & c1
		u += q & c1
		v += r & c1
		g >>= 1
		u <<= 1
		v <<= 1
	}
	t.u = int64(u)
	t.v = int64(v)
	t.q = int64(q)
	t.r = int64(r)
	return eta
}

// modinv64Divsteps62Var is secp256k1_modinv64_divsteps_62_var.
func modinv64Divsteps62Var(eta int64, f0, g0 uint64, t *trans2x2) int64 {
	u, v, q, r := uint64(1), uint64(0), uint64(0), uint64(1)
	f, g := f0, g0
	i := 62
	for {
		// Use a sentinel bit to count zeros only up to i.
		zeros := bits.TrailingZeros64(g | (^uint64(0) << uint(i)))
		// Perform zeros divsteps at once; they all just divide g by two.
		g >>= uint(zeros)
		u <<= uint(zeros)
		v <<= uint(zeros)
		eta -= int64(zeros)
		i -= zeros
		// We're done once we've done 62 divsteps.
		if i == 0 {
			break
		}
		var limit int
		var m, w uint64
		// If eta is negative, negate it and replace f,g with g,-f.
		if eta < 0 {
			eta = -eta
			f, g = g, -f
			u, q = q, -u
			v, r = r, -v
			// Use a formula to cancel out up to 6 bits of g. Also, no more than i can be cancelled
			// out (as we'd be done before that point), and no more than eta+1 can be done as its
			// sign will flip again once that happens.
			limit = int(eta) + 1
			if limit > i {
				limit = i
			}
			m = (^uint64(0) >> uint(64-limit)) & 63
			// Find what multiple of f must be added to g to cancel its bottom min(limit, 6) bits.
			w = uint64(uint32(f*g*(f*f-2))) & m
		} else {
			// In this branch, use a simpler formula that only lets us cancel up to 4 bits of g, as
			// eta tends to be smaller here.
			limit = int(eta) + 1
			if limit > i {
				limit = i
			}
			m = (^uint64(0) >> uint(64-limit)) & 15
			// Find what multiple of f must be added to g to cancel its bottom min(limit, 4) bits.
			w32 := uint32(f + (((f + 1) & 4) << 1))
			w = (uint64(-w32) * g) & m
		}
		g += f * w
		q += u * w
		r += v * w
	}
	t.u = int64(u)
	t.v = int64(v)
	t.q = int64(q)
	t.r = int64(r)
	return eta
}

// modinv64UpdateDE62 is secp256k1_modinv64_update_de_62: compute (t/2^62) * [d, e] mod modulus.
// On input and output, d and e are in range (-2*modulus,modulus).
func modinv64UpdateDE62(d, e *signed62, t *trans2x2, info *modinfo) {
	d0, d1, d2, d3, d4 := d.v[0], d.v[1], d.v[2], d.v[3], d.v[4]
	e0, e1, e2, e3, e4 := e.v[0], e.v[1], e.v[2], e.v[3], e.v[4]
	u, v, q, r := t.u, t.v, t.q, t.r

	// [md,me] start as zero; plus [u,q] if d is negative; plus [v,r] if e is negative.
	sd := d4 >> 63
	se := e4 >> 63
	md := (u & sd) + (v & se)
	me := (q & sd) + (r & se)
	// Begin computing t*[d,e].
	cd := mulI128(u, d0).addMul(v, e0)
	ce := mulI128(q, d0).addMul(r, e0)
	// Correct md,me so that t*[d,e]+modulus*[md,me] has 62 zero bottom bits.
	md -= int64((info.modulusInv62*cd.lo + uint64(md)) & uint64(m62))
	me -= int64((info.modulusInv62*ce.lo + uint64(me)) & uint64(m62))
	// Update the beginning of computation for t*[d,e]+modulus*[md,me] now md,me are known.
	cd = cd.addMul(info.modulus.v[0], md)
	ce = ce.addMul(info.modulus.v[0], me)
	// Verify that the low 62 bits of the computation are indeed zero, and then throw them away.
	cd = cd.sar62()
	ce = ce.sar62()
	// Compute limb 1 of t*[d,e]+modulus*[md,me], and store it as output limb 0 (= down shift).
	cd = cd.addMul(u, d1).addMul(v, e1)
	ce = ce.addMul(q, d1).addMul(r, e1)
	if info.modulus.v[1] != 0 { // Optimize for the case where limb of modulus is zero.
		cd = cd.addMul(info.modulus.v[1], md)
		ce = ce.addMul(info.modulus.v[1], me)
	}
	d.v[0] = cd.low() & m62
	cd = cd.sar62()
	e.v[0] = ce.low() & m62
	ce = ce.sar62()
	// Compute limb 2 of t*[d,e]+modulus*[md,me], and store it as output limb 1.
	cd = cd.addMul(u, d2).addMul(v, e2)
	ce = ce.addMul(q, d2).addMul(r, e2)
	if info.modulus.v[2] != 0 {
		cd = cd.addMul(info.modulus.v[2], md)
		ce = ce.addMul(info.modulus.v[2], me)
	}
	d.v[1] = cd.low() & m62
	cd = cd.sar62()
	e.v[1] = ce.low() & m62
	ce = ce.sar62()
	// Compute limb 3 of t*[d,e]+modulus*[md,me], and store it as output limb 2.
	cd = cd.addMul(u, d3).addMul(v, e3)
	ce = ce.addMul(q, d3).addMul(r, e3)
	if info.modulus.v[3] != 0 {
		cd = cd.addMul(info.modulus.v[3], md)
		ce = ce.addMul(info.modulus.v[3], me)
	}
	d.v[2] = cd.low() & m62
	cd = cd.sar62()
	e.v[2] = ce.low() & m62
	ce = ce.sar62()
	// Compute limb 4 of t*[d,e]+modulus*[md,me], and store it as output limb 3.
	cd = cd.addMul(u, d4).addMul(v, e4)
	ce = ce.addMul(q, d4).addMul(r, e4)
	cd = cd.addMul(info.modulus.v[4], md)
	ce = ce.addMul(info.modulus.v[4], me)
	d.v[3] = cd.low() & m62
	cd = cd.sar62()
	e.v[3] = ce.low() & m62
	ce = ce.sar62()
	// What remains is limb 5 of t*[d,e]+modulus*[md,me]; store it as output limb 4.
	d.v[4] = cd.low()
	e.v[4] = ce.low()
}

// modinv64UpdateFG62 is secp256k1_modinv64_update_fg_62: compute (t/2^62) * [f, g].
func modinv64UpdateFG62(f, g *signed62, t *trans2x2) {
	f0, f1, f2, f3, f4 := f.v[0], f.v[1], f.v[2], f.v[3], f.v[4]
	g0, g1, g2, g3, g4 := g.v[0], g.v[1], g.v[2], g.v[3], g.v[4]
	u, v, q, r := t.u, t.v, t.q, t.r

	// Start computing t*[f,g].
	cf := mulI128(u, f0).addMul(v, g0)
	cg := mulI128(q, f0).addMul(r, g0)
	// Verify that the bottom 62 bits of the result are zero, and then throw them away.
	cf = cf.sar62()
	cg = cg.sar62()
	// Compute limb 1 of t*[f,g], and store it as output limb 0 (= down shift).
	cf = cf.addMul(u, f1).addMul(v, g1)
	cg = cg.addMul(q, f1).addMul(r, g1)
	f.v[0] = cf.low() & m62
	cf = cf.sar62()
	g.v[0] = cg.low() & m62
	cg = cg.sar62()
	// Compute limb 2 of t*[f,g], and store it as output limb 1.
	cf = cf.addMul(u, f2).addMul(v, g2)
	cg = cg.addMul(q, f2).addMul(r, g2)
	f.v[1] = cf.low() & m62
	cf = cf.sar62()
	g.v[1] = cg.low() & m62
	cg = cg.sar62()
	// Compute limb 3 of t*[f,g], and store it as output limb 2.
	cf = cf.addMul(u, f3).addMul(v, g3)
	cg = cg.addMul(q, f3).addMul(r, g3)
	f.v[2] = cf.low() & m62
	cf = cf.sar62()
	g.v[2] = cg.low() & m62
	cg = cg.sar62()
	// Compute limb 4 of t*[f,g], and store it as output limb 3.
	cf = cf.addMul(u, f4).addMul(v, g4)
	cg = cg.addMul(q, f4).addMul(r, g4)
	f.v[3] = cf.low() & m62
	cf = cf.sar62()
	g.v[3] = cg.low() & m62
	cg = cg.sar62()
	// What remains is limb 5 of t*[f,g]; store it as output limb 4.
	f.v[4] = cf.low()
	g.v[4] = cg.low()
}

// modinv64UpdateFG62Var is secp256k1_modinv64_update_fg_62_var: update_fg on the first len limbs.
func modinv64UpdateFG62Var(length int, f, g *signed62, t *trans2x2) {
	u, v, q, r := t.u, t.v, t.q, t.r

	// Start computing t*[f,g].
	fi := f.v[0]
	gi := g.v[0]
	cf := mulI128(u, fi).addMul(v, gi)
	cg := mulI128(q, fi).addMul(r, gi)
	// Verify that the bottom 62 bits of the result are zero, and then throw them away.
	cf = cf.sar62()
	cg = cg.sar62()
	// Now iteratively compute limb i=1..len of t*[f,g], and store them in output limb i-1 (shifting
	// down by 62 bits).
	for i := 1; i < length; i++ {
		fi = f.v[i]
		gi = g.v[i]
		cf = cf.addMul(u, fi).addMul(v, gi)
		cg = cg.addMul(q, fi).addMul(r, gi)
		f.v[i-1] = cf.low() & m62
		cf = cf.sar62()
		g.v[i-1] = cg.low() & m62
		cg = cg.sar62()
	}
	// What remains is limb (len) of t*[f,g]; store it as output limb (len-1).
	f.v[length-1] = cf.low()
	g.v[length-1] = cg.low()
}

// modinv64 is secp256k1_modinv64: x = 1/x mod modulus, in constant time. An input of 0 gives 0.
func modinv64(x *signed62, info *modinfo) {
	// Start with d=0, e=1, f=modulus, g=x, eta=-1.
	d := signed62{}
	e := signed62{v: [5]int64{1, 0, 0, 0, 0}}
	f := info.modulus
	g := *x
	eta := int64(-1)

	// Do 12 iterations of 62 divsteps each = 744 divsteps. 724 suffices for 256-bit inputs.
	for i := 0; i < 12; i++ {
		var t trans2x2
		eta = modinv64Divsteps62(eta, uint64(f.v[0]), uint64(g.v[0]), &t)
		modinv64UpdateDE62(&d, &e, &t, info)
		modinv64UpdateFG62(&f, &g, &t)
	}

	// At this point sufficient iterations have been performed that g must have reached 0
	// and (if g was not originally 0) f must now equal +/- GCD of the initial f, g
	// values i.e. +/- 1, and d now contains +/- the modular inverse.
	modinv64Normalize62(&d, f.v[4], info)
	*x = d
}

// modinv64Var is secp256k1_modinv64_var: x = 1/x mod modulus, in variable time.
func modinv64Var(x *signed62, info *modinfo) {
	d := signed62{}
	e := signed62{v: [5]int64{1, 0, 0, 0, 0}}
	f := info.modulus
	g := *x
	length := 5
	eta := int64(-1)

	// Do iterations of 62 divsteps each until g=0.
	for {
		var t trans2x2
		eta = modinv64Divsteps62Var(eta, uint64(f.v[0]), uint64(g.v[0]), &t)
		modinv64UpdateDE62(&d, &e, &t, info)
		modinv64UpdateFG62Var(length, &f, &g, &t)
		// If the bottom limb of g is zero, there is a chance that g=0.
		if g.v[0] == 0 {
			cond := int64(0)
			for j := 1; j < length; j++ {
				cond |= g.v[j]
			}
			// If so, we're done.
			if cond == 0 {
				break
			}
		}

		// Determine if len>1 and limb (len-1) of both f and g is 0 or -1.
		fn := f.v[length-1]
		gn := g.v[length-1]
		cond := (int64(length) - 2) >> 63
		cond |= fn ^ (fn >> 63)
		cond |= gn ^ (gn >> 63)
		// If so, reduce length, propagating the sign of f and g's top limb into the one below.
		if cond == 0 {
			f.v[length-2] |= int64(uint64(fn) << 62)
			g.v[length-2] |= int64(uint64(gn) << 62)
			length--
		}
	}

	// At this point g is 0 and (if g was not originally 0) f must now equal +/- GCD of
	// the initial f, g values i.e. +/- 1, and d now contains +/- the modular inverse.
	modinv64Normalize62(&d, f.v[length-1], info)
	*x = d
}
