// Package settingsschema reads the settings schema an app plugin ships as
// schema/v0alpha1.json and validates plugin settings against it. The settings
// API's admission and the legacy settings endpoint share it, so a value is
// accepted or refused the same way on both.
package settingsschema

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
)

// FileName is where a plugin ships its settings schema, relative to the plugin root.
const FileName = "schema/" + apiVersion + ".json"

// apiVersion is the settings API version the schema file describes.
const apiVersion = "v0alpha1"

// maxFileSize bounds what is read from a plugin's schema file.
const maxFileSize = 1 << 20

// readFile returns the schema file's content, or nil when the plugin ships none.
func readFile(fsys fs.FS) ([]byte, error) {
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
	return raw, nil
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

// Cache keeps parsed schemas and their validators, so a request does not parse
// a plugin's file and prepare its validator again. The file is read each time
// and an entry is reused only while its content hash is the same, so an edit
// is always seen; nothing is stored outside memory. It is safe for concurrent use.
type Cache struct {
	mu      sync.Mutex
	entries map[string]cacheEntry
}

type cacheEntry struct {
	hash      [sha256.Size]byte
	settings  *pluginschema.Settings
	validator *Validator
	err       error // the content does not parse
}

// repeatedError is an error already returned for the same content, so the
// caller has already reported it.
type repeatedError struct{ error }

func (e repeatedError) Unwrap() error { return e.error }

// IsRepeated reports whether err is one Get has already returned for the same
// file content, so a caller logging it can stay quiet.
func IsRepeated(err error) bool {
	var r repeatedError
	return errors.As(err, &r)
}

func NewCache() *Cache { return &Cache{entries: map[string]cacheEntry{}} }

// Get is Load with a validator for the result, served from memory while the
// plugin's file content is unchanged. Both are nil without an error when the
// plugin ships no settings schema. Content that does not parse is remembered
// too, and not parsed again: the same bytes give the same error, marked by
// IsRepeated after the first time. Problems with the file itself (a symlink
// out, a read error) are not cached.
func (c *Cache) Get(pluginID string, fsys fs.FS) (*pluginschema.Settings, *Validator, error) {
	raw, err := readFile(fsys)
	if err != nil || raw == nil {
		return nil, nil, err
	}
	hash := sha256.Sum256(raw)

	c.mu.Lock()
	e, ok := c.entries[pluginID]
	c.mu.Unlock()
	if ok && e.hash == hash {
		if e.err != nil {
			return nil, nil, repeatedError{e.err}
		}
		return e.settings, e.validator, nil
	}

	e = cacheEntry{hash: hash}
	e.settings, e.err = Parse(raw)
	if e.err == nil && e.settings == nil {
		return nil, nil, nil
	}
	if e.err == nil {
		e.validator, e.err = NewValidator(e.settings)
		if e.err != nil {
			e.settings = nil
		}
	}
	c.mu.Lock()
	c.entries[pluginID] = e
	c.mu.Unlock()
	return e.settings, e.validator, e.err
}

// rawFile is the part of a schema file the guards look at, decoded without
// types so every keyword, known or not, is seen.
type rawFile struct {
	Settings *struct {
		Spec         json.RawMessage                `json:"spec"`
		SecureValues []pluginschema.SecureValueInfo `json:"secureValues"`
	} `json:"settings"`
}

// Parse decodes the contents of a schema file as the plugin loader does. It
// returns nil without an error when the file declares no settings.
func Parse(raw []byte) (*pluginschema.Settings, error) {
	var parsed rawFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", FileName, err)
	}
	s := parsed.Settings
	if s == nil {
		return nil, nil
	}
	if err := checkSpec(s.Spec, s.SecureValues); err != nil {
		return nil, err
	}

	schema := &pluginschema.PluginSchema{TargetAPIVersion: apiVersion}
	if err := pluginschema.Load(raw, schema); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", FileName, err)
	}
	if schema.TargetAPIVersion != apiVersion {
		return nil, fmt.Errorf("%s targets %q, not %q", FileName, schema.TargetAPIVersion, apiVersion)
	}
	if schema.SettingsSchema.IsZero() {
		return nil, nil
	}
	return schema.SettingsSchema, nil
}

// Check runs the guards Parse applies to a schema file on settings decoded
// elsewhere, such as by the plugin loader, so a schema refused when read
// from the file is refused there too. Nil or zero settings pass.
func Check(s *pluginschema.Settings) error {
	if s.IsZero() {
		return nil
	}
	var spec json.RawMessage
	if s.Spec != nil {
		raw, err := json.Marshal(s.Spec)
		if err != nil {
			return fmt.Errorf("settings.spec: %w", err)
		}
		spec = raw
	}
	return checkSpec(spec, s.SecureValues)
}

// checkSpec refuses a jsonData schema and secure values that a form or a
// validator could not handle.
func checkSpec(raw json.RawMessage, secureValues []pluginschema.SecureValueInfo) error {
	if len(raw) == 0 || string(raw) == "null" {
		return errors.New("settings.spec is missing")
	}
	var spec map[string]any
	if err := json.Unmarshal(raw, &spec); err != nil {
		return errors.New("settings.spec must be an object")
	}
	if t, ok := spec["type"].(string); !ok || t != "object" {
		return errors.New(`settings.spec must have type "object"`)
	}
	declared, err := secureKeys(secureValues)
	if err != nil {
		return err
	}
	if err := checkLimits(spec); err != nil {
		return err
	}
	return checkSecrets(spec, declared)
}

func secureKeys(values []pluginschema.SecureValueInfo) (map[string]bool, error) {
	seen := make(map[string]bool, len(values))
	for _, v := range values {
		if v.Key == "" {
			return nil, errors.New("settings.secureValues has an entry without a key")
		}
		if seen[v.Key] {
			return nil, fmt.Errorf("settings.secureValues declares %q twice", v.Key)
		}
		seen[v.Key] = true
	}
	return seen, nil
}

const (
	maxSchemaDepth = 32
	maxProperties  = 1000
	// maxJSONDepth bounds nesting in any keyword, including annotations.
	maxJSONDepth = 100
)

// checkLimits refuses a schema that a form or a validator could not handle:
// it is walked by both, so its size is bounded when it is read.
func checkLimits(spec map[string]any) error {
	if jsonDepth(spec, 0) > maxJSONDepth {
		return fmt.Errorf("settings.spec is nested more than %d levels", maxJSONDepth)
	}
	props := 0
	return walkNodes(spec, 1, &props)
}

func jsonDepth(v any, depth int) int {
	if depth > maxJSONDepth {
		return depth
	}
	deepest := depth
	switch t := v.(type) {
	case map[string]any:
		for _, c := range t {
			deepest = max(deepest, jsonDepth(c, depth+1))
		}
	case []any:
		for _, c := range t {
			deepest = max(deepest, jsonDepth(c, depth+1))
		}
	}
	return deepest
}

// walkNodes counts properties and checks the depth of schema nodes: nodes
// reached through properties, items and additionalProperties.
func walkNodes(node map[string]any, depth int, props *int) error {
	if depth > maxSchemaDepth {
		return fmt.Errorf("settings.spec is nested more than %d schema levels", maxSchemaDepth)
	}
	if p, ok := node["properties"].(map[string]any); ok {
		*props += len(p)
		if *props > maxProperties {
			return fmt.Errorf("settings.spec declares more than %d properties", maxProperties)
		}
		for _, c := range p {
			if m, ok := c.(map[string]any); ok {
				if err := walkNodes(m, depth+1, props); err != nil {
					return err
				}
			}
		}
	}
	for _, k := range []string{"items", "additionalProperties"} {
		if m, ok := node[k].(map[string]any); ok {
			if err := walkNodes(m, depth+1, props); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkSecrets requires secureValues and writeOnly properties to agree. The
// form hides a writeOnly field it has no secure value for, and a secure value
// it has no field for can never be sent, so either would make the plugin's
// settings impossible to save.
func checkSecrets(spec map[string]any, declared map[string]bool) error {
	props, _ := spec["properties"].(map[string]any)
	for key := range declared {
		p, _ := props[key].(map[string]any)
		if w, _ := p["writeOnly"].(bool); !w {
			return fmt.Errorf("secure value %q has no writeOnly property of that name", key)
		}
	}
	for key, raw := range props {
		if p, _ := raw.(map[string]any); p != nil {
			if w, _ := p["writeOnly"].(bool); w && !declared[key] {
				return fmt.Errorf("writeOnly property %q is not declared in secureValues", key)
			}
		}
	}
	return nil
}
