package forks

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// newTestServer serves packages with stand-ins for the programs of every platform but macOS.
func newTestServer(t *testing.T) *httptest.Server {
	binaries := t.TempDir()
	write := func(name string) {
		path := filepath.Join(binaries, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("MkdirAll: %+v", err)
		}
		if err := os.WriteFile(path, []byte(strings.Repeat(filepath.Base(name), 1000)), 0o600); err != nil {
			t.Fatalf("WriteFile: %+v", err)
		}
	}
	write(licenseFilename)
	for _, platform := range platforms {
		for index, program := range programs {
			if platform.goos != "darwin" || index == 0 {
				write(filepath.Join(platform.ID, platform.executable(program.name)))
			}
		}
	}
	packager, err := newPackager(binaries)
	if err != nil {
		t.Fatalf("newPackager: %+v", err)
	}
	handler := newHandler()
	handler.packager.Store(packager)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func validRequest() *forkRequest {
	return &forkRequest{
		Name: "Moon & Söns <b>", ID: "moonshot", Ticker: "MOON", AddressPrefix: "moon", GenesisMessage: "50% {{.ID}}",
		BlockReward: "0.25", YearlyReductionPercent: "12.5", LaunchBlocks: "0", LaunchBlockReward: "0",
		P2PPort: "20001", RPCPort: "20000", SeedNodes: []string{"203.0.113.5"},
	}
}

func createFork(t *testing.T, server *httptest.Server, request *forkRequest) *forkResponse {
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("Marshal: %+v", err)
	}
	response, err := http.Post(server.URL+Path+"create", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("Post: %+v", err)
	}
	defer response.Body.Close()
	result := &forkResponse{}
	if err := json.NewDecoder(response.Body).Decode(result); err != nil {
		t.Fatalf("Decode: %+v", err)
	}
	return result
}

func TestPackage(t *testing.T) {
	server := newTestServer(t)
	fork := createFork(t, server, validRequest())
	if len(fork.Problems) != 0 {
		t.Fatalf("problem: %s", fork.Problems[0])
	}

	for _, platform := range platforms {
		response, err := http.PostForm(server.URL+Path+"download", url.Values{"definition": {fork.Definition}, "platform": {platform.ID}})
		if err != nil {
			t.Fatalf("PostForm: %+v", err)
		}
		contents, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatalf("ReadAll: %+v", err)
		}
		if platform.goos == "darwin" {
			// It lacks programs, see newTestServer.
			if response.StatusCode != http.StatusBadRequest {
				t.Errorf("an incomplete platform got status %d", response.StatusCode)
			}
			continue
		}
		archive, err := zip.NewReader(bytes.NewReader(contents), int64(len(contents)))
		if err != nil {
			t.Fatalf("%s: NewReader: %+v", platform.ID, err)
		}
		files := make(map[string]string)
		for _, file := range archive.File {
			reader, err := file.Open()
			if err != nil {
				t.Fatalf("%s: Open: %+v", file.Name, err)
			}
			text, err := io.ReadAll(reader) // Also checks the checksum.
			if err != nil {
				t.Fatalf("%s: ReadAll: %+v", file.Name, err)
			}
			name, inFolder := strings.CutPrefix(file.Name, "moonshot/")
			if !inFolder {
				t.Errorf("%s is outside the package's folder", file.Name)
			}
			files[name] = string(text)
			runs := strings.HasSuffix(name, ".sh") || strings.HasSuffix(name, ".bat") || strings.HasPrefix(name, "moonshot-")
			if runs != (file.Mode()&0o100 != 0) {
				t.Errorf("%s has the mode %s", file.Name, file.Mode())
			}
			if file.Modified.Year() < 2020 {
				t.Errorf("%s is from %s", file.Name, file.Modified)
			}
		}
		for _, program := range programs {
			name := platform.executable("moonshot-" + program.suffix)
			if files[name] != strings.Repeat(platform.executable(program.name), 1000) {
				t.Errorf("%s: wrong %s", platform.ID, name)
			}
		}
		if len(files) != len(programs)+7 {
			t.Errorf("%s has %d files", platform.ID, len(files))
		}
		for name, text := range files {
			if strings.HasSuffix(name, ".bat") && strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") ||
				strings.HasSuffix(name, ".sh") && strings.Contains(text, "\r") {
				t.Errorf("%s: %s has the wrong line ends", platform.ID, name)
			}
		}
		definition, err := dagconfig.ParseNetworkDefinition(strings.NewReader(files[dagconfig.NetworkDefinitionFilename]))
		if err != nil {
			t.Fatalf("ParseNetworkDefinition: %+v", err)
		}
		if definition.NetworkName() != fork.NetworkName {
			t.Errorf("%s runs %s, not %s", platform.ID, definition.NetworkName(), fork.NetworkName)
		}
		if guide := files["START-HERE.txt"]; !strings.Contains(guide, "Moon & Söns <b> (MOON)") || strings.Contains(guide, "{{") {
			t.Errorf("wrong guide:\n%s", guide)
		}
	}

	response, err := http.Post(server.URL+Path+"open", "application/json", strings.NewReader(fork.Definition))
	if err != nil {
		t.Fatalf("Post: %+v", err)
	}
	defer response.Body.Close()
	opened := &forkResponse{}
	if err := json.NewDecoder(response.Body).Decode(opened); err != nil {
		t.Fatalf("Decode: %+v", err)
	}
	if opened.Definition != fork.Definition || opened.NetworkName != fork.NetworkName {
		t.Errorf("opening the file gave another network")
	}
}

func TestForkProblems(t *testing.T) {
	server := newTestServer(t)
	for name, test := range map[string]struct {
		field  string
		change func(*forkRequest)
	}{
		"name":       {"name", func(r *forkRequest) { r.Name = " " }},
		"decimals":   {"blockReward", func(r *forkRequest) { r.BlockReward = "0.123456789" }},
		"exponent":   {"blockReward", func(r *forkRequest) { r.BlockReward = "1e5" }},
		"fraction":   {"blockReward", func(r *forkRequest) { r.BlockReward = "1/2" }},
		"negative":   {"blockReward", func(r *forkRequest) { r.BlockReward = "-1" }},
		"huge":       {"blockReward", func(r *forkRequest) { r.BlockReward = "99999999999999999999999" }},
		"percent":    {"yearlyReductionPermille", func(r *forkRequest) { r.YearlyReductionPercent = "101" }},
		"port":       {"p2pPort", func(r *forkRequest) { r.P2PPort = "85537" }},
		"half block": {"launchBlocks", func(r *forkRequest) { r.LaunchBlocks = "0.5" }},
		"past":       {"genesisTimestamp", func(r *forkRequest) { r.StartTime = 1 }},
	} {
		request := validRequest()
		test.change(request)
		fork := createFork(t, server, request)
		if len(fork.Problems) != 1 || fork.Problems[0].Field != test.field || fork.Definition != "" {
			t.Errorf("%s: got %+v", name, fork)
		}
	}

	response, err := http.PostForm(server.URL+Path+"download", url.Values{
		"definition": {strings.Replace(createFork(t, server, validRequest()).Definition, `"moonshot"`, `"a & calc"`, 1)},
		"platform":   {"windows-amd64"},
	})
	if err != nil {
		t.Fatalf("PostForm: %+v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Errorf("a package was made with a command in its ID")
	}
}

// TestSiteFields pins that the site's form knows every field the server checks. The site's own tests check that the
// form shows them.
func TestSiteFields(t *testing.T) {
	form, err := os.ReadFile(filepath.Join("..", "site", "src", "client", "fork", "fork.ts"))
	if err != nil {
		t.Fatalf("ReadFile: %+v", err)
	}
	formatted, err := formatDefinition(dagconfig.NewNetworkDefinition())
	if err != nil {
		t.Fatalf("formatDefinition: %+v", err)
	}
	for _, match := range regexp.MustCompile(`"([A-Za-z0-9]+)":`).FindAllStringSubmatch(string(formatted), -1) {
		if field := match[1]; field != "formatVersion" && !strings.Contains(string(form), `"`+field+`"`) {
			t.Errorf("the site does not show problems of %s", field)
		}
	}
}

func TestNotReady(t *testing.T) {
	server := httptest.NewServer(newHandler())
	defer server.Close()
	fork := createFork(t, server, validRequest())
	if len(fork.Problems) != 0 || fork.Definition == "" {
		t.Fatalf("a fork cannot be described before the packages are ready: %+v", fork)
	}
	response, err := http.PostForm(server.URL+Path+"download", url.Values{"definition": {fork.Definition}, "platform": {"windows-amd64"}})
	if err != nil {
		t.Fatalf("PostForm: %+v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("a download got status %d", response.StatusCode)
	}
}
