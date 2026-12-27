package mldsa

import (
	"bytes"
	stdmldsa "crypto/mldsa"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/util"
)

// TestAgreesWithStandardLibrary checks every level against Go's own ML-DSA, in both directions.
func TestAgreesWithStandardLibrary(t *testing.T) {
	standard := map[Level]stdmldsa.Parameters{
		Level44: stdmldsa.MLDSA44(), Level65: stdmldsa.MLDSA65(), Level87: stdmldsa.MLDSA87(),
	}
	message := []byte("quantumdag ML-DSA interop")
	for _, level := range Levels {
		seed := [SeedSize]byte{1, 2, 3}
		publicKey, privateKey, err := NewKeyFromSeed(level, &seed)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := publicKey.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		standardKey, err := stdmldsa.NewPrivateKey(standard[level], seed[:])
		if err != nil {
			t.Fatal(err)
		}
		if len(encoded) != level.PublicKeySize() || !bytes.Equal(encoded, standardKey.PublicKey().Bytes()) {
			t.Fatalf("%s: different public keys from one seed", level)
		}
		if got, err := PrivateKeyLevel(privateKey); err != nil || got != level {
			t.Fatalf("private key level: %s, %v", got, err)
		}

		signature, err := Sign(privateKey, message)
		if err != nil {
			t.Fatal(err)
		}
		if len(signature) != level.SignatureSize() {
			t.Fatalf("%s: signature of %d bytes", level, len(signature))
		}
		if err := stdmldsa.Verify(standardKey.PublicKey(), message, signature, nil); err != nil {
			t.Fatalf("%s: the standard library refuses our signature: %v", level, err)
		}
		standardSignature, err := standardKey.Sign(nil, message, nil)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := ParsePublicKey(level, encoded)
		if err != nil {
			t.Fatal(err)
		}
		if !Verify(parsed, message, standardSignature) {
			t.Fatalf("%s: we refuse the standard library's signature", level)
		}
		standardSignature[0] ^= 1
		if Verify(parsed, message, standardSignature) {
			t.Fatalf("%s: a changed signature verifies", level)
		}
	}
}

func TestAddressPackageSizes(t *testing.T) {
	sizes := map[Level]int{
		Level44: util.PublicKeySizeMLDSA44, Level65: util.PublicKeySizeMLDSA65, Level87: util.PublicKeySizeMLDSA87,
	}
	for level, size := range sizes {
		if size != level.PublicKeySize() {
			t.Errorf("%s: util has %d bytes, CIRCL %d", level, size, level.PublicKeySize())
		}
	}
}
