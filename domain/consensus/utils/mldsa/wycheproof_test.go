package mldsa

import (
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

type wycheproofVector struct {
	id                                     int
	comment                                string
	publicKey, message, context, signature []byte
	valid                                  bool
}

// readWycheproof returns the Wycheproof verification vectors of level. See testdata/README.md.
func readWycheproof(t testing.TB, level Level) []wycheproofVector {
	t.Helper()
	f, err := os.Open(fmt.Sprintf("testdata/wycheproof_mldsa_%d_verify_test.json.gz", level.Number()))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Algorithm     string `json:"algorithm"`
		NumberOfTests int    `json:"numberOfTests"`
		TestGroups    []struct {
			PublicKey string `json:"publicKey"`
			Tests     []struct {
				ID      int    `json:"tcId"`
				Comment string `json:"comment"`
				Msg     string `json:"msg"`
				Ctx     string `json:"ctx"`
				Sig     string `json:"sig"`
				Result  string `json:"result"`
			} `json:"tests"`
		} `json:"testGroups"`
	}
	if err := json.NewDecoder(r).Decode(&file); err != nil {
		t.Fatal(err)
	}
	if file.Algorithm != level.String() {
		t.Fatalf("the %s file has vectors for %s", level, file.Algorithm)
	}

	decode := func(encoded string) []byte {
		decoded, err := hex.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		return decoded
	}
	var vectors []wycheproofVector
	for _, group := range file.TestGroups {
		publicKey := decode(group.PublicKey)
		for _, test := range group.Tests {
			if test.Result != "valid" && test.Result != "invalid" {
				t.Fatalf("tcId %d: unknown result %q", test.ID, test.Result)
			}
			vectors = append(vectors, wycheproofVector{
				id: test.ID, comment: test.Comment, publicKey: publicKey, message: decode(test.Msg),
				context: decode(test.Ctx), signature: decode(test.Sig), valid: test.Result == "valid",
			})
		}
	}
	if len(vectors) == 0 || len(vectors) != file.NumberOfTests {
		t.Fatalf("read %d vectors, the file says %d", len(vectors), file.NumberOfTests)
	}
	return vectors
}

// TestWycheproofVerify runs the vectors through the two functions consensus verifies with. CIRCL has
// different code for amd64 with AVX2, amd64 without it, arm64 and everything else, and nodes that disagree
// about one signature split the chain, so CI runs this on every platform that gets a release.
func TestWycheproofVerify(t *testing.T) {
	for _, level := range Levels {
		t.Run(level.String(), func(t *testing.T) {
			for _, vector := range readWycheproof(t, level) {
				publicKey, err := ParsePublicKey(level, vector.publicKey)
				if sizeIsRight := len(vector.publicKey) == level.PublicKeySize(); (err == nil) != sizeIsRight {
					t.Errorf("tcId %d (%s): parsing a public key of %d bytes: %v",
						vector.id, vector.comment, len(vector.publicKey), err)
				}
				// Verify takes no context string, so a signature made with one is not valid here.
				want := vector.valid && len(vector.context) == 0
				got := err == nil && Verify(publicKey, vector.message, vector.signature)
				if got != want {
					t.Errorf("tcId %d (%s): verify returned %t, expected %t", vector.id, vector.comment, got, want)
				}
			}
		})
	}
}
