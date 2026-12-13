package secp256k1

// This file ports libsecp256k1's group_impl.h: points on y^2 = x^3 + 7 in affine (ge) and Jacobian
// (gej) coordinates. The formulas, including where they normalize and with which magnitudes they
// negate, are the C ones.

// ge is secp256k1_ge, an affine point.
type ge struct {
	x, y     fe
	infinity bool
}

// gej is secp256k1_gej, a Jacobian point: (x/z^2, y/z^3).
type gej struct {
	x, y, z  fe
	infinity bool
}

// geStorage is secp256k1_ge_storage.
type geStorage struct {
	x, y feStorage
}

// geConstG is the generator, value 'g' defined in "Standards for Efficient Cryptography" (SEC2)
// 2.7.1.
var geConstG = ge{
	x: feConst(0x79BE667E, 0xF9DCBBAC, 0x55A06295, 0xCE870B07, 0x029BFCDB, 0x2DCE28D9, 0x59F2815B, 0x16F81798),
	y: feConst(0x483ADA77, 0x26A3C465, 0x5DA4FBFC, 0x0E1108A8, 0xFD17B448, 0xA6855419, 0x9C47D08F, 0xFB10D4B8),
}

// setGejZinv is secp256k1_ge_set_gej_zinv: r = a with the known inverse zi of a.z.
func (r *ge) setGejZinv(a *gej, zi *fe) {
	var zi2, zi3 fe
	zi2.sqr(zi)
	zi3.mul(&zi2, zi)
	r.x.mul(&a.x, &zi2)
	r.y.mul(&a.y, &zi3)
	r.infinity = a.infinity
}

func (r *ge) setXY(x, y *fe) {
	r.infinity = false
	r.x = *x
	r.y = *y
}

// neg is secp256k1_ge_neg.
func (r *ge) neg(a *ge) {
	*r = *a
	r.y.normalizeWeak()
	r.y.negate(&r.y, 1)
}

// setGej is secp256k1_ge_set_gej: convert to affine in constant time. It modifies a.
func (r *ge) setGej(a *gej) {
	var z2, z3 fe
	r.infinity = a.infinity
	a.z.inv(&a.z)
	z2.sqr(&a.z)
	z3.mul(&a.z, &z2)
	a.x.mul(&a.x, &z2)
	a.y.mul(&a.y, &z3)
	a.z.setInt(1)
	r.x = a.x
	r.y = a.y
}

// setGejVar is secp256k1_ge_set_gej_var: convert to affine in variable time. It modifies a.
func (r *ge) setGejVar(a *gej) {
	var z2, z3 fe
	r.infinity = a.infinity
	if a.infinity {
		return
	}
	a.z.invVar(&a.z)
	z2.sqr(&a.z)
	z3.mul(&a.z, &z2)
	a.x.mul(&a.x, &z2)
	a.y.mul(&a.y, &z3)
	a.z.setInt(1)
	r.x = a.x
	r.y = a.y
}

// geSetAllGejVar is secp256k1_ge_set_all_gej_var: convert many points with one inversion.
func geSetAllGejVar(r []ge, a []gej) {
	var u fe
	lastI := -1

	for i := range a {
		if !a[i].infinity {
			// Use destination's x coordinates as scratch space
			if lastI == -1 {
				r[i].x = a[i].z
			} else {
				r[i].x.mul(&r[lastI].x, &a[i].z)
			}
			lastI = i
		}
	}
	if lastI == -1 {
		return
	}
	u.invVar(&r[lastI].x)

	i := lastI
	for i > 0 {
		i--
		if !a[i].infinity {
			r[lastI].x.mul(&r[i].x, &u)
			u.mul(&u, &a[lastI].z)
			lastI = i
		}
	}
	r[lastI].x = u

	for i := range a {
		r[i].infinity = a[i].infinity
		if !a[i].infinity {
			zinv := r[i].x
			r[i].setGejZinv(&a[i], &zinv)
		}
	}
}

// geGlobalzSetTableGej is secp256k1_ge_globalz_set_table_gej: bring a table of points to a common
// z, using the z ratios zr; the common z goes to globalz.
func geGlobalzSetTableGej(r []ge, globalz *fe, a []gej, zr []fe) {
	length := len(a)
	if length == 0 {
		return
	}
	i := length - 1
	// The z of the final point gives us the "global Z" for the table.
	r[i].x = a[i].x
	r[i].y = a[i].y
	// Ensure all y values are in weak normal form for fast negation of points
	r[i].y.normalizeWeak()
	*globalz = a[i].z
	r[i].infinity = false
	zs := zr[i]

	// Work our way backwards, using the z-ratios to scale the x/y values.
	for i > 0 {
		if i != length-1 {
			zs.mul(&zs, &zr[i])
		}
		i--
		r[i].setGejZinv(&a[i], &zs)
	}
}

func (r *gej) setInfinity() {
	r.infinity = true
	r.x.clear()
	r.y.clear()
	r.z.clear()
}

func (r *ge) clear() {
	r.infinity = false
	r.x.clear()
	r.y.clear()
}

// setXOVar is secp256k1_ge_set_xo_var: the point with x coordinate x and the given y parity. It
// fails when x^3 + 7 is not a square.
func (r *ge) setXOVar(x *fe, odd bool) bool {
	var x2, x3 fe
	r.x = *x
	x2.sqr(x)
	x3.mul(x, &x2)
	r.infinity = false
	x3.add(&feConstB)
	if !r.y.sqrt(&x3) {
		return false
	}
	r.y.normalizeVar()
	if r.y.isOdd() != odd {
		r.y.negate(&r.y, 1)
	}
	return true
}

// setGe is secp256k1_gej_set_ge.
func (r *gej) setGe(a *ge) {
	r.infinity = a.infinity
	r.x = a.x
	r.y = a.y
	r.z.setInt(1)
}

// gejEqXVar is secp256k1_gej_eq_x_var: whether the affine x of a equals x. x must be normalized.
func gejEqXVar(x *fe, a *gej) bool {
	var r, r2 fe
	r.sqr(&a.z)
	r.mul(&r, x)
	r2 = a.x
	r2.normalizeWeak()
	return feEqualVar(&r, &r2)
}

// neg is secp256k1_gej_neg.
func (r *gej) neg(a *gej) {
	r.infinity = a.infinity
	r.x = a.x
	r.y = a.y
	r.z = a.z
	r.y.normalizeWeak()
	r.y.negate(&r.y, 1)
}

// isValidVar is secp256k1_ge_is_valid_var: whether a is on the curve.
func (a *ge) isValidVar() bool {
	var y2, x3 fe
	if a.infinity {
		return false
	}
	// y^2 = x^3 + 7
	y2.sqr(&a.y)
	x3.sqr(&a.x)
	x3.mul(&x3, &a.x)
	x3.add(&feConstB)
	x3.normalizeWeak()
	return feEqualVar(&y2, &x3)
}

// double is secp256k1_gej_double. Operations: 3 mul, 4 sqr, 0 normalize, 12 mul_int/add/negate.
func (r *gej) double(a *gej) {
	var t1, t2, t3, t4 fe

	r.infinity = a.infinity

	r.z.mul(&a.z, &a.y)
	r.z.mulInt(2) // Z' = 2*Y*Z (2)
	t1.sqr(&a.x)
	t1.mulInt(3) // T1 = 3*X^2 (3)
	t2.sqr(&t1)  // T2 = 9*X^4 (1)
	t3.sqr(&a.y)
	t3.mulInt(2) // T3 = 2*Y^2 (2)
	t4.sqr(&t3)
	t4.mulInt(2)      // T4 = 8*Y^4 (2)
	t3.mul(&t3, &a.x) // T3 = 2*X*Y^2 (1)
	r.x = t3
	r.x.mulInt(4)       // X' = 8*X*Y^2 (4)
	r.x.negate(&r.x, 4) // X' = -8*X*Y^2 (5)
	r.x.add(&t2)        // X' = 9*X^4 - 8*X*Y^2 (6)
	t2.negate(&t2, 1)   // T2 = -9*X^4 (2)
	t3.mulInt(6)        // T3 = 12*X*Y^2 (6)
	t3.add(&t2)         // T3 = 12*X*Y^2 - 9*X^4 (8)
	r.y.mul(&t1, &t3)   // Y' = 36*X^3*Y^2 - 27*X^6 (1)
	t2.negate(&t4, 2)   // T2 = -8*Y^4 (3)
	r.y.add(&t2)        // Y' = 36*X^3*Y^2 - 27*X^6 - 8*Y^4 (4)
}

// doubleVar is secp256k1_gej_double_var. When rzr is not nil it receives r.z/a.z.
//
// For secp256k1, 2Q is infinity if and only if Q is infinity: Q.y == 0 would need x^3 == -7, and
// -7 has no cube root mod p.
func (r *gej) doubleVar(a *gej, rzr *fe) {
	if a.infinity {
		r.infinity = true
		if rzr != nil {
			rzr.setInt(1)
		}
		return
	}

	if rzr != nil {
		*rzr = a.y
		rzr.normalizeWeak()
		rzr.mulInt(2)
	}

	r.double(a)
}

// addVar is secp256k1_gej_add_var. Operations: 12 mul, 4 sqr, 2 normalize, 12 mul_int/add/negate.
func (r *gej) addVar(a, b *gej, rzr *fe) {
	var z22, z12, u1, u2, s1, s2, h, i, i2, h2, h3, t fe

	if a.infinity {
		*r = *b
		return
	}

	if b.infinity {
		if rzr != nil {
			rzr.setInt(1)
		}
		*r = *a
		return
	}

	r.infinity = false
	z22.sqr(&b.z)
	z12.sqr(&a.z)
	u1.mul(&a.x, &z22)
	u2.mul(&b.x, &z12)
	s1.mul(&a.y, &z22)
	s1.mul(&s1, &b.z)
	s2.mul(&b.y, &z12)
	s2.mul(&s2, &a.z)
	h.negate(&u1, 1)
	h.add(&u2)
	i.negate(&s1, 1)
	i.add(&s2)
	if h.normalizesToZeroVar() {
		if i.normalizesToZeroVar() {
			r.doubleVar(a, rzr)
		} else {
			if rzr != nil {
				rzr.setInt(0)
			}
			r.setInfinity()
		}
		return
	}
	i2.sqr(&i)
	h2.sqr(&h)
	h3.mul(&h, &h2)
	h.mul(&h, &b.z)
	if rzr != nil {
		*rzr = h
	}
	r.z.mul(&a.z, &h)
	t.mul(&u1, &h2)
	r.x = t
	r.x.mulInt(2)
	r.x.add(&h3)
	r.x.negate(&r.x, 3)
	r.x.add(&i2)
	r.y.negate(&r.x, 5)
	r.y.add(&t)
	r.y.mul(&r.y, &i)
	h3.mul(&h3, &s1)
	h3.negate(&h3, 1)
	r.y.add(&h3)
}

// addGeVar is secp256k1_gej_add_ge_var: r = a + b for an affine b. Operations: 8 mul, 3 sqr,
// 4 normalize, 12 mul_int/add/negate.
func (r *gej) addGeVar(a *gej, b *ge, rzr *fe) {
	var z12, u1, u2, s1, s2, h, i, i2, h2, h3, t fe
	if a.infinity {
		r.setGe(b)
		return
	}
	if b.infinity {
		if rzr != nil {
			rzr.setInt(1)
		}
		*r = *a
		return
	}
	r.infinity = false

	z12.sqr(&a.z)
	u1 = a.x
	u1.normalizeWeak()
	u2.mul(&b.x, &z12)
	s1 = a.y
	s1.normalizeWeak()
	s2.mul(&b.y, &z12)
	s2.mul(&s2, &a.z)
	h.negate(&u1, 1)
	h.add(&u2)
	i.negate(&s1, 1)
	i.add(&s2)
	if h.normalizesToZeroVar() {
		if i.normalizesToZeroVar() {
			r.doubleVar(a, rzr)
		} else {
			if rzr != nil {
				rzr.setInt(0)
			}
			r.setInfinity()
		}
		return
	}
	i2.sqr(&i)
	h2.sqr(&h)
	h3.mul(&h, &h2)
	if rzr != nil {
		*rzr = h
	}
	r.z.mul(&a.z, &h)
	t.mul(&u1, &h2)
	r.x = t
	r.x.mulInt(2)
	r.x.add(&h3)
	r.x.negate(&r.x, 3)
	r.x.add(&i2)
	r.y.negate(&r.x, 5)
	r.y.add(&t)
	r.y.mul(&r.y, &i)
	h3.mul(&h3, &s1)
	h3.negate(&h3, 1)
	r.y.add(&h3)
}

// addZinvVar is secp256k1_gej_add_zinv_var: r = a + b, where b is affine on the isomorphic curve
// with z = 1/bzinv. Operations: 9 mul, 3 sqr, 4 normalize, 12 mul_int/add/negate.
func (r *gej) addZinvVar(a *gej, b *ge, bzinv *fe) {
	var az, z12, u1, u2, s1, s2, h, i, i2, h2, h3, t fe

	if b.infinity {
		*r = *a
		return
	}
	if a.infinity {
		var bzinv2, bzinv3 fe
		r.infinity = b.infinity
		bzinv2.sqr(bzinv)
		bzinv3.mul(&bzinv2, bzinv)
		r.x.mul(&b.x, &bzinv2)
		r.y.mul(&b.y, &bzinv3)
		r.z.setInt(1)
		return
	}
	r.infinity = false

	// We need to calculate (rx,ry,rz) = (ax,ay,az) + (bx,by,1/bzinv). Due to secp256k1's
	// isomorphism we can multiply the Z coordinates on both sides by bzinv, and get:
	// (rx,ry,rz*bzinv) = (ax,ay,az*bzinv) + (bx,by,1). This means that (rx,ry,rz) can be
	// calculated as (ax,ay,az*bzinv) + (bx,by,1), when not applying the bzinv factor to rz. The
	// variable az below holds the modified Z coordinate for a, which is used for the computation
	// of rx and ry, but not for rz.
	az.mul(&a.z, bzinv)

	z12.sqr(&az)
	u1 = a.x
	u1.normalizeWeak()
	u2.mul(&b.x, &z12)
	s1 = a.y
	s1.normalizeWeak()
	s2.mul(&b.y, &z12)
	s2.mul(&s2, &az)
	h.negate(&u1, 1)
	h.add(&u2)
	i.negate(&s1, 1)
	i.add(&s2)
	if h.normalizesToZeroVar() {
		if i.normalizesToZeroVar() {
			r.doubleVar(a, nil)
		} else {
			r.setInfinity()
		}
		return
	}
	i2.sqr(&i)
	h2.sqr(&h)
	h3.mul(&h, &h2)
	r.z = a.z
	r.z.mul(&r.z, &h)
	t.mul(&u1, &h2)
	r.x = t
	r.x.mulInt(2)
	r.x.add(&h3)
	r.x.negate(&r.x, 3)
	r.x.add(&i2)
	r.y.negate(&r.x, 5)
	r.y.add(&t)
	r.y.mul(&r.y, &i)
	h3.mul(&h3, &s1)
	h3.negate(&h3, 1)
	r.y.add(&h3)
}

// addGe is secp256k1_gej_add_ge: r = a + b in constant time. b must not be infinity. Operations:
// 7 mul, 5 sqr, 4 normalize, 21 mul_int/add/negate/cmov.
//
// It uses the unified addition/doubling formula of Brier and Joye, with the alternate lambda
// (y1 - y2)/(x1 - x2) where that formula degenerates; see the C source for the derivation.
func (r *gej) addGe(a *gej, b *ge) {
	var zz, u1, u2, s1, s2, t, tt, m, n, q, rr, mAlt, rrAlt fe

	zz.sqr(&a.z) // z = Z1^2
	u1 = a.x
	u1.normalizeWeak() // u1 = U1 = X1*Z2^2 (1)
	u2.mul(&b.x, &zz)  // u2 = U2 = X2*Z1^2 (1)
	s1 = a.y
	s1.normalizeWeak() // s1 = S1 = Y1*Z2^3 (1)
	s2.mul(&b.y, &zz)  // s2 = Y2*Z1^2 (1)
	s2.mul(&s2, &a.z)  // s2 = S2 = Y2*Z1^3 (1)
	t = u1
	t.add(&u2) // t = T = U1+U2 (2)
	m = s1
	m.add(&s2)          // m = M = S1+S2 (2)
	rr.sqr(&t)          // rr = T^2 (1)
	mAlt.negate(&u2, 1) // Malt = -X2*Z1^2
	tt.mul(&u1, &mAlt)  // tt = -U1*U2 (2)
	rr.add(&tt)         // rr = R = T^2-U1*U2 (3)
	// If lambda = R/M = 0/0 we have a problem (except in the "trivial" case that Z = z1z2 = 0,
	// and this is special-cased later on).
	degenerate := m.normalizesToZero() && rr.normalizesToZero()
	// This only occurs when y1 == -y2 and x1^3 == x2^3, but x1 != x2. This means either
	// x1 == beta*x2 or beta*x1 == x2, where beta is a nontrivial cube root of one. In either case,
	// an alternate non-indeterminate expression for lambda is (y1 - y2)/(x1 - x2), so we set R/M
	// equal to this.
	rrAlt = s1
	rrAlt.mulInt(2) // rr = Y1*Z2^3 - Y2*Z1^3 (2)
	mAlt.add(&u1)   // Malt = X1*Z2^2 - X2*Z1^2

	rrAlt.cmov(&rr, !degenerate)
	mAlt.cmov(&m, !degenerate)
	// Now Ralt / Malt = lambda and is guaranteed not to be 0/0. From here on out Ralt and Malt
	// represent the numerator and denominator of lambda; R and M represent the explicit
	// expressions x1^2 + x2^2 + x1x2 and y1 + y2.
	n.sqr(&mAlt)  // n = Malt^2 (1)
	q.mul(&n, &t) // q = Q = T*Malt^2 (1)
	// These two lines use the observation that either M == Malt or M == 0, so M^3 * Malt is either
	// Malt^4 (which is computed by squaring), or zero (which is "computed" by cmov). So the cost is
	// one squaring versus two multiplications.
	n.sqr(&n)
	n.cmov(&m, degenerate) // n = M^3 * Malt (2)
	t.sqr(&rrAlt)          // t = Ralt^2 (1)
	r.z.mul(&a.z, &mAlt)   // r->z = Malt*Z (1)
	infinity := r.z.normalizesToZero() && !a.infinity
	r.z.mulInt(2)   // r->z = Z3 = 2*Malt*Z (2)
	q.negate(&q, 1) // q = -Q (2)
	t.add(&q)       // t = Ralt^2-Q (3)
	t.normalizeWeak()
	r.x = t           // r->x = Ralt^2-Q (1)
	t.mulInt(2)       // t = 2*x3 (2)
	t.add(&q)         // t = 2*x3 - Q: (4)
	t.mul(&t, &rrAlt) // t = Ralt*(2*x3 - Q) (1)
	t.add(&n)         // t = Ralt*(2*x3 - Q) + M^3*Malt (3)
	r.y.negate(&t, 3) // r->y = Ralt*(Q - 2x3) - M^3*Malt (4)
	r.y.normalizeWeak()
	r.x.mulInt(4) // r->x = X3 = 4*(Ralt^2-Q)
	r.y.mulInt(4) // r->y = Y3 = 4*Ralt*(Q - 2x3) - 4*M^3*Malt (4)

	// In case a->infinity == 1, replace r with (b->x, b->y, 1).
	r.x.cmov(&b.x, a.infinity)
	r.y.cmov(&b.y, a.infinity)
	r.z.cmov(&feOne, a.infinity)
	r.infinity = infinity
}

// rescale is secp256k1_gej_rescale: multiply the coordinates by (s^2, s^3, s).
func (r *gej) rescale(s *fe) {
	var zz fe
	zz.sqr(s)
	r.x.mul(&r.x, &zz) // r->x *= s^2
	r.y.mul(&r.y, &zz)
	r.y.mul(&r.y, s) // r->y *= s^3
	r.z.mul(&r.z, s) // r->z *= s
}

// toStorage is secp256k1_ge_to_storage.
func (a *ge) toStorage(r *geStorage) {
	x := a.x
	x.normalize()
	y := a.y
	y.normalize()
	x.toStorage(&r.x)
	y.toStorage(&r.y)
}

// fromStorage is secp256k1_ge_from_storage.
func (r *ge) fromStorage(a *geStorage) {
	r.x.fromStorage(&a.x)
	r.y.fromStorage(&a.y)
	r.infinity = false
}

// cmov is secp256k1_ge_storage_cmov.
func (r *geStorage) cmov(a *geStorage, flag bool) {
	r.x.cmov(&a.x, flag)
	r.y.cmov(&a.y, flag)
}

// geBeta is a nontrivial cube root of 1 mod p: lambda*(x, y) = (beta*x, y).
var geBeta = feConst(0x7ae96a2b, 0x657c0710, 0x6e64479e, 0xac3434e9, 0x9cf04975, 0x12f58995, 0xc1396c28, 0x719501ee)

// mulLambda is secp256k1_ge_mul_lambda.
func (r *ge) mulLambda(a *ge) {
	*r = *a
	r.x.mul(&r.x, &geBeta)
}
