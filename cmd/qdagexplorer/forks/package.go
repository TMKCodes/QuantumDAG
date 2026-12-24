package forks

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"embed"
	"encoding/json"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/pkg/errors"
)

// compressedFile is a file as a zip archive stores it. The programs are the same in every package, so they
// are compressed once, when the explorer starts.
type compressedFile struct {
	name     string
	header   zip.FileHeader
	contents []byte
}

func compress(name string, contents []byte) (*compressedFile, error) {
	var buffer bytes.Buffer
	writer, err := flate.NewWriter(&buffer, flate.DefaultCompression)
	if err != nil {
		return nil, errors.WithStack(err)
	}
	if _, err := writer.Write(contents); err != nil {
		return nil, errors.WithStack(err)
	}
	if err := writer.Close(); err != nil {
		return nil, errors.WithStack(err)
	}
	return &compressedFile{name: name, contents: buffer.Bytes(), header: zip.FileHeader{
		Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(contents),
		CompressedSize64: uint64(buffer.Len()), UncompressedSize64: uint64(len(contents)),
	}}, nil
}

// packager makes packages for the platforms that have all their programs.
type packager struct {
	license   *compressedFile
	programs  map[string][]*compressedFile
	platforms []*platform
}

func newPackager(binariesDir string) (*packager, error) {
	license, err := os.ReadFile(filepath.Join(binariesDir, licenseFilename))
	if err != nil {
		return nil, errors.Wrapf(err, "%s holds no built programs: run once with --build-forks", binariesDir)
	}
	p := &packager{programs: make(map[string][]*compressedFile)}
	if p.license, err = compress(licenseFilename, license); err != nil {
		return nil, err
	}
	for _, platform := range platforms {
		files := make([]*compressedFile, 0, len(programs))
		for _, program := range programs {
			contents, err := os.ReadFile(filepath.Join(binariesDir, platform.ID, platform.executable(program.name)))
			if errors.Is(err, fs.ErrNotExist) {
				break
			}
			if err != nil {
				return nil, errors.WithStack(err)
			}
			file, err := compress(platform.executable(program.suffix), contents)
			if err != nil {
				return nil, err
			}
			files = append(files, file)
		}
		if len(files) < len(programs) {
			log.Warnf("Not offering %s: it lacks %s", platform.Label, programs[len(files)].name)
			continue
		}
		p.programs[platform.ID] = files
		p.platforms = append(p.platforms, platform)
	}
	if len(p.platforms) == 0 {
		return nil, errors.Errorf("%s holds the programs of no platform: run once with --build-forks", binariesDir)
	}
	return p, nil
}

func (p *packager) platform(id string) *platform {
	for _, platform := range p.platforms {
		if platform.ID == id {
			return platform
		}
	}
	return nil
}

//go:embed templates
var templateFiles embed.FS

// The templates only put the definition's ID and ports in scripts. Validate limits the ID to letters and
// digits, so nothing the visitor enters can become a command. Free text appears in the guide only.
var templates = template.Must(template.New("").ParseFS(templateFiles, "templates/*"))

type templateData struct {
	*dagconfig.NetworkDefinition
	NetworkName string
	// Run is what goes in front of a program's name to run it from the package's folder, and Extension what
	// goes after it. Script is the extension of the scripts.
	Run, Extension, Script string
	Windows, Mac           bool
	Start                  string
}

// write writes the package of a valid definition as a zip archive.
func (p *packager) write(writer io.Writer, definition *dagconfig.NetworkDefinition, platform *platform) error {
	archive := zip.NewWriter(writer)
	modified := time.UnixMilli(definition.GenesisTimestamp).UTC()
	if now := time.Now().UTC(); modified.After(now) {
		modified = now
	}
	folder := definition.ID + "/"

	writeText := func(name string, contents []byte, mode fs.FileMode) error {
		// The embedded files can have either line end, depending on how the source was checked out.
		contents = bytes.ReplaceAll(contents, []byte("\r\n"), []byte("\n"))
		if platform.goos == "windows" {
			contents = bytes.ReplaceAll(contents, []byte("\n"), []byte("\r\n"))
		}
		header := &zip.FileHeader{Name: folder + name, Method: zip.Deflate, Modified: modified}
		header.SetMode(mode)
		file, err := archive.CreateHeader(header)
		if err != nil {
			return errors.WithStack(err)
		}
		_, err = file.Write(contents)
		return errors.WithStack(err)
	}
	writeCompressed := func(name string, file *compressedFile, mode fs.FileMode) error {
		header := file.header
		header.Name = folder + name
		// CreateRaw does not fill in the older fields for the time, as CreateHeader does.
		header.SetModTime(modified)
		header.SetMode(mode)
		raw, err := archive.CreateRaw(&header)
		if err != nil {
			return errors.WithStack(err)
		}
		_, err = raw.Write(file.contents)
		return errors.WithStack(err)
	}

	definitionJSON, err := formatDefinition(definition)
	if err != nil {
		return err
	}
	if err := writeText(dagconfig.NetworkDefinitionFilename, definitionJSON, 0o644); err != nil {
		return err
	}

	data := &templateData{
		NetworkDefinition: definition, NetworkName: definition.NetworkName(),
		Run: "./", Script: ".sh", Mac: platform.goos == "darwin",
		Start: time.UnixMilli(definition.GenesisTimestamp).UTC().Format("2 January 2006 15:04 UTC"),
	}
	scripts := "sh"
	if platform.goos == "windows" {
		data.Run, data.Extension, data.Script, data.Windows = ".\\", ".exe", ".bat", true
		scripts = "bat"
	}
	names := map[string]string{"guide.txt": "START-HERE.txt"}
	for _, script := range []string{"start-first-node", "start-node", "start-wallet", "mine"} {
		names[script+"."+scripts] = script + data.Script
	}
	for _, templateName := range []string{
		"guide.txt", "start-first-node." + scripts, "start-node." + scripts, "start-wallet." + scripts, "mine." + scripts,
	} {
		var buffer bytes.Buffer
		if err := templates.ExecuteTemplate(&buffer, templateName, data); err != nil {
			return errors.WithStack(err)
		}
		mode := fs.FileMode(0o755)
		if strings.HasSuffix(templateName, ".txt") {
			mode = 0o644
		}
		if err := writeText(names[templateName], buffer.Bytes(), mode); err != nil {
			return err
		}
	}

	for _, program := range p.programs[platform.ID] {
		if err := writeCompressed(definition.ID+"-"+program.name, program, 0o755); err != nil {
			return err
		}
	}
	if err := writeCompressed(p.license.name, p.license, 0o644); err != nil {
		return err
	}
	return errors.WithStack(archive.Close())
}

func formatDefinition(definition *dagconfig.NetworkDefinition) ([]byte, error) {
	formatted, err := json.MarshalIndent(definition, "", "  ")
	return append(formatted, '\n'), errors.WithStack(err)
}
