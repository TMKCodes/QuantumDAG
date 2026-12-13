package secp256k1

import (
	"crypto/rand"

	"github.com/pkg/errors"
)

// ECDSAPrivateKey is a type representing a Secp256k1 ECDSA private key.
type ECDSAPrivateKey struct {
	privateKey [SerializedPrivateKeySize]byte
	init       bool
}

// ECDSAPublicKey generates a PublicKey for the corresponding private key.
func (key *ECDSAPrivateKey) ECDSAPublicKey() (*ECDSAPublicKey, error) {
	if !key.init {
		return nil, errors.WithStack(errNonInitializedKey)
	}
	// secp256k1_ec_pubkey_create.
	var sk scalar
	var p ge
	ok := pubkeyCreateHelper(&sk, &p, key.privateKey[:])
	sk.clear()
	if !ok {
		return nil, errors.New("failed Generating an ECDSAPublicKey. You should call `DeserializeECDSAPrivateKey` before calling this")
	}
	pubkey := ECDSAPublicKey{init: true}
	pubkeySave(&pubkey.pubkey, &p)
	return &pubkey, nil
}

// ECDSASign creates an ECDSA signature using the private key and the input hashed message.
// Notice: the [32] byte array *MUST* be a hash of a message.
func (key *ECDSAPrivateKey) ECDSASign(hash *Hash) (*ECDSASignature, error) {
	var auxilaryRand [32]byte
	n, err := rand.Read(auxilaryRand[:])
	if err != nil || n != len(auxilaryRand) {
		return nil, err
	}
	return key.ecdsaSignInternal(hash, &auxilaryRand)
}

// ecdsaSignInternal is secp256k1_ecdsa_sign with secp256k1_nonce_function_rfc6979 and
// auxiliaryRand as its extra data: the nonce generator is seeded with key || hash || auxiliaryRand
// (key || hash when auxiliaryRand is nil), and candidates are drawn until one is a valid scalar
// that gives a nonzero r and s. The signature always has a low s.
func (key *ECDSAPrivateKey) ecdsaSignInternal(hash *Hash, auxiliaryRand *[32]byte) (*ECDSASignature, error) {
	if !key.init {
		return nil, errNonInitializedKey
	}
	var sec, msg scalar
	if !sec.setB32Seckey(key.privateKey[:]) {
		return nil, errors.New("failed Signing. You should call `DeserializeECDSAPrivateKey` before calling this")
	}
	defer sec.clear()
	msg.setB32(hash[:])

	seed := make([]byte, 0, 96)
	seed = append(seed, key.privateKey[:]...)
	seed = append(seed, hash[:]...)
	if auxiliaryRand != nil {
		seed = append(seed, auxiliaryRand[:]...)
	}
	rng := newRFC6979(seed)
	for {
		nonce32 := rng.generate()
		var nonce scalar
		if !nonce.setB32Seckey(nonce32[:]) {
			continue
		}
		signature := &ECDSASignature{}
		ok := ecdsaSigSign(&signature.r, &signature.s, &sec, &msg, &nonce)
		nonce.clear()
		if ok {
			return signature, nil
		}
	}
}

// ecdsaSigSign is secp256k1_ecdsa_sig_sign: r = x(nonce*G) mod n, s = (msg + r*sec) / nonce,
// negated when above half the order. It fails when r or s is zero.
func ecdsaSigSign(sigr, sigs, seckey, message, nonce *scalar) bool {
	var b [32]byte
	var rp gej
	var r ge
	var n scalar

	getEcmultGenContext().ecmultGen(&rp, nonce)
	r.setGej(&rp)
	r.x.normalize()
	r.y.normalize()
	r.x.getB32(b[:])
	sigr.setB32(b[:])
	n.mul(sigr, seckey)
	n.add(&n, message)
	sigs.inverse(nonce)
	sigs.mul(sigs, &n)
	n.clear()
	r.clear()
	high := sigs.isHigh()
	sigs.condNegate(high)
	return !sigr.isZero() && !sigs.isZero()
}

// String returns the ECDSAPrivateKey as the hexadecimal string
func (key ECDSAPrivateKey) String() string {
	return key.Serialize().String()
}

// DeserializeECDSAPrivateKey returns a ECDSAPrivateKey type from a 32 byte private key.
// will verify it's a valid private key(Group Order > key > 0)
func DeserializeECDSAPrivateKey(data *SerializedPrivateKey) (key *ECDSAPrivateKey, err error) {
	var sk scalar
	if !sk.setB32Seckey(data[:]) {
		return nil, errors.New("invalid ECDSAPrivateKey (zero or bigger than the group order)")
	}
	sk.clear()

	return &ECDSAPrivateKey{privateKey: *data, init: true}, nil
}

// DeserializeECDSAPrivateKeyFromSlice returns a ECDSAPrivateKey type from a serialized private key slice.
// will verify that it's 32 byte and it's a valid private key(Group Order > key > 0)
func DeserializeECDSAPrivateKeyFromSlice(data []byte) (key *ECDSAPrivateKey, err error) {
	if len(data) != SerializedPrivateKeySize {
		return nil, errors.Errorf("invalid ECDSA private key length got %d, expected %d", len(data),
			SerializedPrivateKeySize)
	}

	serializedKey := &SerializedPrivateKey{}
	copy(serializedKey[:], data)
	return DeserializeECDSAPrivateKey(serializedKey)
}

// GenerateECDSAPrivateKey generates a random valid private key from `crypto/rand`
func GenerateECDSAPrivateKey() (key *ECDSAPrivateKey, err error) {
	key = &ECDSAPrivateKey{init: true}
	for {
		n, tmpErr := rand.Read(key.privateKey[:])
		if tmpErr != nil {
			return nil, tmpErr
		}
		if n != len(key.privateKey) {
			panic("The standard library promises that this should never happen")
		}
		var sk scalar
		if sk.setB32Seckey(key.privateKey[:]) {
			sk.clear()
			return key, nil
		}
	}
}

// Serialize a private key
func (key *ECDSAPrivateKey) Serialize() *SerializedPrivateKey {
	ret := SerializedPrivateKey(key.privateKey)
	return &ret
}

// Negate a private key in place.
//
// This is secp256k1_ec_seckey_negate: an invalid key (only possible after a failed Add zeroed it)
// is written back as zero and makes this panic, as it did in the cgo package.
func (key *ECDSAPrivateKey) Negate() error {
	if !key.init {
		return errNonInitializedKey
	}
	var sk scalar
	valid := sk.setB32Seckey(key.privateKey[:])
	sk.cmov(&scalar{}, !valid)
	sk.negate(&sk)
	sk.getB32(key.privateKey[:])
	sk.clear()
	if !valid {
		panic("Failed Negating the private key. Should never happen")
	}
	return nil
}

// Add a tweak to the private key by doing `key + tweak % Group Order`. this adds it in place.
// This is meant for creating BIP-32(HD) wallets
//
// This is secp256k1_ec_seckey_tweak_add: it fails when the key is invalid, the tweak is not below
// the group order or the sum is zero, and a failure sets the key to zero.
func (key *ECDSAPrivateKey) Add(tweak [32]byte) error {
	if !key.init {
		return errNonInitializedKey
	}
	var sk scalar
	ok := sk.setB32Seckey(key.privateKey[:])
	ok = seckeyTweakAddHelper(&sk, tweak[:]) && ok
	sk.cmov(&scalar{}, !ok)
	sk.getB32(key.privateKey[:])
	sk.clear()
	if !ok {
		return errors.New("failed Adding to private key. Tweak is bigger than the order or the complement of the private key")
	}
	return nil
}

// ToSchnorr converts an ECDSA private key to a schnorr keypair
// Note: You shouldn't sign using the same key in both ECDSA and Schnorr signatures.
// this function is for convenience when using BIP-32
func (key *ECDSAPrivateKey) ToSchnorr() (*SchnorrKeyPair, error) {
	if !key.init {
		return nil, errors.WithStack(errNonInitializedKey)
	}
	return DeserializeSchnorrPrivateKey((*SerializedPrivateKey)(&key.privateKey))
}
