package mldsa

import (
	"bytes"
	stdmldsa "crypto/mldsa"
	"testing"
)

var standardParameters = map[Level]stdmldsa.Parameters{
	Level44: stdmldsa.MLDSA44(), Level65: stdmldsa.MLDSA65(), Level87: stdmldsa.MLDSA87(),
}

// FuzzVerify checks that CIRCL and Go's own ML-DSA accept the same public keys and signatures. The
// Wycheproof vectors are its seeds, so a plain go test compares the two on all of those.
func FuzzVerify(f *testing.F) {
	for _, level := range Levels {
		for _, vector := range readWycheproof(f, level) {
			f.Add(uint8(level), vector.publicKey, vector.message, vector.signature)
		}
	}
	f.Fuzz(func(t *testing.T, levelByte uint8, encodedKey, message, signature []byte) {
		level := Levels[int(levelByte)%len(Levels)]
		publicKey, err := ParsePublicKey(level, encodedKey)
		standardKey, standardErr := stdmldsa.NewPublicKey(standardParameters[level], encodedKey)
		if (err == nil) != (standardErr == nil) {
			t.Fatalf("%s public key: CIRCL says %v, the standard library %v", level, err, standardErr)
		}
		if err != nil {
			return
		}
		if !bytes.Equal(publicKey.Bytes(), encodedKey) {
			t.Fatalf("%s: a parsed public key encodes differently", level)
		}
		valid := Verify(publicKey, message, signature)
		standardErr = stdmldsa.Verify(standardKey, message, signature, nil)
		if valid != (standardErr == nil) {
			t.Fatalf("%s signature: CIRCL says %t, the standard library %v", level, valid, standardErr)
		}
	})
}

// FuzzSign checks that CIRCL and Go's own ML-DSA derive the same key and the same deterministic signature,
// that both accept a hedged signature of Sign, and that they agree after one byte of it changes. That change
// keeps a signature close to valid, which mutating one blindly in FuzzVerify rarely does.
func FuzzSign(f *testing.F) {
	for _, level := range Levels {
		f.Add(uint8(level), make([]byte, SeedSize), []byte("quantumdag"), uint16(0), uint8(1))
		f.Add(uint8(level), bytes.Repeat([]byte{0xff}, SeedSize), []byte{}, uint16(level.SignatureSize()-1), uint8(0x80))
	}
	f.Fuzz(func(t *testing.T, levelByte uint8, seedBytes, message []byte, position uint16, change uint8) {
		level := Levels[int(levelByte)%len(Levels)]
		var seed [SeedSize]byte
		copy(seed[:], seedBytes)
		publicKey, privateKey, err := NewKeyFromSeed(level, &seed)
		if err != nil {
			t.Fatal(err)
		}
		standardKey, err := stdmldsa.NewPrivateKey(standardParameters[level], seed[:])
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(publicKey.Bytes(), standardKey.PublicKey().Bytes()) {
			t.Fatalf("%s: different public keys from seed %x", level, seed)
		}

		// CIRCL's crypto.Signer method is deterministic.
		deterministic, err := privateKey.Sign(nil, message, nil)
		if err != nil {
			t.Fatal(err)
		}
		standardDeterministic, err := standardKey.SignDeterministic(message, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(deterministic, standardDeterministic) {
			t.Fatalf("%s: different deterministic signatures, seed %x, message %x", level, seed, message)
		}

		signature, err := Sign(privateKey, message)
		if err != nil {
			t.Fatal(err)
		}
		if !Verify(publicKey, message, signature) {
			t.Fatalf("%s: we refuse our own signature, seed %x, message %x", level, seed, message)
		}
		if err := stdmldsa.Verify(standardKey.PublicKey(), message, signature, nil); err != nil {
			t.Fatalf("%s: the standard library refuses our signature: %v", level, err)
		}

		signature[int(position)%len(signature)] ^= change
		valid := Verify(publicKey, message, signature)
		if standardErr := stdmldsa.Verify(standardKey.PublicKey(), message, signature, nil); valid != (standardErr == nil) {
			t.Fatalf("%s: signature %x of %x by seed %x: CIRCL says %t, the standard library %v",
				level, signature, message, seed, valid, standardErr)
		}
	})
}
