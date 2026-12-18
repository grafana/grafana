package v1

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1/store"
)

func TestValidateTemplateUID(t *testing.T) {
	testCases := []struct {
		name    string
		uid     string
		wantErr bool
	}{
		{name: "valid", uid: "my-template.1"},
		{name: "max length", uid: strings.Repeat("a", 40)},
		{name: "empty", uid: "", wantErr: true},
		{name: "blank", uid: "  ", wantErr: true},
		{name: "colon", uid: "a:b", wantErr: true},
		{name: "too long", uid: strings.Repeat("a", 41), wantErr: true},
		{name: "uppercase", uid: "Upper", wantErr: true},
		{name: "underscore", uid: "a_b", wantErr: true},
		{name: "base64 of a template name", uid: "Z3JhZmFuYXx0ZXN0", wantErr: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateTemplateUID(tc.uid)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestTemplateUID(t *testing.T) {
	names := []string{"template", "Template With Spaces", "ünïcödé 工作时间 🕒", strings.Repeat("a very long template name ", 50)}

	seen := map[ResourceUID]string{}
	for _, kind := range []TemplateKind{TemplateKindGrafana, TemplateKindMimir} {
		for _, name := range names {
			uid := TemplateUID(kind, name)
			assert.Equal(t, uid, TemplateUID(kind, name), "must be deterministic")
			assert.NoError(t, ValidateTemplateUID(string(uid)), name)
			assert.Len(t, uid, 25)
			assert.NotEqual(t, ResourceUID(models.NameToUid(string(kind)+"|"+name)), uid, "must not be the UID that used to be derived")
			other, dup := seen[uid]
			assert.Falsef(t, dup, "%q and %q share a UID", string(kind)+name, other)
			seen[uid] = string(kind) + name
		}
	}
}

func TestResolveTemplateUID(t *testing.T) {
	t.Run("keeps a stored UID that is valid", func(t *testing.T) {
		assert.Equal(t, ResourceUID("stored-uid"), ResolveTemplateUID("stored-uid", TemplateKindGrafana, "name"))
	})

	t.Run("derives the UID when none is stored", func(t *testing.T) {
		assert.Equal(t, TemplateUID(TemplateKindGrafana, "name"), ResolveTemplateUID("", TemplateKindGrafana, "name"))
	})

	t.Run("derives the UID when the stored one is not valid", func(t *testing.T) {
		for description, stored := range map[string]string{
			"derived from the title, mixed case": models.NameToUid("grafana|name"),
			"derived from a long title":          models.NameToUid("grafana|" + strings.Repeat("name", 20)),
			"colon":                              "a:b",
			"underscore":                         "a_b",
			"too long":                           strings.Repeat("a", 41),
		} {
			assert.Equal(t, TemplateUID(TemplateKindGrafana, "name"), ResolveTemplateUID(stored, TemplateKindGrafana, "name"), description)
		}
	})
}

func TestManagedTemplatesToTemplates(t *testing.T) {
	managed := func(name string) store.PostableApiTemplateDB {
		return store.PostableApiTemplateDB{Name: name, Content: `{{ define "` + name + `" }}x{{ end }}`, Kind: string(TemplateKindGrafana)}
	}
	oldUID := models.NameToUid("grafana|a")

	t.Run("replaces a key that is not a valid UID", func(t *testing.T) {
		got := ManagedTemplatesToTemplates(map[string]store.PostableApiTemplateDB{oldUID: managed("a"), "valid-uid": managed("b")})

		require.Len(t, got, 2)
		expected := TemplateUID(TemplateKindGrafana, "a")
		require.Contains(t, got, expected)
		assert.Equal(t, expected, got[expected].UID)
		assert.Equal(t, "a", got[expected].Title)
		require.Contains(t, got, ResourceUID("valid-uid"))
		assert.Equal(t, ResourceUID("valid-uid"), got["valid-uid"].UID)
	})

	t.Run("writes the replacement as the key", func(t *testing.T) {
		stored := ManagedTemplatesToTemplates(map[string]store.PostableApiTemplateDB{oldUID: managed("a")})

		written := TemplatesToManagedTemplates(stored)

		require.Len(t, written, 1)
		assert.Contains(t, written, string(TemplateUID(TemplateKindGrafana, "a")))
		assert.Equal(t, ManagedTemplatesToTemplates(written), stored, "it is the same when it is read again")
	})

	t.Run("nil stays nil", func(t *testing.T) {
		assert.Nil(t, ManagedTemplatesToTemplates(nil))
	})
}

func TestTemplateGroup_ValidateExternalURLJoin(t *testing.T) {
	tests := []struct {
		name    string
		content string
		kind    TemplateKind
		flagged bool
	}{
		{name: "dot field", content: `{{ .ExternalURL }}/alerting/list`, flagged: true},
		{name: "dot field without spaces", content: `{{.ExternalURL}}/alerting/list`, flagged: true},
		{name: "root variable", content: `{{ $.ExternalURL }}/d/abc`, flagged: true},
		{name: "trim marker before the path", content: `{{ .ExternalURL -}} /d/abc`, flagged: true},
		{name: "inside a define", content: `{{ define "link" }}{{ .ExternalURL }}/alerting/list{{ end }}`, flagged: true},
		{name: "define named like the parse root", content: `{{ define "t" }}x{{ end }}{{ .ExternalURL }}/alerting/list`, flagged: true},
		{name: "inside an if", content: `{{ if .Alerts }}{{ .ExternalURL }}/alerting/list{{ end }}`, flagged: true},
		{name: "root variable inside a range", content: `{{ range .Alerts }}{{ $.ExternalURL }}/d/abc{{ end }}`, flagged: true},
		{name: "dot field in the else of a range", content: `{{ range .Alerts }}x{{ else }}{{ .ExternalURL }}/a{{ end }}`, flagged: true},
		{name: "path without a leading slash", content: `{{ .ExternalURL }}alerting/list`},
		{name: "no path", content: `{{ .ExternalURL }}`},
		{name: "space before the slash, not trimmed without the - marker", content: `{{ .ExternalURL }} /alerting/list`},
		{name: "dot field inside a range is not the root", content: `{{ range .Alerts }}{{ .ExternalURL }}/d/abc{{ end }}`},
		{name: "dot field inside a with on the root data", content: `{{ with . }}{{ .ExternalURL }}/x{{ end }}`, flagged: true},
		{name: "dot field inside a with on the root variable", content: `{{ with $ }}{{ .ExternalURL }}/x{{ end }}`, flagged: true},
		{name: "dot field inside a with declaring a variable on the root data", content: `{{ with $x := . }}{{ .ExternalURL }}/x{{ end }}`, flagged: true},
		{name: "dot field inside a with declaring a variable on the root variable", content: `{{ with $x := $ }}{{ .ExternalURL }}/x{{ end }}`, flagged: true},
		{name: "dot field inside a with declaring a variable on common labels", content: `{{ with $x := .CommonLabels }}{{ .ExternalURL }}/x{{ end }}`},
		{name: "dot field inside a with is not the root", content: `{{ with .CommonLabels }}{{ .ExternalURL }}/x{{ end }}`},
		{name: "common label (shared by all alerts in the group)", content: `{{ .CommonLabels.ExternalURL }}/path`},
		{name: "common label without spaces", content: `{{.CommonLabels.ExternalURL}}/path`},
		{name: "group label (the labels the alerts are grouped by)", content: `{{ .GroupLabels.ExternalURL }}/path`},
		{name: "annotation", content: `{{ .Annotations.ExternalURL }}/path`},
		{name: "variable label", content: `{{ $labels.ExternalURL }}/path`},
		{name: "label by index", content: `{{ index .CommonLabels "ExternalURL" }}/path`},
		{name: "define called with the root data", content: `{{ define "base" }}{{ .ExternalURL }}/x{{ end }}{{ template "base" . }}`, flagged: true},
		{name: "define called with the root variable", content: `{{ define "base" }}{{ .ExternalURL }}/x{{ end }}{{ template "base" $ }}`, flagged: true},
		{name: "root variable in a define called with the root data", content: `{{ define "base" }}{{ $.ExternalURL }}/x{{ end }}{{ template "base" . }}`, flagged: true},
		{name: "define reached from a root define", content: `{{ define "a" }}{{ template "b" . }}{{ end }}{{ define "b" }}{{ .ExternalURL }}/x{{ end }}{{ template "a" . }}`, flagged: true},
		{name: "define called twice with the root data", content: `{{ define "base" }}{{ .ExternalURL }}/x{{ end }}{{ template "base" . }}{{ template "base" . }}`, flagged: true},
		{name: "define called with the root data inside a with on the root data", content: `{{ define "base" }}{{ .ExternalURL }}/x{{ end }}{{ with . }}{{ template "base" . }}{{ end }}`, flagged: true},
		{name: "define called with common labels", content: `{{ define "base" }}{{ .ExternalURL }}/x{{ end }}{{ template "base" .CommonLabels }}`},
		{name: "root variable in a define called with common labels", content: `{{ define "base" }}{{ $.ExternalURL }}/x{{ end }}{{ template "base" .CommonLabels }}`},
		{name: "define reached from a define called with common labels", content: `{{ define "a" }}{{ template "b" . }}{{ end }}{{ define "b" }}{{ .ExternalURL }}/x{{ end }}{{ template "a" .CommonLabels }}`},
		{name: "define called with the dollar of a define called with common labels", content: `{{ define "a" }}{{ template "b" $ }}{{ end }}{{ define "b" }}{{ .ExternalURL }}/x{{ end }}{{ template "a" .CommonLabels }}`},
		{name: "define called with the dot of a range", content: `{{ define "base" }}{{ .ExternalURL }}/x{{ end }}{{ range .Alerts }}{{ template "base" . }}{{ end }}`},
		{name: "define called with an alert", content: `{{ define "base" }}{{ .ExternalURL }}/x{{ end }}{{ template "base" (index .Alerts 0) }}`},
		{name: "define called without data", content: `{{ define "base" }}{{ .ExternalURL }}/x{{ end }}{{ template "base" }}`},
		{name: "define called with the root data and with labels", content: `{{ define "base" }}{{ .ExternalURL }}/x{{ end }}{{ template "base" . }}{{ template "base" .CommonLabels }}`},
		{name: "block with common labels", content: `{{ block "base" .CommonLabels }}{{ .ExternalURL }}/x{{ end }}`},
		{name: "slash unrelated to the URL", content: `{{ .Alerts.Firing | len }}/3`},
		{name: "mimir templates are not checked", content: `{{ .ExternalURL }}/alerting/list`, kind: TemplateKindMimir},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			kind := tc.kind
			if kind == "" {
				kind = TemplateKindGrafana
			}
			tmpl := TemplateGroup{Title: "link", Content: tc.content, Kind: kind}

			err := tmpl.ValidateExternalURLJoin()

			if tc.flagged {
				require.ErrorContains(t, err, "double slash")
			} else {
				require.NoError(t, err)
			}
		})
	}

	t.Run("a template that does not parse is left to the other validations", func(t *testing.T) {
		tmpl := TemplateGroup{Title: "link", Content: `{{ .ExternalURL }}/x{{`, Kind: TemplateKindGrafana}
		require.NoError(t, tmpl.ValidateExternalURLJoin())
	})
}
