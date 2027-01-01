package mldsa

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// The CIRCL release that decides which ML-DSA signatures are valid, and its hash in go.sum.
const (
	pinnedCIRCL     = "github.com/cloudflare/circl v1.6.5"
	pinnedCIRCLHash = "h1:O64F26HEqNhznd/hrC5KZXVKYuKM2rx4deZDTc4ihQA="
)

// TestCIRCLIsPinned fails when go.mod builds another CIRCL, which a go get -u or an update of another
// dependency can cause without anyone meaning to.
//
// Another version is a consensus change: nodes that accept different signatures split the chain, and a
// release can change that (v1.6.5 did for Dilithium and EdDilithium, though not for ML-DSA). Before changing
// the pin, read the diff of sign/mldsa, sign/internal/dilithium, internal/sha3 and simd/keccakf1600, pass
// the "ML-DSA" CI job on every platform, and run both fuzz targets and the long TestAccumulated.
func TestCIRCLIsPinned(t *testing.T) {
	const root = "../../../../"
	goMod, err := os.ReadFile(root + "go.mod")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for line := range strings.Lines(string(goMod)) {
		line, _, _ = strings.Cut(line, "//")
		// A replace directive names the module too, and is as much a change as another version.
		if strings.Contains(line, "cloudflare/circl") {
			found = append(found, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "require ")))
		}
	}
	if !slices.Equal(found, []string{pinnedCIRCL}) {
		t.Errorf("go.mod has %q, expected only %q: another CIRCL is a consensus change", found, pinnedCIRCL)
	}

	goSum, err := os.ReadFile(root + "go.sum")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(goSum), pinnedCIRCL+" "+pinnedCIRCLHash) {
		t.Errorf("go.sum does not have %s %s", pinnedCIRCL, pinnedCIRCLHash)
	}
}
