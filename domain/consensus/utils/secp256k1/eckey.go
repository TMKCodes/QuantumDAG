package secp256k1

// This file ports the key helpers of libsecp256k1: eckey_impl.h, the pubkey load/save and tweak
// helpers of secp256k1.c, and the even-y helper of extrakeys/main_impl.h.
//
// A public key is kept as libsecp256k1 keeps it in a secp256k1_pubkey or secp256k1_xonly_pubkey:
// the storage form of the affine point. The all-zero value is what a failed call leaves behind,
// and secp256k1_pubkey_load refuses it by checking x != 0 (no curve point has x == 0, since 7 is
// not a square mod p).

// pubkeyLoad is secp256k1_pubkey_load (and secp256k1_xonly_pubkey_load). libsecp256k1 reports a
// zeroed key to the illegal-argument callback, which aborts the process by default; here it is
// only a failure.
func pubkeyLoad(r *ge, s *geStorage) bool {
	r.fromStorage(s)
	return !r.x.isZero()
}

// pubkeySave is secp256k1_pubkey_save (and secp256k1_xonly_pubkey_save).
func pubkeySave(s *geStorage, a *ge) {
	a.toStorage(s)
}

// eckeyPubkeyParse is secp256k1_eckey_pubkey_parse for the 33-byte compressed encoding, the only
// size the callers pass: the prefix must be 0x02 or 0x03, the x coordinate below p, and on the
// curve.
func eckeyPubkeyParse(elem *ge, pub []byte) bool {
	if len(pub) == 33 && (pub[0] == 0x02 || pub[0] == 0x03) {
		var x fe
		return x.setB32(pub[1:]) && elem.setXOVar(&x, pub[0] == 0x03)
	}
	return false
}

// eckeyPubkeySerializeCompressed is secp256k1_eckey_pubkey_serialize with compression.
func eckeyPubkeySerializeCompressed(elem *ge, pub *[33]byte) bool {
	if elem.infinity {
		return false
	}
	elem.x.normalizeVar()
	elem.y.normalizeVar()
	elem.x.getB32(pub[1:])
	if elem.y.isOdd() {
		pub[0] = 0x03
	} else {
		pub[0] = 0x02
	}
	return true
}

// eckeyPubkeyTweakAdd is secp256k1_eckey_pubkey_tweak_add: key = key + tweak*G, failing on the
// point at infinity.
func eckeyPubkeyTweakAdd(key *ge, tweak *scalar) bool {
	var pt gej
	var one scalar
	pt.setGe(key)
	one.setInt(1)
	ecmult(&pt, &pt, &one, tweak)
	if pt.infinity {
		return false
	}
	key.setGej(&pt)
	return true
}

// pubkeyTweakAddHelper is secp256k1_ec_pubkey_tweak_add_helper: the tweak must be below n.
func pubkeyTweakAddHelper(p *ge, tweak32 []byte) bool {
	var term scalar
	overflow := term.setB32(tweak32)
	return !overflow && eckeyPubkeyTweakAdd(p, &term)
}

// seckeyTweakAddHelper is secp256k1_ec_seckey_tweak_add_helper: sec += tweak, failing when the
// tweak is not below n or the sum is zero.
func seckeyTweakAddHelper(sec *scalar, tweak32 []byte) bool {
	var term scalar
	overflow := term.setB32(tweak32)
	sec.add(sec, &term)
	ret := !overflow && !sec.isZero()
	term.clear()
	return ret
}

// pubkeyCreateHelper is secp256k1_ec_pubkey_create_helper: p = seckey*G. An invalid secret key
// fails, and is replaced by one so that the computation stays constant time.
func pubkeyCreateHelper(seckeyScalar *scalar, p *ge, seckey []byte) bool {
	var pj gej
	ret := seckeyScalar.setB32Seckey(seckey)
	seckeyScalar.cmov(&scalarOne, !ret)
	getEcmultGenContext().ecmultGen(&pj, seckeyScalar)
	p.setGej(&pj)
	return ret
}

// geEvenY is secp256k1_extrakeys_ge_even_y: negate r if its y is odd, and report whether it was.
// r.y must be normalized.
func geEvenY(r *ge) bool {
	if r.y.isOdd() {
		r.y.negate(&r.y, 1)
		return true
	}
	return false
}

// schnorrsigChallenge is secp256k1_schnorrsig_challenge: e = H_challenge(r32 || pk32 || msg32)
// reduced mod n.
func schnorrsigChallenge(e *scalar, r32, msg32, pubkey32 []byte) {
	buf := tagChallenge.sum(r32, pubkey32, msg32)
	e.setB32(buf[:])
}
