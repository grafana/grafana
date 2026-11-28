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
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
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

	patterns sync.Map // compiled `pattern`s, by pattern
}

type file struct {
	Settings *Schema `json:"settings"`
}

// Load reads the schema from a plugin's files. It returns nil without an error
// when the plugin ships none, and an error when the file is unusable.
func Load(fsys fs.FS) (*Schema, error) {
	if err := checkInsideBase(fsys); err != nil {
		return nil, err
	}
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

// checkInsideBase refuses a schema file, or a directory on its way, that is a
// symlink out of the plugin directory. The plugin file system follows
// symlinks when it opens a file, so it is checked here. File systems without
// a directory on disk (those without Base) have nothing to escape to.
func checkInsideBase(fsys fs.FS) error {
	b, ok := fsys.(interface{ Base() string })
	if !ok || b.Base() == "" {
		return nil
	}
	base, err := filepath.EvalSymlinks(b.Base())
	if err != nil {
		return nil // no directory, no file
	}
	file, err := filepath.EvalSymlinks(filepath.Join(b.Base(), filepath.FromSlash(FileName)))
	if err != nil {
		return nil // no schema
	}
	rel, err := filepath.Rel(base, file)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s is not inside the plugin directory", FileName)
	}
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", FileName)
	}
	return nil
}

// Placement is what the hub needs to list a plugin: the root `x-grafana-settings`
// object verbatim, plus the spec's title and description when present.
func (s *Schema) Placement() map[string]any {
	out := map[string]any{}
	if p, ok := s.Spec["x-grafana-settings"].(map[string]any); ok {
		for k, v := range p {
			out[k] = v
		}
	}
	for _, k := range []string{"title", "description"} {
		if v, ok := s.Spec[k].(string); ok && v != "" {
			out[k] = v
		}
	}
	return out
}

type cacheKey struct {
	pluginID, version string
	modTime           time.Time
	size              int64
}

// Cache keeps parsed schemas, so listing about a hundred plugins does not read
// and parse their files on every request. An entry is valid for one plugin
// version and one state of the file; nothing is stored outside memory.
type Cache struct {
	mu      sync.RWMutex
	entries map[string]cacheEntry
}

type cacheEntry struct {
	key    cacheKey
	schema *Schema
}

func NewCache() *Cache { return &Cache{entries: map[string]cacheEntry{}} }

// Get is Load, served from memory while the plugin's version and file are unchanged.
// Failures are not cached.
func (c *Cache) Get(pluginID, version string, fsys fs.FS) (*Schema, error) {
	if err := checkInsideBase(fsys); err != nil {
		return nil, err
	}
	f, err := fsys.Open(FileName)
	if err != nil {
		return nil, nil //nolint:nilerr
	}
	info, err := f.Stat()
	_ = f.Close()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", FileName, err)
	}
	key := cacheKey{pluginID: pluginID, version: version, modTime: info.ModTime(), size: info.Size()}

	c.mu.RLock()
	e, ok := c.entries[pluginID]
	c.mu.RUnlock()
	if ok && e.key == key {
		return e.schema, nil
	}

	schema, err := Load(fsys)
	if err != nil {
		return nil, err
	}
	if schema != nil {
		c.mu.Lock()
		c.entries[pluginID] = cacheEntry{key: key, schema: schema}
		c.mu.Unlock()
	}
	return schema, nil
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
