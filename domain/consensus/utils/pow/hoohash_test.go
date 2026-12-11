package pow

import (
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"testing"

	"github.com/HoosatNetwork/HTND/v2/domain/consensus/model/externalapi"
)

// hoohashV2Vectors is testdata/hoohash_v2_vectors.json, generated from the HoohashV2 C reference by
// testdata/gen_hoohash_v2_vectors.c.
type hoohashV2Vectors struct {
	PoW []struct {
		PrevHeader string `json:"prevHeader"`
		Timestamp  int64  `json:"timestamp"`
		Nonce      uint64 `json:"nonce"`
		PoW        string `json:"pow"`
	} `json:"pow"`
	// Primitives hold IEEE-754 bit patterns as hex: hooSin(x), hooCos(x) and hooExp(y).
	Primitives []struct {
		X   string `json:"x"`
		Sin string `json:"sin"`
		Cos string `json:"cos"`
		Y   string `json:"y"`
		Exp string `json:"exp"`
	} `json:"primitives"`
}

func loadHoohashV2Vectors(t *testing.T) *hoohashV2Vectors {
	t.Helper()
	data, err := os.ReadFile("testdata/hoohash_v2_vectors.json")
	if err != nil {
		t.Fatalf("reading vectors: %v", err)
	}
	var vectors hoohashV2Vectors
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatalf("parsing vectors: %v", err)
	}
	if len(vectors.PoW) == 0 || len(vectors.Primitives) == 0 {
		t.Fatalf("vector file is empty")
	}
	return &vectors
}

func bitsFromHex(t *testing.T, s string) uint64 {
	t.Helper()
	v, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		t.Fatalf("bad bit pattern %q: %v", s, err)
	}
	return v
}

// TestHoohashV2Primitives checks hooSin, hooCos and hooExp bit for bit against the C reference, so a
// PoW mismatch can be traced to a primitive.
func TestHoohashV2Primitives(t *testing.T) {
	vectors := loadHoohashV2Vectors(t)
	for i, v := range vectors.Primitives {
		x := math.Float64frombits(bitsFromHex(t, v.X))
		y := math.Float64frombits(bitsFromHex(t, v.Y))
		if got, want := math.Float64bits(hooSin(x)), bitsFromHex(t, v.Sin); got != want {
			t.Errorf("vector %d: hooSin(%g) = %016x, want %016x", i, x, got, want)
		}
		if got, want := math.Float64bits(hooCos(x)), bitsFromHex(t, v.Cos); got != want {
			t.Errorf("vector %d: hooCos(%g) = %016x, want %016x", i, x, got, want)
		}
		if got, want := math.Float64bits(hooExp(y)), bitsFromHex(t, v.Exp); got != want {
			t.Errorf("vector %d: hooExp(%g) = %016x, want %016x", i, y, got, want)
		}
	}
}

// TestHoohashV2ReferenceVectors checks the full proof of work, both blake3 passes included, against
// the C reference.
func TestHoohashV2ReferenceVectors(t *testing.T) {
	vectors := loadHoohashV2Vectors(t)
	for i, v := range vectors.PoW {
		prevHeader, err := externalapi.NewDomainHashFromString(v.PrevHeader)
		if err != nil {
			t.Fatalf("vector %d: bad prevHeader: %v", i, err)
		}
		state := &State{
			mat:        *GenerateHoohashMatrix(prevHeader),
			PrevHeader: *prevHeader,
			Timestamp:  v.Timestamp,
			Nonce:      v.Nonce,
		}
		powNum, powHash := state.CalculateProofOfWorkValue()
		if got := hex.EncodeToString(powHash.ByteSlice()); got != v.PoW {
			t.Errorf("vector %d: pow = %s, want %s", i, got, v.PoW)
			continue
		}
		if powNum.Cmp(toBig(powHash)) != 0 {
			t.Errorf("vector %d: pow value does not match pow hash", i)
		}
	}
}

// BenchmarkHoohashV2 measures one proof-of-work evaluation for a fixed matrix: what a miner pays per
// nonce, and a validating node per header on top of building the matrix.
func BenchmarkHoohashV2(b *testing.B) {
	prevHeader := externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{
		0xa4, 0x9d, 0xbc, 0x7d, 0x44, 0xae, 0x83, 0x25, 0x38, 0x23, 0x59, 0x2f, 0xd3, 0x88, 0xf2, 0x19,
		0xf3, 0xcb, 0x83, 0x63, 0x9d, 0x54, 0xc9, 0xe4, 0xc3, 0x15, 0x4d, 0xb3, 0x6f, 0x2b, 0x51, 0x57})
	state := &State{mat: *GenerateHoohashMatrix(prevHeader), PrevHeader: *prevHeader, Timestamp: 1725374568455}
	b.ResetTimer()
	for b.Loop() {
		state.CalculateProofOfWorkValue()
		state.IncrementNonce()
	}
}

// BenchmarkGenerateHoohashMatrix measures building the per-block matrix.
func BenchmarkGenerateHoohashMatrix(b *testing.B) {
	prevHeader := externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{1, 2, 3})
	for b.Loop() {
		GenerateHoohashMatrix(prevHeader)
	}
}

// fmaInstruction matches a fused multiply-add in `go build -gcflags=-S` output on any architecture
// Go fuses on: FMADDD/FNMSUBD (arm64, riscv64, loong64), FMADD/FMSUB (ppc64le, s390x) and
// VFMADD231SD and friends (amd64 from GOAMD64=v3).
var fmaInstruction = regexp.MustCompile(`\)\s+(V?FN?M(?:ADD|SUB)\w*)\s`)

// TestHoohashV2NoFMA compiles this package for every architecture on which Go fuses x*y+z, and fails
// if any fused multiply-add is emitted. A fused operation skips a rounding, so a node or miner built
// with one computes different hashes from the rest of the network. See the determinism rule in
// hoohash.go.
func TestHoohashV2NoFMA(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-compiles the package for six targets")
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not found")
	}
	const pkg = "github.com/HoosatNetwork/HTND/v2/domain/consensus/utils/pow"
	targets := []struct{ arch, env string }{
		{"arm64", ""},
		{"ppc64le", ""},
		{"s390x", ""},
		{"riscv64", ""},
		{"loong64", ""},
		{"amd64", "GOAMD64=v3"},
	}
	for _, target := range targets {
		t.Run(target.arch, func(t *testing.T) {
			cmd := exec.Command(goTool, "build", "-gcflags="+pkg+"=-S", pkg)
			cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+target.arch, "CGO_ENABLED=0")
			if target.env != "" {
				cmd.Env = append(cmd.Env, target.env)
			}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("cross-compiling for %s: %v\n%s", target.arch, err, out)
			}
			// The compiler output must be the assembly listing of this package; an empty or
			// unrelated output would make the check pass vacuously.
			if !regexp.MustCompile(`hooSinPoly`).Match(out) {
				t.Fatalf("no assembly listing for hooSinPoly in the compiler output for %s", target.arch)
			}
			for _, match := range fmaInstruction.FindAllSubmatch(out, -1) {
				t.Errorf("%s: fused multiply-add %s emitted", target.arch, match[1])
			}
		})
	}
}
