package settingsschema

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/plugins"
)

func loadFixture(t *testing.T, name string) *pluginschema.Settings {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	s, err := Parse(raw)
	require.NoError(t, err)
	require.NotNil(t, s)
	return s
}

func validatorFor(t *testing.T, s *pluginschema.Settings) *Validator {
	t.Helper()
	v, err := NewValidator(s)
	require.NoError(t, err)
	require.NotNil(t, v)
	return v
}

func parseValidator(t *testing.T, raw string) *Validator {
	t.Helper()
	s, err := Parse([]byte(raw))
	require.NoError(t, err)
	return validatorFor(t, s)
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
	v := validatorFor(t, loadFixture(t, "validation.json"))
	tokenSet := SecretState{Set: map[string]bool{"token": true}}

	tests := []struct {
		name   string
		json   map[string]any
		secure SecretState
		want   []Error
	}{
		{name: "valid with secret set", json: valid(), secure: tokenSet},
		{name: "valid with secret sent", json: valid(), secure: SecretState{Sent: map[string]string{"token": "REPLACE_ME"}, Set: map[string]bool{"token": true}}},
		{name: "unknown keys are allowed", json: with(valid(), "somethingElse", 42), secure: tokenSet},
		{name: "null and empty optional values are unset", json: with(valid(), "timeout", nil, "owner", "", "code", ""), secure: tokenSet},
		{name: "json numbers decoded as float64", json: with(valid(), "timeout", float64(30), "ratio", 0.5), secure: tokenSet},
		{name: "integers decoded as int64", json: with(valid(), "timeout", int64(30)), secure: tokenSet},
		{name: "wrong type string", json: with(valid(), "enabled", "yes"), secure: tokenSet,
			want: []Error{{"jsonData.enabled", "must be true or false"}}},
		{name: "wrong type integer", json: with(valid(), "timeout", 1.5), secure: tokenSet,
			want: []Error{{"jsonData.timeout", "must be a whole number"}}},
		{name: "wrong type number", json: with(valid(), "ratio", "0.5"), secure: tokenSet,
			want: []Error{{"jsonData.ratio", "must be a number"}}},
		{name: "bad enum", json: with(valid(), "level", "trace"), secure: tokenSet,
			want: []Error{{"jsonData.level", "must be one of the allowed values"}}},
		{name: "bad oneOf const", json: with(valid(), "mode", "medium"), secure: tokenSet,
			want: []Error{{"jsonData.mode", "must be one of the allowed values"}}},
		{name: "good oneOf const", json: with(valid(), "mode", "slow"), secure: tokenSet},
		{name: "below minimum", json: with(valid(), "timeout", float64(0)), secure: tokenSet,
			want: []Error{{"jsonData.timeout", "must be at least 1"}}},
		{name: "above maximum", json: with(valid(), "timeout", float64(301)), secure: tokenSet,
			want: []Error{{"jsonData.timeout", "must be at most 300"}}},
		// kube-openapi stops at the first string rule a value fails.
		{name: "too short", json: with(valid(), "code", "AB"), secure: tokenSet,
			want: []Error{{"jsonData.code", "must be at least 3 characters"}}},
		{name: "too long", json: with(valid(), "code", "ABCD"), secure: tokenSet,
			want: []Error{{"jsonData.code", "must be at most 3 characters"}}},
		{name: "pattern", json: with(valid(), "code", "abc"), secure: tokenSet,
			want: []Error{{"jsonData.code", "must match the required pattern"}}},
		{name: "bad uri", json: with(valid(), "url", "not a uri"), secure: tokenSet,
			want: []Error{{"jsonData.url", "must be a valid URI"}}},
		{name: "bad email", json: with(valid(), "owner", "Someone <a@b.c>"), secure: tokenSet,
			want: []Error{{"jsonData.owner", "must be a valid email address"}}},
		{name: "bad duration", json: with(valid(), "interval", "soon"), secure: tokenSet,
			want: []Error{{"jsonData.interval", "must be a valid duration, for example 30s or 5m"}}},
		{name: "good duration", json: with(valid(), "interval", "5m"), secure: tokenSet},
		{name: "missing required", json: map[string]any{"mode": "fast"}, secure: tokenSet,
			want: []Error{{"jsonData.url", "is required"}}},
		{name: "empty required string", json: with(valid(), "url", ""), secure: tokenSet,
			want: []Error{{"jsonData.url", "is required"}}},
		{name: "nil jsonData", secure: tokenSet,
			want: []Error{{"jsonData.mode", "is required"}, {"jsonData.url", "is required"}}},
		{name: "map values must be strings", json: with(valid(), "headers", map[string]any{"X-A": "ok", "X-B": float64(1)}), secure: tokenSet,
			want: []Error{{"jsonData.headers.X-B", "must be a string"}}},
		{name: "array items and size", json: with(valid(), "tags", []any{"a", float64(2), "c"}), secure: tokenSet,
			want: []Error{{"jsonData.tags", "must have at most 2 items"}, {"jsonData.tags[1]", "must be a string"}}},
		{name: "nested rules", json: with(valid(), "nested", map[string]any{"host": "x"}), secure: tokenSet,
			want: []Error{{"jsonData.nested.host", "must be at least 2 characters"}}},
		{name: "nested required missing", json: with(valid(), "nested", map[string]any{}), secure: tokenSet,
			want: []Error{{"jsonData.nested.host", "is required"}}},
		{name: "secret sent as plain jsonData", json: with(valid(), "apiKey", "LEAK-CANARY-1234"), secure: tokenSet,
			want: []Error{{"jsonData.apiKey", "must be set as a secure value"}}},
		{name: "empty secret in jsonData is not a value", json: with(valid(), "apiKey", ""), secure: tokenSet},
		{name: "undeclared secret", json: valid(),
			secure: SecretState{Sent: map[string]string{"token": "REPLACE_ME", "sneaky": "REPLACE_ME"}, Set: map[string]bool{"token": true, "sneaky": true}},
			want:   []Error{{"secure.sneaky", "is not a secure value this plugin declares"}}},
		{name: "removing an undeclared secret is allowed", json: valid(),
			secure: SecretState{Sent: map[string]string{"gone": ""}, Set: map[string]bool{"token": true}}},
		{name: "referencing an undeclared secret is not", json: valid(),
			secure: SecretState{Sent: map[string]string{"gone": ""}, Set: map[string]bool{"token": true, "gone": true}},
			want:   []Error{{"secure.gone", "is not a secure value this plugin declares"}}},
		{name: "required secret not set", json: valid(),
			want: []Error{{"secure.token", "is required"}}},
		{name: "required secret removed", json: valid(), secure: SecretState{Sent: map[string]string{"token": ""}},
			want: []Error{{"secure.token", "is required"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, v.Validate(tc.json, tc.secure))
		})
	}
}

func TestValidate_DoesNotChangeInput(t *testing.T) {
	v := validatorFor(t, loadFixture(t, "validation.json"))
	in := with(valid(), "owner", "", "nested", map[string]any{"host": "xy", "gone": nil}, "apiKey", "x")
	v.Validate(in, SecretState{})
	require.Equal(t, with(valid(), "owner", "", "nested", map[string]any{"host": "xy", "gone": nil}, "apiKey", "x"), in)
}

func TestValidate_NeverEchoesValues(t *testing.T) {
	v := validatorFor(t, loadFixture(t, "validation.json"))
	const marker = "LEAK-CANARY-1234"
	got := v.Validate(
		map[string]any{
			"url": marker, "mode": marker, "level": marker, "code": marker, "owner": marker,
			"interval": marker, "timeout": marker, "headers": map[string]any{"k": 1, marker: marker},
			"nested": marker, "tags": []any{marker, marker, marker}, "apiKey": marker,
		},
		SecretState{Sent: map[string]string{"apiKey": marker, marker: marker}},
	)
	require.NotEmpty(t, got)
	for _, e := range got {
		require.NotContains(t, e.Message, marker, e.Path)
	}
}

func TestValidate_PocSample(t *testing.T) {
	v := validatorFor(t, loadFixture(t, "poc-settings.json"))
	require.Empty(t, v.Validate(
		map[string]any{"url": "https://example.com", "authMode": "apiKey", "timeoutSeconds": float64(30), "advancedRules": map[string]any{"a": 1}},
		SecretState{Sent: map[string]string{"apiKey": "REPLACE_ME"}, Set: map[string]bool{"apiKey": true}},
	))
	require.Equal(t,
		[]Error{
			{"jsonData.authMode", "must be one of the allowed values"},
			{"jsonData.enableTelemetry", "must be true or false"},
			{"jsonData.timeoutSeconds", "must be at most 300"},
			{"jsonData.url", "must be a valid URI"},
		},
		v.Validate(map[string]any{"url": "nope", "authMode": "oauth", "timeoutSeconds": float64(999), "enableTelemetry": "x"}, SecretState{}),
	)
}

func TestValidate_Formats(t *testing.T) {
	v := parseValidator(t, `{"settings":{"spec":{"type":"object","properties":{
		"u":{"type":"string","format":"uri"},
		"e":{"type":"string","format":"email"},
		"d":{"type":"string","format":"duration"},
		"x":{"type":"string","format":"made-up"},
		"h":{"type":"string","format":"hostname"},
		"t":{"type":"string","format":"date-time"}}}}}`)
	bad := func(field, value string) bool {
		return len(v.Validate(map[string]any{field: value}, SecretState{})) > 0
	}
	for _, s := range []string{"https://example.com", "HTTP://host:8080/p?q=1", "grpc://h", "postgres://u@h/db"} {
		require.False(t, bad("u", s), s)
	}
	for _, s := range []string{"example.com", "mailto:a@b.c", "https://", "https:///x", "https://a b", "//host", "1http://x"} {
		require.True(t, bad("u", s), s)
	}
	for _, s := range []string{"a@b.co", "a.b+c@sub.example.org"} {
		require.False(t, bad("e", s), s)
	}
	for _, s := range []string{"a@b", "a b@c.d", "Name <a@b.c>", "@b.c"} {
		require.True(t, bad("e", s), s)
	}
	for _, s := range []string{"30s", "1h30m", "1.5h", "250ms", "2d", "1w", "10µs"} {
		require.False(t, bad("d", s), s)
	}
	for _, s := range []string{"30", "s", "1 h", "-5s", "1h-", "5min"} {
		require.True(t, bad("d", s), s)
	}
	require.False(t, bad("x", "anything"), "an unknown format is not checked")
	require.False(t, bad("h", "not a hostname!"), "kube-openapi's own formats are not checked")
	require.False(t, bad("t", "yesterday"))
}

func TestValidate_HostileSchemas(t *testing.T) {
	withPattern := func(pattern string) *Validator {
		return parseValidator(t, `{"settings":{"spec":{"type":"object","properties":{"p":{"type":"string","pattern":`+pattern+`}}}}}`)
	}
	check := func(v *Validator, s string) []Error { return v.Validate(map[string]any{"p": s}, SecretState{}) }

	t.Run("a pattern is applied", func(t *testing.T) {
		v := withPattern(`"^a+$"`)
		require.Empty(t, check(v, "aaa"))
		require.Equal(t, []Error{{"jsonData.p", "must match the required pattern"}}, check(v, "b"))
	})

	t.Run("a pattern longer than the cap is not applied", func(t *testing.T) {
		require.Empty(t, check(withPattern(`"`+strings.Repeat("a", maxPatternLength+1)+`"`), "b"))
	})

	t.Run("a pattern Go cannot compile is not applied", func(t *testing.T) {
		require.Empty(t, check(withPattern(`"(?<=x)y"`), "z"))
	})

	t.Run("a value too long for a pattern is refused without matching", func(t *testing.T) {
		v := withPattern(`"^a+$"`)
		require.Equal(t, []Error{{"jsonData.p", "is too long"}}, check(v, strings.Repeat("a", maxPatternInput+1)))
		require.Empty(t, check(v, strings.Repeat("a", maxPatternInput)))
	})

	t.Run("a required value too long for its pattern is only too long", func(t *testing.T) {
		v := parseValidator(t, `{"settings":{"spec":{"type":"object","required":["p"],"properties":{"p":{"type":"string","pattern":"^a+$"}}}}}`)
		require.Equal(t, []Error{{"jsonData.p", "is too long"}}, check(v, strings.Repeat("a", maxPatternInput+1)))
	})

	t.Run("long values are fine without a pattern", func(t *testing.T) {
		v := parseValidator(t, `{"settings":{"spec":{"type":"object","properties":{"p":{"type":"string"}}}}}`)
		require.Empty(t, check(v, strings.Repeat("a", maxPatternInput+1)))
	})

	t.Run("a ref is not followed", func(t *testing.T) {
		v := parseValidator(t, `{"settings":{"spec":{"type":"object","properties":{"p":{"$ref":"#/definitions/x"}}}}}`)
		require.Empty(t, check(v, "anything"))
	})

	t.Run("additionalProperties false refuses unknown keys", func(t *testing.T) {
		v := parseValidator(t, `{"settings":{"spec":{"type":"object","additionalProperties":false,"properties":{"p":{"type":"string"}}}}}`)
		require.Equal(t, []Error{{"jsonData.q", "is not allowed"}}, v.Validate(map[string]any{"p": "x", "q": "LEAK"}, SecretState{}))
	})

	t.Run("oneOf, anyOf and not with a ref are left out", func(t *testing.T) {
		v := parseValidator(t, `{"settings":{"spec":{"type":"object","properties":{
			"one":{"oneOf":[{"type":"string"},{"$ref":"#/definitions/x"}]},
			"any":{"anyOf":[{"type":"integer"},{"properties":{"a":{"$ref":"#/definitions/x"}}}]},
			"not":{"not":{"$ref":"#/definitions/x"}},
			"all":{"allOf":[{"type":"string"},{"$ref":"#/definitions/x"}]}}}}}`)
		require.Empty(t, v.Validate(map[string]any{"one": "s", "any": "s", "not": "s", "all": "s"}, SecretState{}))
		require.Equal(t, []Error{{"jsonData.all", "must be a string"}}, v.Validate(map[string]any{"all": float64(1)}, SecretState{}), "allOf keeps its other branches")
	})

	t.Run("oneOf without a ref still applies", func(t *testing.T) {
		v := parseValidator(t, `{"settings":{"spec":{"type":"object","properties":{"one":{"oneOf":[{"type":"string"},{"type":"integer"}]}}}}}`)
		require.Empty(t, v.Validate(map[string]any{"one": "s"}, SecretState{}))
		require.NotEmpty(t, v.Validate(map[string]any{"one": true}, SecretState{}))
	})

	t.Run("list items and pattern properties too long for their pattern are refused without matching", func(t *testing.T) {
		v := parseValidator(t, `{"settings":{"spec":{"type":"object","properties":{
			"tags":{"type":"array","items":{"type":"string","pattern":"^a+$","minLength":1}},
			"labels":{"type":"object","patternProperties":{"^l-":{"type":"string","pattern":"^a+$"}}}}}}}`)
		long := strings.Repeat("a", maxPatternInput+1)
		require.Equal(t, []Error{{"jsonData.labels.l-x", "is too long"}, {"jsonData.tags[1]", "is too long"}},
			v.Validate(map[string]any{"tags": []any{"a", long}, "labels": map[string]any{"l-x": long, "other": long}}, SecretState{}))
		require.Equal(t, []Error{{"jsonData.labels.l-x", "must match the required pattern"}, {"jsonData.tags[0]", "must match the required pattern"}},
			v.Validate(map[string]any{"tags": []any{"b"}, "labels": map[string]any{"l-x": "b"}}, SecretState{}))
	})
}

func TestValidate_SecureValueConstraints(t *testing.T) {
	const canary = "LEAK-CANARY-1234"
	v := parseValidator(t, `{"settings":{"spec":{"type":"object","properties":{
		"signingKey":{"type":"string","writeOnly":true,"minLength":32,"maxLength":40,"format":"uri"},
		"code":{"type":"string","writeOnly":true,"pattern":"^[A-Z]+$"},
		"free":{"type":"string","writeOnly":true}}},
		"secureValues":[{"key":"signingKey"},{"key":"code"},{"key":"free"}]}}`)
	check := func(sent map[string]string) []Error { return v.Validate(nil, SecretState{Sent: sent}) }

	require.Equal(t, []Error{{"secure.signingKey", "must be at least 32 characters"}}, check(map[string]string{"signingKey": "short"}))
	require.Equal(t, []Error{{"secure.signingKey", "must be at most 40 characters"}}, check(map[string]string{"signingKey": strings.Repeat("k", 41)}))
	require.Empty(t, check(map[string]string{"signingKey": strings.Repeat("k", 32)}), "format is not applied to a secret")
	require.Equal(t, []Error{{"secure.code", "must match the required pattern"}}, check(map[string]string{"code": canary}))
	require.Empty(t, check(map[string]string{"code": "ABC", "free": "x"}))
	require.Empty(t, check(map[string]string{"signingKey": "", "code": ""}), "a kept or removed secret is not checked")
	require.Equal(t, []Error{{"secure.code", "is too long"}}, check(map[string]string{"code": strings.Repeat("A", maxPatternInput+1)}))
	for _, e := range check(map[string]string{"code": canary, "signingKey": canary}) {
		require.NotContains(t, e.Message, canary)
	}
}

func TestValidate_SecretsOnlySchema(t *testing.T) {
	v := validatorFor(t, &pluginschema.Settings{SecureValues: []pluginschema.SecureValueInfo{{Key: "token", Required: true}}})
	require.Equal(t, []Error{{"secure.token", "is required"}}, v.Validate(map[string]any{"anything": 1}, SecretState{}))
	require.Empty(t, v.Validate(nil, SecretState{Set: map[string]bool{"token": true}}))
}

func TestNewValidator_Nothing(t *testing.T) {
	v, err := NewValidator(nil)
	require.NoError(t, err)
	require.Nil(t, v)
	require.Empty(t, v.Validate(map[string]any{"x": 1}, SecretState{Sent: map[string]string{"y": "z"}}))
	require.Nil(t, v.Settings())
}

func TestManagedPolicy(t *testing.T) {
	s := loadFixture(t, "poc-settings.json")
	require.Equal(t, ManagedCloudOptional, ManagedPolicy(s, "region"))
	require.Equal(t, ManagedCloud, ManagedPolicy(s, "enableTelemetry"))
	require.Equal(t, ManagedCloud, ManagedPolicy(s, "url"), "unannotated keys are locked")
	require.Equal(t, ManagedCloud, ManagedPolicy(s, "undeclared"))
	require.Equal(t, ManagedCloud, ManagedPolicy(nil, "region"))
}

func TestManagedKeys(t *testing.T) {
	require.Equal(t, `["a","b"]`, FormatManagedKeys([]string{"b", "a", "b"}))
	require.Equal(t, `[]`, FormatManagedKeys(nil))
	require.Equal(t, []string{"a", "b"}, ParseManagedKeys(`["b","a"]`))
	require.Nil(t, ParseManagedKeys(""))
	require.Nil(t, ParseManagedKeys("{"))
}

// load reads a plugin's schema as the cache does.
func load(fsys fs.FS) (*pluginschema.Settings, error) {
	s, _, err := NewCache().Get("p", fsys)
	return s, err
}

func TestCheck(t *testing.T) {
	decode := func(t *testing.T, raw string) *pluginschema.Settings {
		t.Helper()
		ps := &pluginschema.PluginSchema{}
		require.NoError(t, pluginschema.Load([]byte(raw), ps))
		return ps.SettingsSchema
	}
	require.NoError(t, Check(nil))
	require.NoError(t, Check(loadFixture(t, "poc-settings.json")))
	for name, raw := range map[string]string{
		"spec not an object":                        `{"settings":{"spec":{"type":"string"}}}`,
		"duplicate secure":                          `{"settings":{"spec":{"type":"object"},"secureValues":[{"key":"a"},{"key":"a"}]}}`,
		"secrets without spec":                      `{"settings":{"secureValues":[{"key":"a"}]}}`,
		"secure value without a writeOnly property": `{"settings":{"spec":{"type":"object","properties":{"a":{"type":"string"}}},"secureValues":[{"key":"a"}]}}`,
		"writeOnly property without a secure value": `{"settings":{"spec":{"type":"object","properties":{"a":{"type":"string","writeOnly":true}}}}}`,
	} {
		require.Error(t, Check(decode(t, raw)), name)
	}
	var b strings.Builder
	b.WriteString(`{"settings":{"spec":{"type":"object","properties":{`)
	for i := range maxProperties + 1 {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`"p` + strconv.Itoa(i) + `":{"type":"string"}`)
	}
	b.WriteString(`}}}}`)
	require.ErrorContains(t, Check(decode(t, b.String())), "properties")
}

func TestLoadAndParse(t *testing.T) {
	good, err := os.ReadFile(filepath.Join("testdata", "poc-settings.json"))
	require.NoError(t, err)

	t.Run("keeps x-grafana annotations untouched", func(t *testing.T) {
		s, err := load(fstest.MapFS{FileName: {Data: good}})
		require.NoError(t, err)
		url := s.Spec.Properties["url"]
		require.Equal(t, "connection", url.Extensions["x-grafana-section"])
		require.Equal(t, map[string]any{"layers": []any{"stack"}}, s.Spec.Properties["authMode"].Extensions["x-grafana-scope"])
		require.Contains(t, s.Spec.Extensions, "x-grafana-sections")
		require.Equal(t, []pluginschema.SecureValueInfo{{Key: "apiKey", Description: "API key used when authMode is apiKey"}}, s.SecureValues)
	})

	t.Run("no schema file", func(t *testing.T) {
		s, err := load(fstest.MapFS{})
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
		"other api version":   `{"targetApiVersion":"v1","settings":{"spec":{"type":"object"}}}`,
		"secure value without a writeOnly property": `{"settings":{"spec":{"type":"object","properties":{"a":{"type":"string"}}},"secureValues":[{"key":"a"}]}}`,
		"secure value without any property":         `{"settings":{"spec":{"type":"object"},"secureValues":[{"key":"a"}]}}`,
		"writeOnly property without a secure value": `{"settings":{"spec":{"type":"object","properties":{"a":{"type":"string","writeOnly":true}}}}}`,
	} {
		t.Run("malformed: "+name, func(t *testing.T) {
			_, err := load(fstest.MapFS{FileName: {Data: []byte(raw)}})
			require.Error(t, err)
		})
	}

	t.Run("too large", func(t *testing.T) {
		raw := `{"settings":{"spec":{"type":"object","description":"` + strings.Repeat("a", maxFileSize) + `"}}}`
		_, err := load(fstest.MapFS{FileName: {Data: []byte(raw)}})
		require.ErrorContains(t, err, "larger than")
	})
}

func TestCache(t *testing.T) {
	// Same length on purpose: size and modification time cannot tell them apart.
	v1 := `{"settings":{"spec":{"type":"object","title":"One"}}}`
	v2 := `{"settings":{"spec":{"type":"object","title":"Two"}}}`
	require.Len(t, v2, len(v1))
	c := NewCache()
	fsys := fstest.MapFS{FileName: {Data: []byte(v1)}}

	a, av, err := c.Get("p", fsys)
	require.NoError(t, err)
	b, bv, err := c.Get("p", fsys)
	require.NoError(t, err)
	require.Same(t, a, b, "served from memory while nothing changed")
	require.Same(t, av, bv)
	require.Same(t, a, av.Settings())

	fsys[FileName] = &fstest.MapFile{Data: []byte(v2)}
	changed, _, err := c.Get("p", fsys)
	require.NoError(t, err)
	require.Equal(t, "Two", changed.Spec.Title, "an edit of the same size is read again")

	other, _, err := c.Get("q", fsys)
	require.NoError(t, err)
	require.NotSame(t, changed, other, "entries are per plugin")

	fsys[FileName] = &fstest.MapFile{Data: []byte(`{`)}
	_, _, err = c.Get("p", fsys)
	require.Error(t, err)
	none, nv, err := c.Get("r", fstest.MapFS{})
	require.NoError(t, err)
	require.Nil(t, none)
	require.Nil(t, nv)
}

func TestCache_Concurrent(t *testing.T) {
	c := NewCache()
	mk := func(title string) fstest.MapFS {
		return fstest.MapFS{FileName: {Data: []byte(`{"settings":{"spec":{"type":"object","title":"` + title + `","properties":{"x":{"type":"integer"}}}}}`)}}
	}
	files := []fstest.MapFS{mk("A"), mk("B")}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range 200 {
				want := []string{"A", "B"}[(i+n)%2]
				s, v, err := c.Get("p", files[(i+n)%2])
				if err != nil || s.Spec.Title != want {
					t.Errorf("got %v, %v; want %s", s, err, want)
					return
				}
				if errs := v.Validate(map[string]any{"x": "no"}, SecretState{}); len(errs) != 1 {
					t.Errorf("got %v", errs)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestCache_RemembersUnusableContent(t *testing.T) {
	c := NewCache()
	fsys := fstest.MapFS{FileName: {Data: []byte(`{"settings":{"spec":{"type":"string"}}}`)}}

	_, _, first := c.Get("p", fsys)
	require.Error(t, first)
	require.False(t, IsRepeated(first), "the first failure is new")
	_, _, second := c.Get("p", fsys)
	require.EqualError(t, second, first.Error())
	require.True(t, IsRepeated(second))
	require.True(t, IsRepeated(fmt.Errorf("wrapped: %w", second)))

	fsys[FileName] = &fstest.MapFile{Data: []byte(`{"settings":{"spec":{"type":"object"}}}`)}
	s, _, err := c.Get("p", fsys)
	require.NoError(t, err, "fixing the file clears the failure")
	require.NotNil(t, s)

	fsys[FileName] = &fstest.MapFile{Data: []byte(`{`)}
	_, _, err = c.Get("p", fsys)
	require.False(t, IsRepeated(err), "different content is a new failure")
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
	load := func(dir string) (*pluginschema.Settings, error) {
		s, _, err := NewCache().Get("p", plugins.NewLocalFS(dir))
		return s, err
	}

	t.Run("regular file", func(t *testing.T) {
		dir := newPlugin(t)
		require.NoError(t, os.WriteFile(filepath.Join(dir, FileName), good, 0o600))
		s, err := load(dir)
		require.NoError(t, err)
		require.Equal(t, "inside", s.Spec.Title)
	})

	t.Run("file symlinked outside", func(t *testing.T) {
		dir := newPlugin(t)
		require.NoError(t, os.Symlink(secretFile, filepath.Join(dir, FileName)))
		s, err := load(dir)
		require.ErrorContains(t, err, "not inside the plugin directory")
		require.Nil(t, s)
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
		require.Equal(t, "inside", s.Spec.Title)
	})

	t.Run("a cached schema is not served once the file becomes a symlink out", func(t *testing.T) {
		dir := newPlugin(t)
		path := filepath.Join(dir, FileName)
		require.NoError(t, os.WriteFile(path, good, 0o600))
		c := NewCache()
		_, _, err := c.Get("p", plugins.NewLocalFS(dir))
		require.NoError(t, err)
		require.NoError(t, os.Remove(path))
		require.NoError(t, os.Symlink(filepath.Join(outside, "v0alpha1.json"), path))
		_, _, err = c.Get("p", plugins.NewLocalFS(dir))
		require.Error(t, err)
		require.False(t, IsRepeated(err))
	})
}

func TestParse_Limits(t *testing.T) {
	nested := func(depth int) string {
		node := `{"type":"string"}`
		for range depth {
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
		for i := range n {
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

	deep := strings.Repeat(`[`, maxJSONDepth+5) + strings.Repeat(`]`, maxJSONDepth+5)
	_, err = Parse(wrap(`{"type":"object","x-grafana-junk":` + deep + `}`))
	require.ErrorContains(t, err, "nested")
}
