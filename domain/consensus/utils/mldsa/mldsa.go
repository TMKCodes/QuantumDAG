// Package mldsa puts the three ML-DSA (FIPS 204) parameter sets the script engine verifies behind one
// API. Each has its own opcode, signature hash domain and address version; see txscript.
//
// CIRCL decides here which signatures are valid, so another CIRCL version is a consensus change. See
// TestCIRCLIsPinned before updating it.
package mldsa

import (
	"fmt"

	"github.com/cloudflare/circl/sign"
	"github.com/cloudflare/circl/sign/mldsa/mldsa44"
	"github.com/cloudflare/circl/sign/mldsa/mldsa65"
	"github.com/cloudflare/circl/sign/mldsa/mldsa87"
	"github.com/pkg/errors"
)

// Level is an ML-DSA parameter set. A higher Level is a stronger one, so levels can be compared.
type Level uint8

const (
	// Level44 is ML-DSA-44, NIST security category 2. It is the zero value.
	Level44 Level = iota
	// Level65 is ML-DSA-65, NIST security category 3.
	Level65
	// Level87 is ML-DSA-87, NIST security category 5.
	Level87
)

// Levels lists every parameter set, weakest first.
var Levels = [...]Level{Level44, Level65, Level87}

// PublicKey and PrivateKey are keys of any Level.
type (
	PublicKey interface {
		sign.PublicKey
		// Bytes returns the encoded key, as a signature script pushes it.
		Bytes() []byte
	}
	PrivateKey = sign.PrivateKey
)

// SeedSize is the size of the seed a key pair is derived from. It is the same for every Level.
const SeedSize = mldsa44.SeedSize

type parameters struct {
	name                         string
	number                       int
	publicKeySize, signatureSize int
}

var levelParameters = [...]parameters{
	Level44: {"ML-DSA-44", 44, mldsa44.PublicKeySize, mldsa44.SignatureSize},
	Level65: {"ML-DSA-65", 65, mldsa65.PublicKeySize, mldsa65.SignatureSize},
	Level87: {"ML-DSA-87", 87, mldsa87.PublicKeySize, mldsa87.SignatureSize},
}

// String returns the FIPS 204 name, such as ML-DSA-65.
func (l Level) String() string {
	if int(l) >= len(levelParameters) {
		return fmt.Sprintf("mldsa.Level(%d)", uint8(l))
	}
	return levelParameters[l].name
}

// Number returns the number in the name: 44, 65 or 87.
func (l Level) Number() int { return levelParameters[l].number }

// PublicKeySize returns the size of an encoded public key.
func (l Level) PublicKeySize() int { return levelParameters[l].publicKeySize }

// SignatureSize returns the size of a signature, without a sighash type.
func (l Level) SignatureSize() int { return levelParameters[l].signatureSize }

// NewKeyFromSeed derives the key pair of level from seed.
func NewKeyFromSeed(level Level, seed *[SeedSize]byte) (PublicKey, PrivateKey, error) {
	switch level {
	case Level44:
		publicKey, privateKey := mldsa44.NewKeyFromSeed(seed)
		return publicKey, privateKey, nil
	case Level65:
		publicKey, privateKey := mldsa65.NewKeyFromSeed(seed)
		return publicKey, privateKey, nil
	case Level87:
		publicKey, privateKey := mldsa87.NewKeyFromSeed(seed)
		return publicKey, privateKey, nil
	default:
		return nil, nil, errors.Errorf("unknown ML-DSA level %s", level)
	}
}

// ParsePublicKey decodes a public key of level.
func ParsePublicKey(level Level, encoded []byte) (PublicKey, error) {
	switch level {
	case Level44:
		publicKey := new(mldsa44.PublicKey)
		return publicKey, publicKey.UnmarshalBinary(encoded)
	case Level65:
		publicKey := new(mldsa65.PublicKey)
		return publicKey, publicKey.UnmarshalBinary(encoded)
	case Level87:
		publicKey := new(mldsa87.PublicKey)
		return publicKey, publicKey.UnmarshalBinary(encoded)
	default:
		return nil, errors.Errorf("unknown ML-DSA level %s", level)
	}
}

// PrivateKeyLevel returns the parameter set of a private key.
func PrivateKeyLevel(privateKey PrivateKey) (Level, error) {
	switch privateKey.(type) {
	case *mldsa44.PrivateKey:
		return Level44, nil
	case *mldsa65.PrivateKey:
		return Level65, nil
	case *mldsa87.PrivateKey:
		return Level87, nil
	default:
		return 0, errors.Errorf("%T is not an ML-DSA private key", privateKey)
	}
}

// Sign signs message with an empty context string. Signing is hedged (FIPS 204 randomized), so two
// signatures of one message differ and are equally valid.
func Sign(privateKey PrivateKey, message []byte) ([]byte, error) {
	level, err := PrivateKeyLevel(privateKey)
	if err != nil {
		return nil, err
	}
	// Callers append a sighash type.
	signature := make([]byte, level.SignatureSize(), level.SignatureSize()+1)
	switch key := privateKey.(type) {
	case *mldsa44.PrivateKey:
		err = mldsa44.SignTo(key, message, nil, true, signature)
	case *mldsa65.PrivateKey:
		err = mldsa65.SignTo(key, message, nil, true, signature)
	case *mldsa87.PrivateKey:
		err = mldsa87.SignTo(key, message, nil, true, signature)
	}
	if err != nil {
		return nil, err
	}
	return signature, nil
}

// Verify reports whether signature is publicKey's signature of message with an empty context string.
// It only reads the key, so a key can be shared between concurrent calls.
func Verify(publicKey PublicKey, message, signature []byte) bool {
	switch key := publicKey.(type) {
	case *mldsa44.PublicKey:
		return mldsa44.Verify(key, message, nil, signature)
	case *mldsa65.PublicKey:
		return mldsa65.Verify(key, message, nil, signature)
	case *mldsa87.PublicKey:
		return mldsa87.Verify(key, message, nil, signature)
	default:
		return false
	}
}
