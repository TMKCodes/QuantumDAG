package autoupdate

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha512"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// signChecksums runs the script that the release build signs SHA512SUMS with, and returns the signature, or nil if
// the script wrote none.
func signChecksums(t *testing.T, list []byte, signingKey any, pinnedKey string) (signature []byte, output string, err error) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the release build signs on Linux, and bash on Windows can be the one of WSL")
	}
	for _, program := range []string{"bash", "openssl"} {
		if _, err := exec.LookPath(program); err != nil {
			t.Skipf("%s is not installed", program)
		}
	}
	script, err := filepath.Abs("../../.github/workflows/sign-checksums.sh")
	if err != nil {
		t.Fatal(err)
	}

	keyPEM := ""
	if signingKey != nil {
		der, err := x509.MarshalPKCS8PrivateKey(signingKey)
		if err != nil {
			t.Fatal(err)
		}
		keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "SHA512SUMS"), list, 0644); err != nil {
		t.Fatal(err)
	}
	command := exec.Command("bash", script, "SHA512SUMS", pinnedKey)
	command.Dir = dir
	command.Env = append(os.Environ(), "RELEASE_SIGNING_KEY="+keyPEM)
	combined, runErr := command.CombinedOutput()

	signature, err = os.ReadFile(filepath.Join(dir, "SHA512SUMS.sig"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return signature, string(combined), runErr
}

// TestReleaseBuildSignatureIsAccepted checks that the updater installs an archive whose list the release build signed.
func TestReleaseBuildSignatureIsAccepted(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	publicKeyHex := hex.EncodeToString(publicKey)

	const archiveName = "QDAG-v9.9.9-linux-amd64.zip"
	archive := []byte("archive contents")
	list := []byte(fmt.Sprintf("%x  %s\n", sha512.Sum512(archive), archiveName))

	// Before a key is pinned, operators pass it with --autoupdate-public-key.
	for _, pinnedKey := range []string{publicKeyHex, strings.ToUpper(publicKeyHex), ""} {
		signature, output, err := signChecksums(t, list, privateKey, pinnedKey)
		if err != nil {
			t.Fatalf("pinned key %q: %v\n%s", pinnedKey, err, output)
		}

		fixture := newReleaseFixture(t)
		archivePath := fixture.writeArchive(t, archiveName, archive)
		fixture.addAsset(archiveName, archive)
		fixture.addAsset("SHA512SUMS", list)
		fixture.addAsset("SHA512SUMS.sig", signature)

		verifier, err := NewReleaseVerifier(publicKeyHex, false)
		if err != nil {
			t.Fatal(err)
		}
		err = verifier.VerifyArchive(context.Background(), fixture.fetch, fixture.release,
			archiveName, archivePath, t.TempDir())
		if err != nil {
			t.Errorf("pinned key %q: the updater refused the signature of the release build: %v", pinnedKey, err)
		}
	}
}

// TestReleaseBuildRefusesToSign checks the cases in which the release build must not publish a signature.
func TestReleaseBuildRefusesToSign(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name       string
		signingKey any
		pinnedKey  string
		wantError  bool
		wantOutput string
	}{
		{"no signing key and none pinned", nil, "", false, "not signed"},
		{"no signing key although one is pinned", nil, hex.EncodeToString(publicKey), true, "is not set"},
		{"another key than the pinned one", privateKey, strings.Repeat("ab", 32), true, "but verify.go pins"},
		{"not an ed25519 key", otherKey, "", true, "not an ed25519"},
	} {
		t.Run(test.name, func(t *testing.T) {
			signature, output, err := signChecksums(t, []byte("list\n"), test.signingKey, test.pinnedKey)
			if (err != nil) != test.wantError || !strings.Contains(output, test.wantOutput) {
				t.Errorf("got error %v and output %q", err, output)
			}
			if signature != nil {
				t.Error("a signature was written")
			}
			if bytes.Contains([]byte(output), []byte("PRIVATE KEY")) {
				t.Error("the output has the private key")
			}
		})
	}
}

// TestPinnedKeyIsReadableByTheReleaseBuild checks that deploy.yaml, which reads the pinned key from the source with
// sed, finds the line it looks for.
func TestPinnedKeyIsReadableByTheReleaseBuild(t *testing.T) {
	source, err := os.ReadFile("verify.go")
	if err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf("\nconst pinnedReleasePublicKey = %q\n", pinnedReleasePublicKey)
	if strings.Count(string(source), line) != 1 {
		t.Errorf("verify.go must have the line %q once", strings.TrimSpace(line))
	}
	if _, err := NewReleaseVerifier("", false); err != nil {
		t.Errorf("the pinned key cannot be used: %v", err)
	}
}
