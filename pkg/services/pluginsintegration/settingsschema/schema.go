// Package settingsschema reads the settings schema an app plugin ships as
// schema/v0alpha1.json and validates plugin settings against it. It serves the
// unified settings page; the file format is documented in
// public/app/features/unified-settings/README.md.
package settingsschema

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
)

// FileName is where a plugin ships its settings schema, relative to the plugin root.
const FileName = "schema/v0alpha1.json"

// maxFileSize bounds what is read from a plugin's schema file.
const maxFileSize = 1 << 20

// SecureValue declares one secure JSON data key.
type SecureValue struct {
	Key         string `json:"key"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// Schema is the settings part of a schema file. Spec is the JSON schema of
// jsonData; it is kept as decoded so x-grafana-* keywords reach clients untouched.
type Schema struct {
	Spec         map[string]any `json:"spec"`
	SecureValues []SecureValue  `json:"secureValues,omitempty"`
}

type file struct {
	Settings *Schema `json:"settings"`
}

// Load reads the schema from a plugin's files. It returns nil without an error
// when the plugin ships none, and an error when the file is unusable.
func Load(fsys fs.FS) (*Schema, error) {
	f, err := fsys.Open(FileName)
	if err != nil {
		// Plugin file systems report a missing file with their own sentinel,
		// so any failure to open is read as "no schema".
		return nil, nil //nolint:nilerr
	}
	defer func() { _ = f.Close() }()

	raw, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", FileName, err)
	}
	if len(raw) > maxFileSize {
		return nil, fmt.Errorf("%s is larger than %d bytes", FileName, maxFileSize)
	}
	return Parse(raw)
}

// Parse decodes the contents of a schema file. It returns nil without an error
// when the file declares no settings.
func Parse(raw []byte) (*Schema, error) {
	var parsed file
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", FileName, err)
	}
	s := parsed.Settings
	if s == nil {
		return nil, nil
	}
	if s.Spec == nil {
		return nil, errors.New("settings.spec is missing")
	}
	if t, ok := s.Spec["type"].(string); !ok || t != "object" {
		return nil, errors.New(`settings.spec must have type "object"`)
	}
	seen := make(map[string]bool, len(s.SecureValues))
	for _, v := range s.SecureValues {
		if v.Key == "" {
			return nil, errors.New("settings.secureValues has an entry without a key")
		}
		if seen[v.Key] {
			return nil, fmt.Errorf("settings.secureValues declares %q twice", v.Key)
		}
		seen[v.Key] = true
	}
	return s, nil
}
