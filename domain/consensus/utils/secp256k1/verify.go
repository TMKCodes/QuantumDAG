package secp256k1

// This file ports the two verifiers: secp256k1_ecdsa_verify with secp256k1_ecdsa_sig_verify
// (ecdsa_impl.h), and secp256k1_schnorrsig_verify (schnorrsig/main_impl.h).

// The group order n as a field element, and p - n (ecdsa_impl.h).
var (
	ecdsaConstOrderAsFe = feConst(
		0xFFFFFFFF, 0xFFFFFFFF, 0xFFFFFFFF, 0xFFFFFFFE,
		0xBAAEDCE6, 0xAF48A03B, 0xBFD25E8C, 0xD0364141,
	)
	ecdsaConstPMinusOrder = feConst(
		0, 0, 0, 1, 0x45512319, 0x50B75FC4, 0x402DA172, 0x2FC9BAEE,
	)
)

// ecdsaVerify is secp256k1_ecdsa_verify, in its order: a high s fails first, then a pubkey that
// does not load, then secp256k1_ecdsa_sig_verify.
func ecdsaVerify(pubkey *geStorage, msghash32 []byte, r, s *scalar) bool {
	var q ge
	var m scalar
	m.setB32(msghash32)
	return !s.isHigh() &&
		pubkeyLoad(&q, pubkey) &&
		ecdsaSigVerify(r, s, &q, &m)
}

// ecdsaSigVerify is secp256k1_ecdsa_sig_verify.
func ecdsaSigVerify(sigr, sigs *scalar, pubkey *ge, message *scalar) bool {
	var c [32]byte
	var sn, u1, u2 scalar
	var xr fe
	var pubkeyj, pr gej

	if sigr.isZero() || sigs.isZero() {
		return false
	}

	sn.inverseVar(sigs)
	u1.mul(&sn, message)
	u2.mul(&sn, sigr)
	pubkeyj.setGe(pubkey)
	ecmult(&pr, &pubkeyj, &u2, &u1)
	if pr.infinity {
		return false
	}

	sigr.getB32(c[:])
	xr.setB32(c[:])

	// We now have the recomputed R point in pr, and its claimed x coordinate (modulo n) in xr.
	// Naively, we would extract the x coordinate from pr (requiring an inversion modulo p),
	// compute the remainder modulo n, and compare it to xr. However:
	//
	//        xr == X(pr) mod n
	//    <=> exists h. (xr + h * n < p && xr + h * n == X(pr))
	//    [Since 2 * n > p, h can only be 0 or 1]
	//    <=> (xr == X(pr)) || (xr + n < p && xr + n == X(pr))
	//    [In Jacobian coordinates, X(pr) is pr.x / pr.z^2 mod p]
	//    <=> (xr == pr.x / pr.z^2 mod p) || (xr + n < p && xr + n == pr.x / pr.z^2 mod p)
	//    [Multiplying both sides of the equations by pr.z^2 mod p]
	//    <=> (xr * pr.z^2 mod p == pr.x) || (xr + n < p && (xr + n) * pr.z^2 mod p == pr.x)
	//
	// Thus, we can avoid the inversion, but we have to check both cases separately.
	// gejEqXVar implements the (xr * pr.z^2 mod p == pr.x) test.
	if gejEqXVar(&xr, &pr) {
		// xr * pr.z^2 mod p == pr.x, so the signature is valid.
		return true
	}
	if feCmpVar(&xr, &ecdsaConstPMinusOrder) >= 0 {
		// xr + n >= p, so we can skip testing the second case.
		return false
	}
	xr.add(&ecdsaConstOrderAsFe)
	// (xr + n) * pr.z^2 mod p == pr.x, so the signature is valid.
	return gejEqXVar(&xr, &pr)
}

// schnorrVerify is secp256k1_schnorrsig_verify (BIP340 with a 32-byte message), in its order:
// r must be below p, s below n, the key must load; then R = s*G - e*P must not be infinity, must
// have an even y, and must have x == r.
func schnorrVerify(pubkey *geStorage, msg32 []byte, sig64 *[SerializedSchnorrSignatureSize]byte) bool {
	var s, e scalar
	var rj, pkj gej
	var pk, r ge
	var rx fe
	var buf [32]byte

	if !rx.setB32(sig64[:32]) {
		return false
	}
	if s.setB32(sig64[32:]) {
		return false
	}
	if !pubkeyLoad(&pk, pubkey) {
		return false
	}

	// Compute e.
	pk.x.getB32(buf[:])
	schnorrsigChallenge(&e, sig64[:32], msg32, buf[:])

	// Compute rj = s*G + (-e)*pkj
	e.negate(&e)
	pkj.setGe(&pk)
	ecmult(&rj, &pkj, &e, &s)

	r.setGejVar(&rj)
	if r.infinity {
		return false
	}

	r.y.normalizeVar()
	return !r.y.isOdd() && feEqualVar(&rx, &r.x)
}
