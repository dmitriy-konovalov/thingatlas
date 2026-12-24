// Package homeboxfixture loads the committed synthetic HomeBox v0.27.1
// collection export used by import tests.
package homeboxfixture

import (
	"archive/zip"
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
)

const (
	// FileName is the name of the committed synthetic export archive.
	FileName = "homebox-v0.27.1-export.zip"
	// SchemaVersion is the manifest schema version of HomeBox v0.27.1 exports.
	SchemaVersion = 1
	// HomeboxVersion is the upstream release the fixture layout matches.
	HomeboxVersion = "v0.27.1"
	// GroupID is the synthetic source collection ID recorded in the archive.
	GroupID = "11111111-1111-4111-8111-111111111111"
)

//go:embed testdata/homebox-v0.27.1-export.zip
var fixtureFS embed.FS

// Bytes returns a copy of the synthetic export archive.
func Bytes() ([]byte, error) {
	data, err := fixtureFS.ReadFile("testdata/" + FileName)
	if err != nil {
		return nil, fmt.Errorf("read fixture archive: %w", err)
	}
	return bytes.Clone(data), nil
}

// Open returns the synthetic export archive opened with archive/zip.
func Open() (*zip.Reader, error) {
	data, err := Bytes()
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("open fixture archive: %w", err)
	}
	return zr, nil
}

// ReadFile returns the uncompressed contents of one archive entry.
func ReadFile(name string) ([]byte, error) {
	zr, err := Open()
	if err != nil {
		return nil, err
	}
	for _, file := range zr.File {
		if file.Name != name {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("open fixture entry %q: %w", name, err)
		}
		data, readErr := io.ReadAll(rc)
		closeErr := rc.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read fixture entry %q: %w", name, readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close fixture entry %q: %w", name, closeErr)
		}
		return data, nil
	}
	return nil, fmt.Errorf("fixture entry %q: %w", name, fs.ErrNotExist)
}

// Entries returns every archive entry keyed by its path.
func Entries() (map[string][]byte, error) {
	zr, err := Open()
	if err != nil {
		return nil, err
	}
	entries := make(map[string][]byte, len(zr.File))
	for _, file := range zr.File {
		rc, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("open fixture entry %q: %w", file.Name, err)
		}
		data, readErr := io.ReadAll(rc)
		closeErr := rc.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read fixture entry %q: %w", file.Name, readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close fixture entry %q: %w", file.Name, closeErr)
		}
		entries[file.Name] = data
	}
	return entries, nil
}

// ReadTable decodes one archive JSON file into dst.
func ReadTable(name string, dst any) error {
	data, err := ReadFile(name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("decode fixture entry %q: %w", name, err)
	}
	return nil
}
