package settingsschema

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/plugins"
)

func loadFixture(t *testing.T, name string) *Schema {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	s, err := Parse(raw)
	require.NoError(t, err)
	require.NotNil(t, s)
	return s
}

func valid() map[string]any {
	return map[string]any{"url": "https://example.com", "mode": "fast"}
}

func with(base map[string]any, kv ...any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	for i := 0; i < len(kv); i += 2 {
		out[kv[i].(string)] = kv[i+1]
	}
	return out
}

func TestValidate(t *testing.T) {
	s := loadFixture(t, "validation.json")
	tokenSet := map[string]bool{"token": true}
	tokenSent := map[string]string{"token": "REPLACE_ME"}

	tests := []struct {
		name    string
		json    map[string]any
		secure  map[string]string
		set     map[string]bool
		want    []Error
		wantNot string
	}{
		{name: "valid with secret already set", json: valid(), set: tokenSet},
		{name: "valid with secret sent", json: valid(), secure: tokenSent},
		{name: "unknown keys are allowed", json: with(valid(), "somethingElse", 42), set: tokenSet},
		{name: "null and empty optional values are unset", json: with(valid(), "timeout", nil, "owner", "", "code", ""), set: tokenSet},
		{name: "json numbers decoded as float64", json: with(valid(), "timeout", float64(30), "ratio", 0.5), set: tokenSet},
		{
			name: "wrong type string",
			json: with(valid(), "enabled", "yes"), set: tokenSet,
			want: []Error{{"jsonData.enabled", "must be true or false"}},
		},
		{
			name: "wrong type integer",
			json: with(valid(), "timeout", 1.5), set: tokenSet,
			want: []Error{{"jsonData.timeout", "must be a whole number"}},
		},
		{
			name: "wrong type number",
			json: with(valid(), "ratio", "0.5"), set: tokenSet,
			want: []Error{{"jsonData.ratio", "must be a number"}},
		},
		{
			name: "bad enum",
			json: with(valid(), "level", "trace"), set: tokenSet,
			want: []Error{{"jsonData.level", "must be one of the allowed values"}},
		},
		{
			name: "bad oneOf const",
			json: with(valid(), "mode", "medium"), set: tokenSet,
			want: []Error{{"jsonData.mode", "must be one of the allowed values"}},
		},
		{
			name: "below minimum",
			json: with(valid(), "timeout", float64(0)), set: tokenSet,
			want: []Error{{"jsonData.timeout", "must be at least 1"}},
		},
		{
			name: "above maximum",
			json: with(valid(), "timeout", float64(301)), set: tokenSet,
			want: []Error{{"jsonData.timeout", "must be at most 300"}},
		},
		{
			name: "pattern and length",
			json: with(valid(), "code", "ab"), set: tokenSet,
			want: []Error{
				{"jsonData.code", "must be at least 3 characters"},
				{"jsonData.code", "must match the required pattern"},
			},
		},
		{
			name: "too long",
			json: with(valid(), "code", "ABCD"), set: tokenSet,
			want: []Error{
				{"jsonData.code", "must be at most 3 characters"},
				{"jsonData.code", "must match the required pattern"},
			},
		},
		{
			name: "bad uri",
			json: with(valid(), "url", "not a uri"), set: tokenSet,
			want: []Error{{"jsonData.url", "must be a valid URI"}},
		},
		{
			name: "bad email",
			json: with(valid(), "owner", "Someone <a@b.c>"), set: tokenSet,
			want: []Error{{"jsonData.owner", "must be a valid email address"}},
		},
		{
			name: "bad duration",
			json: with(valid(), "interval", "soon"), set: tokenSet,
			want: []Error{{"jsonData.interval", "must be a valid duration, for example 30s or 5m"}},
		},
		{name: "good duration", json: with(valid(), "interval", "5m"), set: tokenSet},
		{
			name: "missing required",
			json: map[string]any{"mode": "fast"}, set: tokenSet,
			want: []Error{{"jsonData.url", "is required"}},
		},
		{
			name: "empty required string",
			json: with(valid(), "url", ""), set: tokenSet,
			want: []Error{{"jsonData.url", "is required"}},
		},
		{
			name: "nil jsonData",
			set:  tokenSet,
			want: []Error{{"jsonData.url", "is required"}, {"jsonData.mode", "is required"}},
		},
		{
			name: "map values must be strings",
			json: with(valid(), "headers", map[string]any{"X-A": "ok", "X-B": float64(1)}), set: tokenSet,
			want: []Error{{"jsonData.headers.X-B", "must be a string"}},
		},
		{
			name: "array items and size",
			json: with(valid(), "tags", []any{"a", float64(2), "c"}), set: tokenSet,
			want: []Error{
				{"jsonData.tags", "must have at most 2 items"},
				{"jsonData.tags[1]", "must be a string"},
			},
		},
		{
			name: "nested required and rules",
			json: with(valid(), "nested", map[string]any{"host": "x"}), set: tokenSet,
			want: []Error{{"jsonData.nested.host", "must be at least 2 characters"}},
		},
		{
			name: "nested required missing",
			json: with(valid(), "nested", map[string]any{}), set: tokenSet,
			want: []Error{{"jsonData.nested.host", "is required"}},
		},
		{
			name: "secret sent as plain jsonData",
			json: with(valid(), "apiKey", "LEAK-CANARY-1234"), set: tokenSet,
			want: []Error{{"jsonData.apiKey", "must be set as a secure value"}},
		},
		{name: "empty secret in jsonData is not a value", json: with(valid(), "apiKey", ""), set: tokenSet},
		{
			name: "undeclared secret",
			json: valid(), secure: map[string]string{"token": "REPLACE_ME", "sneaky": "REPLACE_ME"},
			want: []Error{{"secureJsonData.sneaky", "is not a secure value this plugin declares"}},
		},
		{
			name: "required secret neither sent nor set",
			json: valid(),
			want: []Error{{"secureJsonData.token", "is required"}},
		},
		{
			name: "required secret cleared",
			json: valid(), secure: map[string]string{"token": ""}, set: tokenSet,
			want: []Error{{"secureJsonData.token", "is required"}},
		},
		{
			name: "secret declared but optional may be absent",
			json: valid(), set: tokenSet,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := s.Validate(tc.json, tc.secure, tc.set)
			require.ElementsMatch(t, tc.want, got)
		})
	}
}

func TestValidate_NeverEchoesValues(t *testing.T) {
	s := loadFixture(t, "validation.json")
	const marker = "LEAK-CANARY-1234"
	got := s.Validate(
		map[string]any{
			"url":     marker,
			"mode":    marker,
			"level":   marker,
			"code":    marker,
			"owner":   marker,
			"timeout": marker,
			"headers": map[string]any{"k": 1, marker: marker},
			"nested":  marker,
		},
		map[string]string{"apiKey": marker, marker: marker},
		nil,
	)
	require.NotEmpty(t, got)
	for _, e := range got {
		require.NotContains(t, e.Message, marker, e.Path)
	}
	// A secret's key name appears in a path, but never what was sent for it.
	for _, e := range got {
		require.False(t, strings.HasSuffix(e.Path, "apiKey") && strings.Contains(e.Message, marker))
	}
}

func TestValidate_PocSample(t *testing.T) {
	s := loadFixture(t, "poc-settings.json")
	require.Empty(t, s.Validate(map[string]any{"url": "https://example.com", "authMode": "apiKey", "timeoutSeconds": float64(30), "advancedRules": map[string]any{"a": 1}}, map[string]string{"apiKey": "REPLACE_ME"}, nil))
	require.ElementsMatch(t,
		[]Error{
			{"jsonData.url", "must be a valid URI"},
			{"jsonData.authMode", "must be one of the allowed values"},
			{"jsonData.timeoutSeconds", "must be at most 300"},
			{"jsonData.enableTelemetry", "must be true or false"},
		},
		s.Validate(map[string]any{"url": "nope", "authMode": "oauth", "timeoutSeconds": float64(999), "enableTelemetry": "x"}, nil, nil),
	)
}

func TestLoadAndParse(t *testing.T) {
	good, err := os.ReadFile(filepath.Join("testdata", "poc-settings.json"))
	require.NoError(t, err)

	t.Run("keeps x-grafana annotations untouched", func(t *testing.T) {
		s, err := Load(fstest.MapFS{FileName: {Data: good}})
		require.NoError(t, err)
		props := s.Spec["properties"].(map[string]any)
		url := props["url"].(map[string]any)
		require.Equal(t, "connection", url["x-grafana-section"])
		require.Equal(t, map[string]any{"layers": []any{"stack"}}, props["authMode"].(map[string]any)["x-grafana-scope"])
		require.Contains(t, s.Spec, "x-grafana-sections")
		require.Equal(t, []SecureValue{{Key: "apiKey", Description: "API key used when authMode is apiKey"}}, s.SecureValues)
	})

	t.Run("no schema file", func(t *testing.T) {
		s, err := Load(fstest.MapFS{})
		require.NoError(t, err)
		require.Nil(t, s)
	})

	t.Run("no settings", func(t *testing.T) {
		s, err := Parse([]byte(`{"targetApiVersion":"v0alpha1","routes":{}}`))
		require.NoError(t, err)
		require.Nil(t, s)
	})

	for name, raw := range map[string]string{
		"not json":            `{`,
		"spec missing":        `{"settings":{}}`,
		"spec not an object":  `{"settings":{"spec":{"type":"string"}}}`,
		"secure without key":  `{"settings":{"spec":{"type":"object"},"secureValues":[{"description":"x"}]}}`,
		"duplicate secure":    `{"settings":{"spec":{"type":"object"},"secureValues":[{"key":"a"},{"key":"a"}]}}`,
		"spec of wrong shape": `{"settings":{"spec":[]}}`,
	} {
		t.Run("malformed: "+name, func(t *testing.T) {
			_, err := Load(fstest.MapFS{FileName: {Data: []byte(raw)}})
			require.Error(t, err)
		})
	}
}

func TestCache(t *testing.T) {
	v1 := `{"settings":{"spec":{"type":"object","title":"One","x-grafana-settings":{"group":"ai","weight":3}}}}`
	v2 := `{"settings":{"spec":{"type":"object","title":"Two"}}}`
	c := NewCache()
	fsys := fstest.MapFS{FileName: {Data: []byte(v1)}}

	a, err := c.Get("p", "1.0.0", fsys)
	require.NoError(t, err)
	b, err := c.Get("p", "1.0.0", fsys)
	require.NoError(t, err)
	require.Same(t, a, b, "served from memory while nothing changed")
	require.Equal(t, map[string]any{"group": "ai", "weight": float64(3), "title": "One"}, a.Placement())

	fsys[FileName] = &fstest.MapFile{Data: []byte(v2)}
	changed, err := c.Get("p", "1.0.0", fsys)
	require.NoError(t, err)
	require.Equal(t, "Two", changed.Spec["title"], "a changed file is read again")

	upgraded, err := c.Get("p", "2.0.0", fsys)
	require.NoError(t, err)
	require.NotSame(t, changed, upgraded, "a new plugin version is read again")

	fsys[FileName] = &fstest.MapFile{Data: []byte(`{`)}
	_, err = c.Get("p", "3.0.0", fsys)
	require.Error(t, err)
	none, err := c.Get("q", "1.0.0", fstest.MapFS{})
	require.NoError(t, err)
	require.Nil(t, none)
}

func TestValidate_Formats(t *testing.T) {
	s, err := Parse([]byte(`{"settings":{"spec":{"type":"object","properties":{
		"u":{"type":"string","format":"uri"},
		"e":{"type":"string","format":"email"},
		"d":{"type":"string","format":"duration"}}}}}`))
	require.NoError(t, err)
	bad := func(field, value string) bool {
		return len(s.Validate(map[string]any{field: value}, nil, nil)) > 0
	}
	for _, v := range []string{"https://example.com", "HTTP://host:8080/p?q=1", "grpc://h", "postgres://u@h/db"} {
		require.False(t, bad("u", v), v)
	}
	for _, v := range []string{"example.com", "mailto:a@b.c", "https://", "https:///x", "https://a b", "//host", "1http://x"} {
		require.True(t, bad("u", v), v)
	}
	for _, v := range []string{"a@b.co", "a.b+c@sub.example.org"} {
		require.False(t, bad("e", v), v)
	}
	for _, v := range []string{"a@b", "a b@c.d", "Name <a@b.c>", "@b.c"} {
		require.True(t, bad("e", v), v)
	}
	for _, v := range []string{"30s", "1h30m", "1.5h", "250ms", "2d", "1w", "10µs"} {
		require.False(t, bad("d", v), v)
	}
	for _, v := range []string{"30", "s", "1 h", "-5s", "1h-", "5min"} {
		require.True(t, bad("d", v), v)
	}
}

func TestValidate_Patterns(t *testing.T) {
	spec := func(pattern string) *Schema {
		s, err := Parse([]byte(`{"settings":{"spec":{"type":"object","properties":{"p":{"type":"string","pattern":` + pattern + `}}}}}`))
		require.NoError(t, err)
		return s
	}
	check := func(s *Schema, v string) []Error { return s.Validate(map[string]any{"p": v}, nil, nil) }

	t.Run("compiled once per schema", func(t *testing.T) {
		s := spec(`"^a+$"`)
		require.Empty(t, check(s, "aaa"))
		first, ok := s.patterns.Load("^a+$")
		require.True(t, ok)
		require.Len(t, check(s, "b"), 1)
		second, _ := s.patterns.Load("^a+$")
		require.Same(t, first.(*regexp.Regexp), second.(*regexp.Regexp))
	})

	t.Run("a pattern longer than the cap is not applied", func(t *testing.T) {
		s := spec(`"` + strings.Repeat("a", maxPatternLength+1) + `"`)
		require.Empty(t, check(s, "b"))
	})

	t.Run("a pattern Go cannot compile is not applied", func(t *testing.T) {
		s := spec(`"(?<=x)y"`)
		require.Empty(t, check(s, "z"))
	})

	t.Run("a value too long for a pattern is refused without matching", func(t *testing.T) {
		s := spec(`"^a+$"`)
		require.Equal(t, []Error{{"jsonData.p", "is too long"}}, check(s, strings.Repeat("a", maxPatternInput+1)))
		require.Empty(t, check(s, strings.Repeat("a", maxPatternInput)))
	})

	t.Run("long values are fine without a pattern", func(t *testing.T) {
		s, err := Parse([]byte(`{"settings":{"spec":{"type":"object","properties":{"p":{"type":"string"}}}}}`))
		require.NoError(t, err)
		require.Empty(t, check(s, strings.Repeat("a", maxPatternInput+1)))
	})
}

func TestLoad_RefusesSymlinksOutOfThePluginDirectory(t *testing.T) {
	outside := t.TempDir()
	secretFile := filepath.Join(outside, "other.json")
	require.NoError(t, os.WriteFile(secretFile, []byte(`{"settings":{"spec":{"type":"object","title":"outside"}}}`), 0o600))
	good := []byte(`{"settings":{"spec":{"type":"object","title":"inside"}}}`)

	newPlugin := func(t *testing.T) string {
		dir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "schema"), 0o750))
		return dir
	}
	load := func(dir string) (*Schema, error) {
		return NewCache().Get("p", "1.0.0", plugins.NewLocalFS(dir))
	}

	t.Run("regular file", func(t *testing.T) {
		dir := newPlugin(t)
		require.NoError(t, os.WriteFile(filepath.Join(dir, FileName), good, 0o600))
		s, err := load(dir)
		require.NoError(t, err)
		require.Equal(t, "inside", s.Spec["title"])
	})

	t.Run("file symlinked outside", func(t *testing.T) {
		dir := newPlugin(t)
		require.NoError(t, os.Symlink(secretFile, filepath.Join(dir, FileName)))
		s, err := load(dir)
		require.ErrorContains(t, err, "not inside the plugin directory")
		require.Nil(t, s)
		_, err = Load(plugins.NewLocalFS(dir))
		require.Error(t, err)
	})

	t.Run("schema directory symlinked outside", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.Symlink(outside, filepath.Join(dir, "schema")))
		require.NoError(t, os.Rename(secretFile, filepath.Join(outside, "v0alpha1.json")))
		_, err := load(dir)
		require.ErrorContains(t, err, "not inside the plugin directory")
	})

	t.Run("symlink that stays inside is fine", func(t *testing.T) {
		dir := newPlugin(t)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "real.json"), good, 0o600))
		require.NoError(t, os.Symlink(filepath.Join(dir, "real.json"), filepath.Join(dir, FileName)))
		s, err := load(dir)
		require.NoError(t, err)
		require.Equal(t, "inside", s.Spec["title"])
	})

	t.Run("a cached schema is not served once the file becomes a symlink out", func(t *testing.T) {
		dir := newPlugin(t)
		path := filepath.Join(dir, FileName)
		require.NoError(t, os.WriteFile(path, good, 0o600))
		c := NewCache()
		_, err := c.Get("p", "1.0.0", plugins.NewLocalFS(dir))
		require.NoError(t, err)
		require.NoError(t, os.Remove(path))
		require.NoError(t, os.Symlink(filepath.Join(outside, "v0alpha1.json"), path))
		_, err = c.Get("p", "1.0.0", plugins.NewLocalFS(dir))
		require.Error(t, err)
	})
}
