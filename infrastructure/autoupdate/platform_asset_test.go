package autoupdate

import "testing"

// TestAssetForPlatform checks each platform against the asset names the release build (.github/workflows/deploy.yaml)
// uploads. Linux on arm64 is named aarch64 there. A platform without an archive must get an error: it used to get the
// first asset of the release, which can be another platform's archive or a checksum file.
func TestAssetForPlatform(t *testing.T) {
	release := newReleaseFixture(t)
	for _, name := range []string{"QDAG-v9.9.9-linux-amd64.zip", "QDAG-v9.9.9-linux-aarch64.zip",
		"QDAG-v9.9.9-windows-amd64.zip", "QDAG-v9.9.9-osx.zip"} {
		release.addAsset(name+".sha512sum", nil)
		release.addAsset(name, nil)
	}
	release.addAsset("SHA512SUMS", nil)

	for _, test := range []struct{ goos, goarch, want string }{
		{"linux", "amd64", "QDAG-v9.9.9-linux-amd64.zip"},
		{"linux", "arm64", "QDAG-v9.9.9-linux-aarch64.zip"},
		{"windows", "amd64", "QDAG-v9.9.9-windows-amd64.zip"},
		{"darwin", "arm64", "QDAG-v9.9.9-osx.zip"},
		{"windows", "arm64", ""},
		{"freebsd", "amd64", ""},
	} {
		name, url, err := release.release.assetFor(test.goos, test.goarch)
		if test.want == "" {
			if err == nil {
				t.Errorf("%s/%s: got %s, want an error", test.goos, test.goarch, name)
			}
			continue
		}
		if err != nil || name != test.want || url != "https://example.invalid/"+test.want {
			t.Errorf("%s/%s: got %q at %q (%v), want %s", test.goos, test.goarch, name, url, err, test.want)
		}
	}

	// An archive with another naming scheme is still found, and its checksum file is not taken for it.
	other := newReleaseFixture(t)
	other.addAsset("node_Linux_arm64.tar.gz.sha512sum", nil)
	other.addAsset("node_Linux_arm64.tar.gz", nil)
	if name, _, err := other.release.assetFor("linux", "arm64"); err != nil || name != "node_Linux_arm64.tar.gz" {
		t.Errorf("other naming scheme: got %q (%v)", name, err)
	}
}
