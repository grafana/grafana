package settingsschema

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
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
		"secure value without a writeOnly property": `{"settings":{"spec":{"type":"object","properties":{"a":{"type":"string"}}},"secureValues":[{"key":"a"}]}}`,
		"secure value without any property":         `{"settings":{"spec":{"type":"object"},"secureValues":[{"key":"a"}]}}`,
		"writeOnly property without a secure value": `{"settings":{"spec":{"type":"object","properties":{"a":{"type":"string","writeOnly":true}}}}}`,
	} {
		t.Run("malformed: "+name, func(t *testing.T) {
			_, err := Load(fstest.MapFS{FileName: {Data: []byte(raw)}})
			require.Error(t, err)
		})
	}
}

func TestCache(t *testing.T) {
	// Same length on purpose: size and modification time cannot tell them apart.
	v1 := `{"settings":{"spec":{"type":"object","title":"One","x-grafana-settings":{"group":"ai","weight":3}}}}`
	v2 := `{"settings":{"spec":{"type":"object","title":"Two","x-grafana-settings":{"group":"ai","weight":3}}}}`
	require.Len(t, v2, len(v1))
	c := NewCache()
	fsys := fstest.MapFS{FileName: {Data: []byte(v1)}}

	a, err := c.Get("p", fsys)
	require.NoError(t, err)
	b, err := c.Get("p", fsys)
	require.NoError(t, err)
	require.Same(t, a, b, "served from memory while nothing changed")
	require.Equal(t, map[string]any{"group": "ai", "weight": float64(3), "title": "One"}, a.Placement("p"))

	fsys[FileName] = &fstest.MapFile{Data: []byte(v2)}
	changed, err := c.Get("p", fsys)
	require.NoError(t, err)
	require.Equal(t, "Two", changed.Spec["title"], "an edit of the same size is read again")

	other, err := c.Get("q", fsys)
	require.NoError(t, err)
	require.NotSame(t, changed, other, "entries are per plugin")

	fsys[FileName] = &fstest.MapFile{Data: []byte(`{`)}
	_, err = c.Get("p", fsys)
	require.Error(t, err)
	none, err := c.Get("r", fstest.MapFS{})
	require.NoError(t, err)
	require.Nil(t, none)
}

func TestCache_Concurrent(t *testing.T) {
	c := NewCache()
	mk := func(title string) fstest.MapFS {
		return fstest.MapFS{FileName: {Data: []byte(`{"settings":{"spec":{"type":"object","title":"` + title + `"}}}`)}}
	}
	files := []fstest.MapFS{mk("A"), mk("B")}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 200; n++ {
				want := []string{"A", "B"}[(i+n)%2]
				s, err := c.Get("p", files[(i+n)%2])
				if err != nil || s.Spec["title"] != want {
					t.Errorf("got %v, %v; want %s", s, err, want)
					return
				}
				s.Validate(map[string]any{"x": 1}, nil, nil)
			}
		}()
	}
	wg.Wait()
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
		return NewCache().Get("p", plugins.NewLocalFS(dir))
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
		_, err := c.Get("p", plugins.NewLocalFS(dir))
		require.NoError(t, err)
		require.NoError(t, os.Remove(path))
		require.NoError(t, os.Symlink(filepath.Join(outside, "v0alpha1.json"), path))
		_, err = c.Get("p", plugins.NewLocalFS(dir))
		require.Error(t, err)
	})
}

func TestParse_Limits(t *testing.T) {
	nested := func(depth int) string {
		node := `{"type":"string"}`
		for i := 0; i < depth; i++ {
			node = `{"type":"object","properties":{"a":` + node + `}}`
		}
		return node
	}
	wrap := func(spec string) []byte { return []byte(`{"settings":{"spec":` + spec + `}}`) }

	_, err := Parse(wrap(nested(maxSchemaDepth - 1)))
	require.NoError(t, err)
	_, err = Parse(wrap(nested(maxSchemaDepth + 1)))
	require.ErrorContains(t, err, "schema levels")

	props := func(n int) string {
		var b strings.Builder
		b.WriteString(`{"type":"object","properties":{`)
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(`"p` + strconv.Itoa(i) + `":{"type":"string"}`)
		}
		b.WriteString(`}}`)
		return b.String()
	}
	_, err = Parse(wrap(props(maxProperties)))
	require.NoError(t, err)
	_, err = Parse(wrap(props(maxProperties + 1)))
	require.ErrorContains(t, err, "properties")

	// Properties are counted across levels, not per object.
	half := props(maxProperties/2 + 1)
	_, err = Parse(wrap(`{"type":"object","properties":{"x":` + half + `,"y":` + half + `}}`))
	require.ErrorContains(t, err, "properties")

	pages := func(n int) string {
		return `{"type":"object","x-grafana-settings":{"pages":[` + strings.TrimSuffix(strings.Repeat(`{"id":"a"},`, n), ",") + `]}}`
	}
	_, err = Parse(wrap(pages(maxPlacementPgs)))
	require.NoError(t, err)
	_, err = Parse(wrap(pages(maxPlacementPgs + 1)))
	require.ErrorContains(t, err, "pages")

	deep := strings.Repeat(`[`, maxJSONDepth+5) + strings.Repeat(`]`, maxJSONDepth+5)
	_, err = Parse(wrap(`{"type":"object","x-grafana-junk":` + deep + `}`))
	require.ErrorContains(t, err, "nested")
}

func TestPlacement(t *testing.T) {
	long := func(n int) string { return strings.Repeat("é", n) }
	spec := map[string]any{
		"title": long(300),
		"x-grafana-settings": map[string]any{
			"group":       "ai",
			"icon":        "ai-sparkle",
			"weight":      float64(7),
			"form":        false,
			"description": "annotation description",
			"keywords":    append([]any{"ok", long(51), float64(3)}, make([]any, 30)...),
			"evil":        map[string]any{"huge": long(100000)},
			"pages": []any{
				map[string]any{"id": "good", "title": long(300), "url": "/a/my-app/page?x=1#f", "icon": "cog", "weight": float64(1), "keywords": []any{"k"}, "extra": "dropped"},
				map[string]any{"id": "root", "title": "Root", "url": "/plugins/my-app"},
				map[string]any{"id": "bad id", "title": "x", "url": "/a/my-app"},
				map[string]any{"id": "Upper", "title": "x", "url": "/a/my-app"},
				map[string]any{"id": "other", "title": "x", "url": "/a/my-app-two"},
				map[string]any{"id": "abs", "title": "x", "url": "https://evil.example/a/my-app"},
				map[string]any{"id": "dots", "title": "x", "url": "/a/my-app/../../admin"},
				map[string]any{"id": "pct", "title": "x", "url": "/a/my-app/%2e%2e/x"},
				map[string]any{"id": "back", "title": "x", "url": "/a/my-app\\x"},
				map[string]any{"id": "semi", "title": "x", "url": "/a/my-app;x"},
				map[string]any{"id": "ctl", "title": "x", "url": "/a/my-app/\nx"},
				map[string]any{"id": "nourl", "title": "x"},
				"not a page",
			},
		},
	}
	got := (&Schema{Spec: spec}).Placement("my-app")

	require.Equal(t, "ai", got["group"])
	require.Equal(t, "ai-sparkle", got["icon"])
	require.Equal(t, float64(7), got["weight"])
	require.Equal(t, false, got["form"])
	require.Equal(t, "annotation description", got["description"])
	require.Equal(t, long(maxTitle), got["title"], "the spec title wins and is truncated")
	require.NotContains(t, got, "evil")
	require.Equal(t, []any{"ok"}, got["keywords"], "long, non-string and null keywords are dropped")

	pages := got["pages"].([]any)
	require.Len(t, pages, 2)
	require.Equal(t, map[string]any{
		"id": "good", "title": long(maxTitle), "url": "/a/my-app/page?x=1#f", "icon": "cog", "weight": float64(1), "keywords": []any{"k"},
	}, pages[0])
	require.Equal(t, map[string]any{"id": "root", "title": "Root", "url": "/plugins/my-app"}, pages[1])

	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.Less(t, len(raw), 4000)

	t.Run("wrong types are dropped, not copied", func(t *testing.T) {
		got := (&Schema{Spec: map[string]any{"x-grafana-settings": map[string]any{
			"group": float64(1), "icon": []any{}, "weight": "heavy", "form": "yes", "pages": "all", "keywords": "k",
		}}}).Placement("my-app")
		require.Empty(t, got)
	})

	t.Run("sections, and the page fields that refer to them", func(t *testing.T) {
		var many []any
		for i := 0; i < 15; i++ {
			many = append(many, map[string]any{"id": "s" + strconv.Itoa(i), "title": "Section"})
		}
		sections := append([]any{
			map[string]any{"id": "rules", "title": long(150)},
			map[string]any{"id": "rules", "title": "Duplicate keeps the first"},
			map[string]any{"id": "Bad Id", "title": "x"},
			map[string]any{"id": "notitle"},
			map[string]any{"id": "typed", "title": float64(1)},
			"not a section",
		}, many...)
		got := (&Schema{Spec: map[string]any{"x-grafana-settings": map[string]any{
			"sections": sections,
			"pages": []any{
				map[string]any{"id": "a", "url": "/a/my-app", "section": "rules", "requires": "rules.user:read", "env": "cloud"},
				map[string]any{"id": "b", "url": "/a/my-app", "section": "unknown", "requires": "has space", "env": "both"},
				map[string]any{"id": "c", "url": "/a/my-app", "section": "s8", "requires": strings.Repeat("a", 101), "env": "onprem"},
				map[string]any{"id": "d", "url": "/a/my-app", "section": "s9", "requires": float64(1), "env": float64(1)},
			},
		}}}).Placement("my-app")

		gotSections := got["sections"].([]any)
		require.Len(t, gotSections, maxSections)
		require.Equal(t, map[string]any{"id": "rules", "title": long(maxSectionName)}, gotSections[0])
		require.Equal(t, map[string]any{"id": "s0", "title": "Section"}, gotSections[1])

		pages := got["pages"].([]any)
		require.Equal(t, map[string]any{"id": "a", "url": "/a/my-app", "section": "rules", "requires": "rules.user:read", "env": "cloud"}, pages[0])
		require.Equal(t, map[string]any{"id": "b", "url": "/a/my-app"}, pages[1], "an unknown section, a bad action and a bad env are dropped")
		require.Equal(t, map[string]any{"id": "c", "url": "/a/my-app", "section": "s8", "env": "onprem"}, pages[2])
		require.Equal(t, map[string]any{"id": "d", "url": "/a/my-app"}, pages[3], "a section cut by the cap is not a section")
	})

	t.Run("requires is an action or a short list of actions", func(t *testing.T) {
		requires := func(v any) any {
			got := (&Schema{Spec: map[string]any{"x-grafana-settings": map[string]any{
				"pages": []any{map[string]any{"id": "a", "url": "/a/my-app", "requires": v}},
			}}}).Placement("my-app")
			return got["pages"].([]any)[0].(map[string]any)["requires"]
		}
		require.Equal(t, "a.b:read", requires("a.b:read"))
		require.Equal(t, []any{"a.b:read", "c:write"}, requires([]any{"a.b:read", "c:write"}))
		require.Equal(t, []any{"a", "b", "c", "d", "e"}, requires([]any{"a", "b", "c", "d", "e"}))
		require.Nil(t, requires([]any{"a", "b", "c", "d", "e", "f"}), "more than 5")
		require.Nil(t, requires([]any{}), "empty list")
		require.Nil(t, requires([]any{"ok", "not ok"}), "one bad element drops the list")
		require.Nil(t, requires([]any{"ok", float64(1)}))
		require.Nil(t, requires(map[string]any{"a": "b"}))
		require.Nil(t, requires(float64(1)))
	})

	t.Run("paths are the page's own urls, at most 5", func(t *testing.T) {
		paths := func(v any) any {
			got := (&Schema{Spec: map[string]any{"x-grafana-settings": map[string]any{
				"pages": []any{map[string]any{"id": "a", "url": "/a/my-app", "paths": v}},
			}}}).Placement("my-app")
			return got["pages"].([]any)[0].(map[string]any)["paths"]
		}
		require.Equal(t, []any{"/a/my-app", "/a/my-app/x?y=1", "/plugins/my-app#f"}, paths([]any{
			"/a/my-app", "/a/my-app/x?y=1", "/plugins/my-app#f",
			"/a/other", "/a/my-app/../x", "/a/my-app/%2e", "/a/my-app;x", "/a/my-app\\x", "/a/my-app-two", "https://evil.example/a/my-app",
			"/a/my-app/\nx", strings.Repeat("/a/my-app/x", 60), float64(1), nil,
		}))
		require.Equal(t, []any{"/a/my-app/1", "/a/my-app/2", "/a/my-app/3", "/a/my-app/4", "/a/my-app/5"}, paths([]any{
			"/a/my-app/1", "/a/my-app/2", "/a/my-app/3", "/a/my-app/4", "/a/my-app/5", "/a/my-app/6",
		}))
		require.Nil(t, paths([]any{"/a/other"}), "nothing valid leaves no field")
		require.Nil(t, paths("/a/my-app"), "a string is not a list")
	})

	t.Run("at most 100 pages", func(t *testing.T) {
		var many []any
		for i := 0; i < 150; i++ {
			many = append(many, map[string]any{"id": "p" + strconv.Itoa(i), "url": "/a/my-app"})
		}
		got := (&Schema{Spec: map[string]any{"x-grafana-settings": map[string]any{"pages": many}}}).Placement("my-app")
		require.Len(t, got["pages"], maxPlacementPgs)
	})
}

func TestCache_RemembersUnusableContent(t *testing.T) {
	c := NewCache()
	fsys := fstest.MapFS{FileName: {Data: []byte(`{"settings":{"spec":{"type":"string"}}}`)}}

	_, first := c.Get("p", fsys)
	require.Error(t, first)
	require.False(t, IsRepeated(first), "the first failure is new")
	_, second := c.Get("p", fsys)
	require.EqualError(t, second, first.Error())
	require.True(t, IsRepeated(second))
	require.True(t, IsRepeated(fmt.Errorf("wrapped: %w", second)))

	fsys[FileName] = &fstest.MapFile{Data: []byte(`{"settings":{"spec":{"type":"object"}}}`)}
	s, err := c.Get("p", fsys)
	require.NoError(t, err, "fixing the file clears the failure")
	require.NotNil(t, s)

	fsys[FileName] = &fstest.MapFile{Data: []byte(`{`)}
	_, err = c.Get("p", fsys)
	require.False(t, IsRepeated(err), "different content is a new failure")
}

func TestCache_SymlinkGuardRunsEvenForRememberedFailures(t *testing.T) {
	outside := t.TempDir()
	bad := []byte(`{"settings":{"spec":{"type":"string"}}}`)
	require.NoError(t, os.WriteFile(filepath.Join(outside, "v0alpha1.json"), bad, 0o600))
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "schema"), 0o750))
	path := filepath.Join(dir, FileName)
	require.NoError(t, os.WriteFile(path, bad, 0o600))
	c := NewCache()
	_, err := c.Get("p", plugins.NewLocalFS(dir))
	require.Error(t, err)

	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Symlink(filepath.Join(outside, "v0alpha1.json"), path))
	_, err = c.Get("p", plugins.NewLocalFS(dir))
	require.ErrorContains(t, err, "not inside the plugin directory")
	require.False(t, IsRepeated(err))
}

func TestValidate_SecureValueConstraints(t *testing.T) {
	const canary = "LEAK-CANARY-1234"
	s, err := Parse([]byte(`{"settings":{"spec":{"type":"object","properties":{
		"signingKey":{"type":"string","writeOnly":true,"minLength":32,"maxLength":40,"format":"uri"},
		"code":{"type":"string","writeOnly":true,"pattern":"^[A-Z]+$"},
		"free":{"type":"string","writeOnly":true}}},
		"secureValues":[{"key":"signingKey"},{"key":"code"},{"key":"free"}]}}`))
	require.NoError(t, err)
	check := func(secure map[string]string) []Error { return s.Validate(nil, secure, nil) }

	require.ElementsMatch(t, []Error{{"secureJsonData.signingKey", "must be at least 32 characters"}}, check(map[string]string{"signingKey": "short"}))
	require.ElementsMatch(t, []Error{{"secureJsonData.signingKey", "must be at most 40 characters"}}, check(map[string]string{"signingKey": strings.Repeat("k", 41)}))
	require.Empty(t, check(map[string]string{"signingKey": strings.Repeat("k", 32)}), "format is not applied to a secret")
	require.ElementsMatch(t, []Error{{"secureJsonData.code", "must match the required pattern"}}, check(map[string]string{"code": canary}))
	require.Empty(t, check(map[string]string{"code": "ABC", "free": "x"}))
	require.Empty(t, check(map[string]string{"signingKey": "", "code": ""}), "an empty value deletes the secret and is not checked")
	require.Equal(t, []Error{{"secureJsonData.code", "is too long"}}, check(map[string]string{"code": strings.Repeat("A", maxPatternInput+1)}))

	for _, e := range check(map[string]string{"code": canary, "signingKey": canary}) {
		require.NotContains(t, e.Message, canary)
	}
}

func TestValidate_SchemaWithoutFormValidatesNothing(t *testing.T) {
	pagesOnly, err := Parse([]byte(`{"settings":{"spec":{"type":"object","x-grafana-settings":{"form":false,"pages":[]},"properties":{}},"secureValues":[]}}`))
	require.NoError(t, err)
	require.False(t, pagesOnly.HasForm())
	require.Empty(t, pagesOnly.Validate(map[string]any{"anything": 1}, map[string]string{"accessToken": "REPLACE_ME"}, nil))

	withForm, err := Parse([]byte(`{"settings":{"spec":{"type":"object","x-grafana-settings":{"form":true},"properties":{}},"secureValues":[]}}`))
	require.NoError(t, err)
	require.True(t, withForm.HasForm())
	require.Len(t, withForm.Validate(nil, map[string]string{"accessToken": "REPLACE_ME"}, nil), 1)

	plain, err := Parse([]byte(`{"settings":{"spec":{"type":"object"}}}`))
	require.NoError(t, err)
	require.True(t, plain.HasForm(), "form defaults to true")
}
