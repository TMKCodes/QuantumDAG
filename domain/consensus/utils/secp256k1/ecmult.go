package secp256k1

import "sync"

// This file ports libsecp256k1's ecmult_impl.h: r = na*A + ng*G with Strauss' algorithm, wNAF
// digits, the GLV endomorphism for A, and precomputed odd multiples of G and 2^128*G. Only the
// single-point path (secp256k1_ecmult) is ported; the multi-point code is not used here.

const (
	// windowA is the wNAF window for the variable point (WINDOW_A).
	windowA = 5
	// windowG is the wNAF window for G (WINDOW_G, ECMULT_WINDOW_SIZE). The cgo package built
	// libsecp256k1 with 15. The window changes speed and memory, never a result.
	windowG = 15

	tableSizeA = 1 << (windowA - 2)
	tableSizeG = 1 << (windowG - 2)

	// wnafBits is WNAF_BITS: the scalars ecmult writes in wNAF have at most 128 bits (after the
	// GLV or 2^128 split), so 129 digits.
	wnafBits = 128
)

// ecmultContext is secp256k1_ecmult_context: odd multiples [1G, 3G, ..., (2*tableSizeG-1)G] and
// the same for 2^128*G, in affine storage form.
type ecmultContext struct {
	preG    []geStorage
	preG128 []geStorage
}

var (
	ecmultCtxOnce sync.Once
	ecmultCtx     *ecmultContext
)

// getEcmultContext builds the tables on first use (secp256k1_ecmult_context_build), which takes a
// few milliseconds, so that programs that never verify do not pay for it.
func getEcmultContext() *ecmultContext {
	ecmultCtxOnce.Do(func() {
		ctx := &ecmultContext{
			preG:    make([]geStorage, tableSizeG),
			preG128: make([]geStorage, tableSizeG),
		}
		var gj gej
		gj.setGe(&geConstG)
		// precompute the tables with odd multiples
		ecmultOddMultiplesTableStorageVar(tableSizeG, ctx.preG, &gj)

		// calculate 2^128*generator
		g128j := gj
		for i := 0; i < 128; i++ {
			g128j.doubleVar(&g128j, nil)
		}
		ecmultOddMultiplesTableStorageVar(tableSizeG, ctx.preG128, &g128j)
		ecmultCtx = ctx
	})
	return ecmultCtx
}

// ecmultOddMultiplesTable is secp256k1_ecmult_odd_multiples_table: fill prej with
// [1*a, 3*a, ..., (2*n-1)*a]. zr[0] receives prej[0].z / a.z and zr[i] = prej[i].z / prej[i-1].z.
// prej's z values are undefined, except for the last one.
func ecmultOddMultiplesTable(n int, prej []gej, zr []fe, a *gej) {
	var d gej
	var aGe, dGe ge

	d.doubleVar(a, nil)

	// Perform the additions on an isomorphism where 'd' is affine: drop the z coordinate of 'd',
	// and scale the 1P starting value's x/y coordinates without changing its z.
	dGe.x = d.x
	dGe.y = d.y
	dGe.infinity = false

	aGe.setGejZinv(a, &d.z)
	prej[0].x = aGe.x
	prej[0].y = aGe.y
	prej[0].z = a.z
	prej[0].infinity = false

	zr[0] = d.z
	for i := 1; i < n; i++ {
		prej[i].addGeVar(&prej[i-1], &dGe, &zr[i])
	}

	// Each point in 'prej' has a z coordinate too small by a factor of 'd.z'. Only the final
	// point's z coordinate is actually used though, so just update that.
	prej[n-1].z.mul(&prej[n-1].z, &d.z)
}

// ecmultOddMultiplesTableStorageVar is secp256k1_ecmult_odd_multiples_table_storage_var: fill pre
// with the affine odd multiples [1*a, 3*a, ..., (2*n-1)*a], using a single inversion.
func ecmultOddMultiplesTableStorageVar(n int, pre []geStorage, a *gej) {
	var d gej
	var dGe, pGe ge
	var pj gej
	var zi, zr, dxOverDzSquared fe

	d.doubleVar(a, nil)

	// First, we perform all the additions in an isomorphic curve obtained by multiplying all `z`
	// coordinates by 1/`d.z`. In these coordinates `d` is affine so we can use
	// `secp256k1_gej_add_ge_var` to perform the additions. For each addition, we store the
	// resulting y-coordinate and the z-ratio, since we only have enough memory to store two field
	// elements. These are sufficient to efficiently undo the isomorphism and recompute all the
	// `x`s.
	dGe.x = d.x
	dGe.y = d.y
	dGe.infinity = false

	pGe.setGejZinv(a, &d.z)
	pj.x = pGe.x
	pj.y = pGe.y
	pj.z = a.z
	pj.infinity = false

	for i := 0; i < n-1; i++ {
		pj.y.normalizeVar()
		pj.y.toStorage(&pre[i].y)
		pj.addGeVar(&pj, &dGe, &zr)
		zr.normalizeVar()
		zr.toStorage(&pre[i].x)
	}

	// Invert d.z in the same batch, preserving pj.z so we can extract 1/d.z
	zi.mul(&pj.z, &d.z)
	zi.invVar(&zi)

	// Directly set `pre[n - 1]` to `pj`, saving the inverted z-coordinate so that we can combine
	// it with the saved z-ratios to compute the other zs without any more inversions.
	pGe.setGejZinv(&pj, &zi)
	pGe.toStorage(&pre[n-1])

	// Compute the actual x-coordinate of D, which will be needed below.
	d.z.mul(&zi, &pj.z) // d.z = 1/d.z
	dxOverDzSquared.sqr(&d.z)
	dxOverDzSquared.mul(&dxOverDzSquared, &d.x)

	// Going into the second loop, we have set `pre[n-1]` to its final affine form, but still
	// need to set `pre[i]` for `i` in 0 through `n-2`. All subsequent inverse-z-coordinates are
	// obtained by multiplying zi by successive z-ratios. The stored x of pre[i] is the z-ratio
	// rzr = d_x * z^2 / d_z^2 - x (on the isomorphic curve), so the affine
	// X = dx_over_dz_squared - rzr * zi2.
	i := n - 1
	for i > 0 {
		var zi2, zi3 fe
		i--

		pGe.fromStorage(&pre[i])

		// For each remaining point, we extract the z-ratio from the stored x-coordinate, compute
		// its z^-1 from that, and compute the full point from that.
		rzr := pGe.x
		zi.mul(&zi, &rzr)
		zi2.sqr(&zi)
		zi3.mul(&zi2, &zi)
		pGe.x.mul(&rzr, &zi2)
		pGe.x.negate(&pGe.x, 1)
		pGe.x.add(&dxOverDzSquared)
		// y is stored_y/z^3, as we expect
		pGe.y.mul(&pGe.y, &zi3)
		// Store
		pGe.toStorage(&pre[i])
	}
}

// ecmultTableGetGe is ECMULT_TABLE_GET_GE: the odd multiple n (negative for its negation).
func ecmultTableGetGe(r *ge, pre []ge, n int) {
	if n > 0 {
		*r = pre[(n-1)/2]
	} else {
		*r = pre[(-n-1)/2]
		r.y.negate(&r.y, 1)
	}
}

// ecmultTableGetGeStorage is ECMULT_TABLE_GET_GE_STORAGE.
func ecmultTableGetGeStorage(r *ge, pre []geStorage, n int) {
	if n > 0 {
		r.fromStorage(&pre[(n-1)/2])
	} else {
		r.fromStorage(&pre[(-n-1)/2])
		r.y.negate(&r.y, 1)
	}
}

// ecmultWnaf is secp256k1_ecmult_wnaf: write a in wNAF with window w, as sum(2^i * wnaf[i]).
// Each digit is 0 or odd in (-2^(w-1), 2^(w-1)), and two nonzero digits are at least w-1 zeros
// apart. It returns the index of the highest nonzero digit plus one.
func ecmultWnaf(wnaf []int, length int, a *scalar, w uint) int {
	var s scalar
	lastSetBit := -1
	bit := 0
	sign := 1
	carry := 0

	for i := 0; i < length; i++ {
		wnaf[i] = 0
	}

	s = *a
	if s.getBits(255, 1) != 0 {
		s.negate(&s)
		sign = -1
	}

	for bit < length {
		if s.getBits(uint(bit), 1) == uint64(carry) {
			bit++
			continue
		}

		now := int(w)
		if now > length-bit {
			now = length - bit
		}

		word := int(s.getBitsVar(uint(bit), uint(now))) + carry

		carry = (word >> (w - 1)) & 1
		word -= carry << w

		wnaf[bit] = sign * word
		lastSetBit = bit

		bit += now
	}
	if carry != 0 {
		panic("secp256k1: wNAF conversion left a carry")
	}
	for bit < 256 {
		if s.getBits(uint(bit), 1) != 0 {
			panic("secp256k1: wNAF conversion did not cover the scalar")
		}
		bit++
	}
	return lastSetBit + 1
}

// ecmult is secp256k1_ecmult, secp256k1_ecmult_strauss_wnaf with one point: r = na*a + ng*G.
// r may be a.
func ecmult(r *gej, a *gej, na, ng *scalar) {
	ctx := getEcmultContext()

	var tmpa ge
	var z fe
	var prej [tableSizeA]gej
	var zr [tableSizeA]fe
	var preA, preALam [tableSizeA]ge
	var na1, naLam scalar
	var wnafNa1, wnafNaLam [wnafBits + 1]int
	bitsNa1, bitsNaLam := 0, 0
	// Splitted G factors.
	var ng1, ng128 scalar
	var wnafNg1, wnafNg128 [wnafBits + 1]int
	bitsNg1, bitsNg128 := 0, 0
	bits := 0

	usePoint := !na.isZero() && !a.infinity
	if usePoint {
		// split na into na_1 and na_lam (where na = na_1 + na_lam*lambda, and na_1 and na_lam are
		// ~128 bit)
		scalarSplitLambda(&na1, &naLam, na)

		// build wnaf representation for na_1 and na_lam.
		bitsNa1 = ecmultWnaf(wnafNa1[:], wnafBits+1, &na1, windowA)
		bitsNaLam = ecmultWnaf(wnafNaLam[:], wnafBits+1, &naLam, windowA)
		bits = max(bits, bitsNa1, bitsNaLam)

		// Calculate odd multiples of a. All multiples are brought to the same Z 'denominator',
		// which is stored in Z. Due to secp256k1' isomorphism we can do all operations pretending
		// that the Z coordinate was 1, use affine addition formulae, and correct the Z coordinate
		// of the result once at the end. The exception is the precomputed G table points, which
		// are actually affine. Compared to the base used for other points, they have a Z ratio of
		// 1/Z, so we can use secp256k1_gej_add_zinv_var, which uses the same isomorphism to
		// efficiently add with a known Z inverse.
		ecmultOddMultiplesTable(tableSizeA, prej[:], zr[:], a)
		geGlobalzSetTableGej(preA[:], &z, prej[:], zr[:])

		for i := 0; i < tableSizeA; i++ {
			preALam[i].mulLambda(&preA[i])
		}
	} else {
		z.setInt(1)
	}

	if ng != nil {
		// split ng into ng_1 and ng_128 (where gn = gn_1 + gn_128*2^128, and gn_1 and gn_128 are
		// ~128 bit)
		scalarSplit128(&ng1, &ng128, ng)

		// Build wnaf representation for ng_1 and ng_128
		bitsNg1 = ecmultWnaf(wnafNg1[:], wnafBits+1, &ng1, windowG)
		bitsNg128 = ecmultWnaf(wnafNg128[:], wnafBits+1, &ng128, windowG)
		bits = max(bits, bitsNg1, bitsNg128)
	}

	r.setInfinity()

	for i := bits - 1; i >= 0; i-- {
		r.doubleVar(r, nil)
		if usePoint {
			if n := wnafNa1[i]; i < bitsNa1 && n != 0 {
				ecmultTableGetGe(&tmpa, preA[:], n)
				r.addGeVar(r, &tmpa, nil)
			}
			if n := wnafNaLam[i]; i < bitsNaLam && n != 0 {
				ecmultTableGetGe(&tmpa, preALam[:], n)
				r.addGeVar(r, &tmpa, nil)
			}
		}
		if n := wnafNg1[i]; i < bitsNg1 && n != 0 {
			ecmultTableGetGeStorage(&tmpa, ctx.preG, n)
			r.addZinvVar(r, &tmpa, &z)
		}
		if n := wnafNg128[i]; i < bitsNg128 && n != 0 {
			ecmultTableGetGeStorage(&tmpa, ctx.preG128, n)
			r.addZinvVar(r, &tmpa, &z)
		}
	}

	if !r.infinity {
		r.z.mul(&r.z, &z)
	}
}
