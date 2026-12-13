package secp256k1

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"
)

var (
	curveN     = mustBigHex("FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEBAAEDCE6AF48A03BBFD25E8CD0364141")
	curveHalfN = new(big.Int).Rsh(curveN, 1)
)

func mustBigHex(s string) *big.Int {
	v, ok := new(big.Int).SetString(s, 16)
	if !ok {
		panic(s)
	}
	return v
}

func mustHex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return b
}

func bigTo32(v *big.Int) []byte {
	var out [32]byte
	v.FillBytes(out[:])
	return out[:]
}

// TestBIP340Vectors runs the official BIP340 vectors, valid and invalid: verification must give
// the listed result, and where a secret key is listed, signing with the listed aux_rand must give
// the listed signature byte for byte.
func TestBIP340Vectors(t *testing.T) {
	f, err := os.Open("testdata/bip340_vectors.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, row := range rows[1:] {
		index, secHex, pubHex, auxHex, msgHex, sigHex, resultStr, comment := row[0], row[1], row[2], row[3], row[4], row[5], row[6], row[7]
		if len(msgHex) != 64 {
			// Rows 15-18 sign messages of other lengths; the API signs only 32-byte hashes.
			continue
		}
		ran++
		expected := resultStr == "TRUE"
		var msg Hash
		copy(msg[:], mustHex(t, msgHex))
		sig, err := DeserializeSchnorrSignatureFromSlice(mustHex(t, sigHex))
		if err != nil {
			t.Fatalf("vector %s: %v", index, err)
		}

		pubKey, err := DeserializeSchnorrPubKey(mustHex(t, pubHex))
		if err != nil {
			if expected {
				t.Errorf("vector %s (%s): the public key does not parse: %v", index, comment, err)
			}
		} else if got := pubKey.SchnorrVerify(&msg, sig); got != expected {
			t.Errorf("vector %s (%s): verify returned %t, expected %t", index, comment, got, expected)
		}

		if secHex == "" {
			continue
		}
		keyPair, err := DeserializeSchnorrPrivateKeyFromSlice(mustHex(t, secHex))
		if err != nil {
			t.Fatalf("vector %s: %v", index, err)
		}
		derived, err := keyPair.SchnorrPublicKey()
		if err != nil {
			t.Fatalf("vector %s: %v", index, err)
		}
		serialized, _ := derived.Serialize()
		if !strings.EqualFold(serialized.String(), pubHex) {
			t.Errorf("vector %s: derived public key %s, expected %s", index, serialized, pubHex)
		}
		var aux [32]byte
		copy(aux[:], mustHex(t, auxHex))
		signed, err := keyPair.schnorrSignInternal(&msg, &aux)
		if err != nil {
			t.Fatalf("vector %s: %v", index, err)
		}
		if !strings.EqualFold(signed.Serialize().String(), sigHex) {
			t.Errorf("vector %s: signed %s, expected %s", index, signed.Serialize(), sigHex)
		}
	}
	if ran != 15 {
		t.Fatalf("ran %d vectors, expected 15", ran)
	}
}

// TestBIP340TagMidstates checks the tags against the SHA256 midstates that schnorrsig/main_impl.h
// hardcodes: SHA256 state after absorbing SHA256(tag) || SHA256(tag).
func TestBIP340TagMidstates(t *testing.T) {
	tests := []struct {
		tag      *taggedHash
		midstate [8]uint32
	}{
		{tagNonce, [8]uint32{0x46615b35, 0xf4bfbff7, 0x9f8dc671, 0x83627ab3, 0x60217180, 0x57358661, 0x21a29e54, 0x68b07b4c}},
		{tagAux, [8]uint32{0x24dd3219, 0x4eba7e70, 0xca0fabb9, 0x0fa3166d, 0x3afbe4b1, 0x4c44df97, 0x4aac2739, 0x249e850a}},
		{tagChallenge, [8]uint32{0x9cecba11, 0x23925381, 0x11679112, 0xd1627e0f, 0x97c87550, 0x003cc765, 0x90f61164, 0x33e9b66a}},
	}
	for i, test := range tests {
		h := sha256.New()
		h.Write(test.tag.prefix[:])
		state, err := h.(interface{ MarshalBinary() ([]byte, error) }).MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		// crypto/sha256's marshaled state is "sha\x03" followed by the eight state words.
		var got [8]uint32
		for j := range got {
			got[j] = binary.BigEndian.Uint32(state[4+4*j:])
		}
		if got != test.midstate {
			t.Errorf("tag %d: midstate %08x, expected %08x", i, got, test.midstate)
		}
	}
}

type wycheproofFile struct {
	TestGroups []struct {
		PublicKey struct {
			Uncompressed string `json:"uncompressed"`
		} `json:"publicKey"`
		Sha   string `json:"sha"`
		Tests []struct {
			TcID    int      `json:"tcId"`
			Comment string   `json:"comment"`
			Flags   []string `json:"flags"`
			Msg     string   `json:"msg"`
			Sig     string   `json:"sig"`
			Result  string   `json:"result"`
		} `json:"tests"`
	} `json:"testGroups"`
}

func readWycheproof(t *testing.T, name string) *wycheproofFile {
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var file wycheproofFile
	if err := json.NewDecoder(r).Decode(&file); err != nil {
		t.Fatal(err)
	}
	return &file
}

// compressWycheproofKey turns Wycheproof's uncompressed key into the 33-byte form this API parses.
func compressWycheproofKey(t *testing.T, uncompressedHex string) *ECDSAPublicKey {
	uncompressed := mustHex(t, uncompressedHex)
	if len(uncompressed) != 65 || uncompressed[0] != 0x04 {
		t.Fatalf("unexpected key %s", uncompressedHex)
	}
	compressed := make([]byte, 33)
	compressed[0] = 0x02 | uncompressed[64]&1
	copy(compressed[1:], uncompressed[1:33])
	key, err := DeserializeECDSAPubKey(compressed)
	if err != nil {
		t.Fatalf("key %s does not parse: %v", uncompressedHex, err)
	}
	return key
}

// checkECDSAVector checks a 64-byte r||s signature against a Wycheproof result, with the low-S
// rule of libsecp256k1: a valid signature with a high s must fail, and its twin with s replaced by
// n - s must pass. An invalid signature stays invalid under that change.
func checkECDSAVector(t *testing.T, id int, comment string, key *ECDSAPublicKey, hash *Hash, rBig, sBig *big.Int, valid bool) {
	if rBig.Cmp(curveN) >= 0 || sBig.Cmp(curveN) >= 0 {
		compact := append(bigTo32(rBig), bigTo32(sBig)...)
		if _, err := DeserializeECDSASignatureFromSlice(compact); err == nil {
			t.Errorf("tcId %d (%s): r or s >= n parsed", id, comment)
		}
		if valid {
			t.Errorf("tcId %d (%s): a valid vector has r or s >= n", id, comment)
		}
		return
	}
	check := func(s *big.Int, expected bool, what string) {
		sig, err := DeserializeECDSASignatureFromSlice(append(bigTo32(rBig), bigTo32(s)...))
		if err != nil {
			t.Errorf("tcId %d (%s): %s: does not parse: %v", id, comment, what, err)
			return
		}
		if got := key.ECDSAVerify(hash, sig); got != expected {
			t.Errorf("tcId %d (%s): %s: verify returned %t, expected %t", id, comment, what, got, expected)
		}
	}
	isHigh := sBig.Cmp(curveHalfN) > 0
	check(sBig, valid && !isHigh, "as given")
	if sBig.Sign() != 0 {
		twin := new(big.Int).Sub(curveN, sBig)
		check(twin, valid && isHigh, "with s negated")
	}
}

func TestWycheproofECDSAP1363(t *testing.T) {
	file := readWycheproof(t, "wycheproof_ecdsa_secp256k1_sha256_p1363_test.json.gz")
	ran := 0
	for _, group := range file.TestGroups {
		if group.Sha != "SHA-256" {
			t.Fatalf("unexpected hash %s", group.Sha)
		}
		key := compressWycheproofKey(t, group.PublicKey.Uncompressed)
		for _, test := range group.Tests {
			valid := test.Result == "valid"
			if !valid && test.Result != "invalid" {
				t.Fatalf("tcId %d: unexpected result %s", test.TcID, test.Result)
			}
			hash := Hash(sha256.Sum256(mustHex(t, test.Msg)))
			sig := mustHex(t, test.Sig)
			if len(sig) != 64 {
				if valid {
					t.Errorf("tcId %d: valid signature of %d bytes", test.TcID, len(sig))
				}
				if _, err := DeserializeECDSASignatureFromSlice(sig); err == nil {
					t.Errorf("tcId %d: a signature of %d bytes parsed", test.TcID, len(sig))
				}
				continue
			}
			ran++
			checkECDSAVector(t, test.TcID, test.Comment, key, &hash,
				new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]), valid)
		}
	}
	if ran < 200 {
		t.Fatalf("only %d vectors ran", ran)
	}
}

// parseStrictDER parses a DER ECDSA signature under BIP66's strict rules, returning r and s.
func parseStrictDER(sig []byte) (r, s *big.Int, ok bool) {
	if len(sig) < 8 || len(sig) > 72 || sig[0] != 0x30 || int(sig[1]) != len(sig)-2 {
		return nil, nil, false
	}
	readInt := func(b []byte) (v *big.Int, rest []byte, ok bool) {
		if len(b) < 2 || b[0] != 0x02 {
			return nil, nil, false
		}
		n := int(b[1])
		if n == 0 || n >= 0x80 || len(b) < 2+n {
			return nil, nil, false
		}
		body := b[2 : 2+n]
		if body[0]&0x80 != 0 {
			return nil, nil, false
		}
		if n > 1 && body[0] == 0 && body[1]&0x80 == 0 {
			return nil, nil, false
		}
		return new(big.Int).SetBytes(body), b[2+n:], true
	}
	r, rest, ok := readInt(sig[2:])
	if !ok {
		return nil, nil, false
	}
	s, rest, ok = readInt(rest)
	if !ok || len(rest) != 0 {
		return nil, nil, false
	}
	return r, s, true
}

// TestWycheproofECDSABitcoin runs the Wycheproof vectors that already apply Bitcoin's low-S rule.
// Their signatures are DER; the ones that are not strict DER are invalid, which is all this API
// could say about them, and the rest are converted to the 64-byte form.
func TestWycheproofECDSABitcoin(t *testing.T) {
	file := readWycheproof(t, "wycheproof_ecdsa_secp256k1_sha256_bitcoin_test.json.gz")
	ran, encodingOnly := 0, 0
	for _, group := range file.TestGroups {
		key := compressWycheproofKey(t, group.PublicKey.Uncompressed)
		for _, test := range group.Tests {
			valid := test.Result == "valid"
			if !valid && test.Result != "invalid" {
				t.Fatalf("tcId %d: unexpected result %s", test.TcID, test.Result)
			}
			hash := Hash(sha256.Sum256(mustHex(t, test.Msg)))
			r, s, ok := parseStrictDER(mustHex(t, test.Sig))
			if !ok {
				if valid {
					t.Errorf("tcId %d (%s): a valid signature is not strict DER", test.TcID, test.Comment)
				}
				encodingOnly++
				continue
			}
			if valid && s.Cmp(curveHalfN) > 0 {
				t.Fatalf("tcId %d: a valid bitcoin vector has a high s", test.TcID)
			}
			ran++
			checkECDSAVector(t, test.TcID, test.Comment, key, &hash, r, s, valid)
		}
	}
	t.Logf("%d vectors ran, %d were rejected by their DER encoding alone", ran, encodingOnly)
	if ran < 200 {
		t.Fatalf("only %d vectors ran", ran)
	}
}
