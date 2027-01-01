package mldsa

import (
	"bytes"
	"crypto/sha3"
	"encoding/hex"
	"os"
	"runtime"
	"strconv"
	"sync"
	"testing"
)

// accumulatedIterationsVariable selects another iteration count than the default. 60000000 is the long run
// that almost surely meets every field element; it takes hours and needs a longer -timeout.
const accumulatedIterationsVariable = "QDAG_MLDSA_ACCUMULATED_ITERATIONS"

// accumulatedHashes are the results published in github.com/C2SP/CCTV, ML-DSA/accumulated, by iteration count.
var accumulatedHashes = map[int]map[Level]string{
	100: {
		Level44: "d51148e1f9f4fa1a723a6cf42e25f2a99eb5c1b378b3d2dbbd561b1203beeae4",
		Level65: "8358a1843220194417cadbc2651295cd8fc65125b5a5c1a239a16dc8b57ca199",
		Level87: "8c3ad714777622b8f21ce31bb35f71394f23bc0fcf3c78ace5d608990f3b061b",
	},
	10_000: {
		Level44: "e7fd21f6a59bcba60d65adc44404bb29a7c00e5d8d3ec06a732c00a306a7d143",
		Level65: "5ff5e196f0b830c3b10a9eb5358e7c98a3a20136cb677f3ae3b90175c3ace329",
		Level87: "80a8cf39317f7d0be0e24972c51ac152bd2a3e09bc0c32ce29dd82c4e7385e60",
	},
	60_000_000: {
		Level44: "080b48049257f5cd30dee17d6aa393d6c42fe52a29099df84a460ebaf4b02330",
		Level65: "0af0165db2b180f7a83dbecad1ccb758b9c2d834b7f801fc49dd572a9d4b1e83",
		Level87: "011166e9d5032c9bdc5c9bbb5dbb6c86df1c3d9bf3570b65ebae942dd9830057",
	},
}

// TestAccumulated runs the CCTV accumulated vectors: it derives a key pair from each of a stream of seeds,
// signs the empty message deterministically, verifies, and hashes every public key and signature.
func TestAccumulated(t *testing.T) {
	iterations := 10_000
	if value := os.Getenv(accumulatedIterationsVariable); value != "" {
		var err error
		if iterations, err = strconv.Atoi(value); err != nil {
			t.Fatalf("%s: %v", accumulatedIterationsVariable, err)
		}
	}
	hashes, ok := accumulatedHashes[iterations]
	if !ok {
		t.Fatalf("%s: there is no published hash for %d iterations", accumulatedIterationsVariable, iterations)
	}
	for _, level := range Levels {
		t.Run(level.String(), func(t *testing.T) {
			if got := accumulate(t, level, iterations); got != hashes[level] {
				t.Errorf("accumulated hash %s, expected %s", got, hashes[level])
			}
		})
	}
}

func accumulate(t *testing.T, level Level, iterations int) string {
	const batchSize = 1024
	seeds, accumulator := sha3.NewSHAKE128(), sha3.NewSHAKE128()
	type result struct {
		publicKey, signature []byte
		err                  error
		verified             bool
	}
	for done := 0; done < iterations; done += batchSize {
		batch := make([][SeedSize]byte, min(batchSize, iterations-done))
		for i := range batch {
			_, _ = seeds.Read(batch[i][:])
		}
		results := make([]result, len(batch))
		workers := runtime.GOMAXPROCS(0)
		var wg sync.WaitGroup
		for worker := range workers {
			wg.Go(func() {
				for i := worker; i < len(batch); i += workers {
					r := &results[i]
					publicKey, privateKey, err := NewKeyFromSeed(level, &batch[i])
					if err != nil {
						r.err = err
						continue
					}
					r.publicKey = publicKey.Bytes()
					// CIRCL's crypto.Signer method signs deterministically, unlike Sign of this package.
					if r.signature, r.err = privateKey.Sign(nil, nil, nil); r.err != nil {
						continue
					}
					parsed, err := ParsePublicKey(level, r.publicKey)
					if err != nil {
						r.err = err
						continue
					}
					r.verified = Verify(parsed, nil, r.signature) && bytes.Equal(parsed.Bytes(), r.publicKey)
				}
			})
		}
		wg.Wait()
		for i, r := range results {
			if r.err != nil || !r.verified {
				t.Fatalf("seed %x: verified %t, error %v", batch[i], r.verified, r.err)
			}
			_, _ = accumulator.Write(r.publicKey)
			_, _ = accumulator.Write(r.signature)
		}
	}
	var sum [32]byte
	_, _ = accumulator.Read(sum[:])
	return hex.EncodeToString(sum[:])
}
