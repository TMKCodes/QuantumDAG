package secp256k1

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/pkg/errors"
)

// SchnorrKeyPair is a type representing a pair of Secp256k1 private and public keys.
// This can be used to create Schnorr signatures
type SchnorrKeyPair struct {
	// secretKey and pubkey are the two halves of a secp256k1_keypair. pubkey is the full point
	// secretKey*G in storage form, with whichever y parity it has. A failed Add zeroes both.
	secretKey [SerializedPrivateKeySize]byte
	pubkey    geStorage
	init      bool
}

// SerializedPrivateKey is a byte array representing the storage representation of a SchnorrKeyPair
type SerializedPrivateKey [SerializedPrivateKeySize]byte

// String returns the SchnorrKeyPair as the hexadecimal string
func (key SerializedPrivateKey) String() string {
	return hex.EncodeToString(key[:])
}

// String returns the SchnorrKeyPair as the hexadecimal string
func (key SchnorrKeyPair) String() string {
	return key.SerializePrivateKey().String()
}

// DeserializeSchnorrPrivateKey returns a SchnorrKeyPair type from a 32 byte private key.
// will verify it's a valid private key(Group Order > key > 0)
func DeserializeSchnorrPrivateKey(data *SerializedPrivateKey) (*SchnorrKeyPair, error) {
	// secp256k1_keypair_create.
	var sk scalar
	var pk ge
	ok := pubkeyCreateHelper(&sk, &pk, data[:])
	if !ok {
		sk.clear()
		return nil, errors.New("invalid SchnorrKeyPair (zero or bigger than the group order)")
	}
	key := SchnorrKeyPair{init: true}
	key.save(&sk, &pk)
	sk.clear()
	return &key, nil
}

// DeserializeSchnorrPrivateKeyFromSlice returns a SchnorrKeyPair type from a serialized private key slice.
// will verify that it's 32 byte and it's a valid private key(Group Order > key > 0)
func DeserializeSchnorrPrivateKeyFromSlice(data []byte) (key *SchnorrKeyPair, err error) {
	if len(data) != SerializedPrivateKeySize {
		return nil, errors.Errorf("invalid private key length got %d, expected %d", len(data),
			SerializedPrivateKeySize)
	}

	serializedKey := &SerializedPrivateKey{}
	copy(serializedKey[:], data)
	return DeserializeSchnorrPrivateKey(serializedKey)
}

// GenerateSchnorrKeyPair generates a random valid private key from `crypto/rand`
func GenerateSchnorrKeyPair() (key *SchnorrKeyPair, err error) {
	rawKey := SerializedPrivateKey{}
	for {
		n, err := rand.Read(rawKey[:])
		if err != nil {
			return nil, err
		}
		if n != len(rawKey) {
			panic("The standard library promises that this should never happen")
		}
		key, err = DeserializeSchnorrPrivateKey(&rawKey)
		if err == nil {
			return key, nil
		}
	}
}

// SerializePrivateKey returns the private key in the keypair.
func (key *SchnorrKeyPair) SerializePrivateKey() *SerializedPrivateKey {
	serialized := SerializedPrivateKey(key.secretKey)
	return &serialized
}

// save is secp256k1_keypair_save.
func (key *SchnorrKeyPair) save(sk *scalar, pk *ge) {
	sk.getB32(key.secretKey[:])
	pubkeySave(&key.pubkey, pk)
}

// load is secp256k1_keypair_load: the public key must load and the secret key must be
// 0 < key < n. (libsecp256k1 aborts the process when they do not.) On failure pk is G and sk is
// one, as in the C.
func (key *SchnorrKeyPair) load(sk *scalar, pk *ge) bool {
	ok := pubkeyLoad(pk, &key.pubkey)
	if sk != nil {
		ok = ok && sk.setB32Seckey(key.secretKey[:])
	}
	if !ok {
		*pk = geConstG
		if sk != nil {
			*sk = scalarOne
		}
	}
	return ok
}

// Add a tweak to the public key by doing `key + tweak % Group Order` and adjust the pub/priv keys according to parity. this adds it in place.
// This is meant for creating BIP-32(HD) wallets
//
// This is secp256k1_keypair_xonly_tweak_add: when the public key has an odd y, both halves are
// negated first; then the tweak is added to both. It fails when the tweak is not below the group
// order or the result is zero, and a failure zeroes the keypair.
func (key *SchnorrKeyPair) Add(tweak [32]byte) error {
	if !key.init {
		return errors.WithStack(errNonInitializedKey)
	}
	// secp256k1_keypair_xonly_tweak_add.
	var sk scalar
	var pk ge
	valid := key.load(&sk, &pk)
	key.secretKey = [SerializedPrivateKeySize]byte{}
	key.pubkey = geStorage{}
	if !valid {
		return errors.WithStack(errInvalidKey)
	}

	if geEvenY(&pk) {
		sk.negate(&sk)
	}
	ok := seckeyTweakAddHelper(&sk, tweak[:])
	ok = pubkeyTweakAddHelper(&pk, tweak[:]) && ok
	if ok {
		key.save(&sk, &pk)
	}
	sk.clear()
	if !ok {
		return errors.New("failed Adding to private key. Tweak is bigger than the order or the complement of the private key")
	}
	return nil
}

// SchnorrPublicKey generates a PublicKey for the corresponding private key.
func (key *SchnorrKeyPair) SchnorrPublicKey() (*SchnorrPublicKey, error) {
	pubkey, _, err := key.schnorrPublicKeyInternal()
	return pubkey, err
}

// schnorrPublicKeyInternal is secp256k1_keypair_xonly_pub: the x-only public key and whether the
// full public key had an odd y.
func (key *SchnorrKeyPair) schnorrPublicKeyInternal() (pubkey *SchnorrPublicKey, wasOdd bool, err error) {
	if !key.init {
		return nil, false, errors.WithStack(errNonInitializedKey)
	}
	// secp256k1_keypair_xonly_pub.
	var pk ge
	if !key.load(nil, &pk) {
		return nil, false, errors.New("the keypair contains invalid data")
	}
	wasOdd = geEvenY(&pk)
	pubkey = &SchnorrPublicKey{init: true}
	pubkeySave(&pubkey.pubkey, &pk)
	return pubkey, wasOdd, nil
}

// SchnorrSign creates a schnorr signature using the private key and the input hashed message.
// Notice: the [32] byte array *MUST* be a hash of a message.
func (key *SchnorrKeyPair) SchnorrSign(hash *Hash) (*SchnorrSignature, error) {
	var auxilaryRand [32]byte
	n, err := rand.Read(auxilaryRand[:])
	if err != nil || n != len(auxilaryRand) {
		return nil, err
	}
	return key.schnorrSignInternal(hash, &auxilaryRand)
}

// schnorrSignInternal is secp256k1_schnorrsig_sign with secp256k1_nonce_function_bip340: BIP340
// signing, with auxiliaryRand as the auxiliary randomness. A nil auxiliaryRand skips the masking
// of the secret key, as a NULL ndata does in libsecp256k1.
func (key *SchnorrKeyPair) schnorrSignInternal(hash *Hash, auxiliaryRand *[32]byte) (*SchnorrSignature, error) {
	if !key.init {
		return nil, errors.WithStack(errNonInitializedKey)
	}
	// secp256k1_schnorrsig_sign with secp256k1_nonce_function_bip340.
	var sk, e, k scalar
	var rj gej
	var pk, r ge
	var pkBuf, seckey [32]byte
	signature := SchnorrSignature{}
	sig64 := signature.signature[:]

	if !key.load(&sk, &pk) {
		return nil, errors.New("failed Signing. You should call `DeserializeSchnorrPrivateKey` before calling this")
	}
	defer sk.clear()
	// Because we are signing for a x-only pubkey, the secret key is negated before signing if the
	// point corresponding to the secret key does not have an even Y.
	if pk.y.isOdd() {
		sk.negate(&sk)
	}

	sk.getB32(seckey[:])
	pk.x.getB32(pkBuf[:])
	nonce32 := nonceFunctionBIP340(hash[:], seckey[:], pkBuf[:], auxiliaryRand)
	seckey = [32]byte{}
	k.setB32(nonce32[:])
	if k.isZero() {
		// libsecp256k1 goes on with k = 1 and then zeroes the signature and fails.
		return nil, errors.New("failed Signing: the nonce is zero")
	}
	defer k.clear()

	getEcmultGenContext().ecmultGen(&rj, &k)
	r.setGej(&rj)

	r.y.normalizeVar()
	if r.y.isOdd() {
		k.negate(&k)
	}
	r.x.normalizeVar()
	r.x.getB32(sig64[:32])

	schnorrsigChallenge(&e, sig64[:32], hash[:], pkBuf[:])
	e.mul(&e, &sk)
	e.add(&e, &k)
	e.getB32(sig64[32:])
	return &signature, nil
}

// nonceFunctionBIP340 is libsecp256k1's nonce_function_bip340 with the BIP340 algo16: the
// secret key is masked with H_aux(data) when data is given, then
// nonce = H_nonce(maskedKey || xonlyPK || msg).
func nonceFunctionBIP340(msg32, key32, xonlyPK32 []byte, data *[32]byte) [32]byte {
	var maskedKey [32]byte
	keyPart := key32
	if data != nil {
		maskedKey = tagAux.sum(data[:], nil, nil)
		for i := range maskedKey {
			maskedKey[i] ^= key32[i]
		}
		keyPart = maskedKey[:]
	}
	return tagNonce.sum(keyPart, xonlyPK32, msg32)
}
