package forks

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/pkg/errors"
)

// platform is a system that packages can be made for.
type platform struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	goos   string
	goarch string
}

var platforms = []*platform{
	{ID: "windows-amd64", Label: "Windows", goos: "windows", goarch: "amd64"},
	{ID: "linux-amd64", Label: "Linux", goos: "linux", goarch: "amd64"},
	{ID: "linux-arm64", Label: "Linux on ARM", goos: "linux", goarch: "arm64"},
	{ID: "darwin-arm64", Label: "macOS", goos: "darwin", goarch: "arm64"},
}

func (p *platform) executable(name string) string {
	if p.goos == "windows" {
		return name + ".exe"
	}
	return name
}

// program is one of the programs in a package. In the package its name is the fork's ID and suffix.
type program struct {
	name   string
	source string
	suffix string
}

var programs = []*program{
	{name: "qdag", source: ".", suffix: "node"},
	{name: "qdagwallet", source: "./cmd/qdagwallet", suffix: "wallet"},
	{name: "qdagminer", source: "./cmd/qdagminer", suffix: "miner"},
	{name: "qdagstratum", source: "./cmd/qdagstratum", suffix: "stratum"},
	{name: "qdagseeder", source: "./cmd/qdagseeder", suffix: "seeder"},
	{name: "qdagctl", source: "./cmd/qdagctl", suffix: "ctl"},
}

const licenseFilename = "LICENSE"

// buildPrograms builds the programs of every platform from the repository at source into binariesDir. They are
// pure Go, so one machine can build all of them.
func buildPrograms(source, binariesDir string) error {
	binariesDir, err := filepath.Abs(binariesDir)
	if err != nil {
		return errors.WithStack(err)
	}
	for _, platform := range platforms {
		for _, program := range programs {
			output := filepath.Join(binariesDir, platform.ID, platform.executable(program.name))
			log.Infof("Building %s for %s", program.name, platform.Label)
			// The arguments are all constants, apart from the operator's own directory.
			command := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", output, program.source)
			command.Dir = source
			command.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+platform.goos, "GOARCH="+platform.goarch)
			if result, err := command.CombinedOutput(); err != nil {
				return errors.Errorf("could not build %s for %s: %s\n%s", program.name, platform.Label, err, result)
			}
		}
	}
	license, err := os.ReadFile(filepath.Join(source, licenseFilename))
	if err != nil {
		return errors.WithStack(err)
	}
	return errors.WithStack(os.WriteFile(filepath.Join(binariesDir, licenseFilename), license, 0o644))
}
