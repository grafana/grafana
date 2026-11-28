package app

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
	"github.com/grafana/grafana/apps/plugins/pkg/app/meta"
	"github.com/grafana/grafana/apps/plugins/pkg/app/settingsschema"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

const testSchemaJSON = `{
	"spec": {
		"type": "object",
		"properties": {"model": {"type": "string", "x-grafana-managed": "cloud-optional"}}
	},
	"secureValues": [{"key": "apiKey", "description": "API key", "required": true}, {"key": "orgId"}]
}`

func testSchema(t *testing.T) *pluginschema.Settings {
	t.Helper()
	var s pluginschema.Settings
	require.NoError(t, json.Unmarshal([]byte(testSchemaJSON), &s))
	return &s
}

type metaByID map[string]pluginsv0alpha1.MetaSpec

func (f metaByID) Name() string { return "fake" }

func (f metaByID) GetMeta(_ context.Context, ref meta.PluginRef) (*meta.Result, error) {
	spec, ok := f[ref.ID]
	if !ok {
		return nil, meta.ErrMetaNotFound
	}
	return &meta.Result{Meta: spec}, nil
}

type fakeSchemaProvider struct {
	schemas map[string]*pluginschema.Settings
	errs    map[string]error

	mu   sync.Mutex
	refs []settingsschema.PluginRef
}

func (f *fakeSchemaProvider) Name() string { return "fake" }

func (f *fakeSchemaProvider) GetSettingsSchema(_ context.Context, ref settingsschema.PluginRef) (*pluginschema.Settings, error) {
	f.mu.Lock()
	f.refs = append(f.refs, ref)
	f.mu.Unlock()
	if err := f.errs[ref.ID]; err != nil {
		return nil, err
	}
	if s, ok := f.schemas[ref.ID]; ok {
		return s, nil
	}
	return nil, settingsschema.ErrNotFound
}

// fakeAccess allows a get of the named items only and records every check.
type fakeAccess struct {
	authlib.AccessLister
	allowed map[string]bool
	checks  []authlib.BatchCheckItem
}

func (f *fakeAccess) BatchCheck(_ context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	res := authlib.BatchCheckResponse{Results: map[string]authlib.BatchCheckResult{}}
	for _, c := range req.Checks {
		f.checks = append(f.checks, c)
		res.Results[c.CorrelationID] = authlib.BatchCheckResult{Allowed: c.Verb == "get" && f.allowed[c.Name]}
	}
	return res, nil
}

func appMeta(name, baseURL string) pluginsv0alpha1.MetaSpec {
	return pluginsv0alpha1.MetaSpec{
		PluginJson: pluginsv0alpha1.MetaJSONData{Id: name, Name: name, Type: pluginsv0alpha1.MetaJSONDataTypeApp},
		BaseURL:    baseURL,
	}
}

func installed(id, version string, parent string) pluginsv0alpha1.Plugin {
	p := pluginsv0alpha1.Plugin{
		ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: "default"},
		Spec:       pluginsv0alpha1.PluginSpec{Id: id, Version: version},
	}
	if parent != "" {
		p.Spec.ParentId = &parent
	}
	return p
}

type settingsSchemaFixture struct {
	storage *SettingsSchemaStorage
	schemas *fakeSchemaProvider
	access  *fakeAccess
}

func newSettingsSchemaFixture(t *testing.T) settingsSchemaFixture {
	t.Helper()
	alpha := pluginsv0alpha1.MetaJSONDataStateAlpha
	alphaMeta := appMeta("alpha-app", "public/plugins/alpha-app")
	alphaMeta.PluginJson.State = &alpha
	panelMeta := appMeta("test-panel", "public/plugins/test-panel")
	panelMeta.PluginJson.Type = pluginsv0alpha1.MetaJSONDataTypePanel

	metas := metaByID{
		"b-app":        appMeta("b-app", "https://cdn.example.com/b-app/1.0.0"),
		"a-app":        appMeta("a-app", "public/plugins/a-app"),
		"noschema-app": appMeta("noschema-app", "public/plugins/noschema-app"),
		"denied-app":   appMeta("denied-app", "public/plugins/denied-app"),
		"broken-app":   appMeta("broken-app", "public/plugins/broken-app"),
		"child-app":    appMeta("child-app", "public/plugins/a-app/child"),
		"alpha-app":    alphaMeta,
		"test-panel":   panelMeta,
	}
	s := testSchema(t)
	schemas := &fakeSchemaProvider{
		schemas: map[string]*pluginschema.Settings{
			"b-app": s, "a-app": s, "denied-app": s, "child-app": s, "alpha-app": s, "test-panel": s,
		},
		errs: map[string]error{"broken-app": errors.New("settings.spec must be an object")},
	}
	plugins := []pluginsv0alpha1.Plugin{
		installed("b-app", "1.0.0", ""),
		installed("test-panel", "1.0.0", ""),
		installed("a-app", "2.0.0", ""),
		installed("child-app", "2.0.0", "a-app"),
		installed("noschema-app", "1.0.0", ""),
		installed("denied-app", "1.0.0", ""),
		installed("broken-app", "1.0.0", ""),
		installed("alpha-app", "1.0.0", ""),
	}
	byName := map[string]pluginsv0alpha1.Plugin{}
	allowed := map[string]bool{}
	for _, p := range plugins {
		byName[p.Name] = p
		allowed[p.Name] = p.Name != "denied-app"
	}
	client := &mockResourceClient{
		listFunc: func(context.Context, string, resource.ListOptions) (resource.ListObject, error) {
			return &pluginsv0alpha1.PluginList{Items: plugins}, nil
		},
		getFunc: func(_ context.Context, id resource.Identifier) (resource.Object, error) {
			p, ok := byName[id.Name]
			if !ok {
				return nil, apierrors.NewNotFound(schema.GroupResource{Group: pluginsv0alpha1.APIGroup, Resource: "plugins"}, id.Name)
			}
			return &p, nil
		},
	}
	access := &fakeAccess{allowed: allowed}
	storage := NewSettingsSchemaStorage(
		&logging.NoOpLogger{},
		meta.NewProviderManager(metas),
		settingsschema.NewProviderManager(schemas),
		access,
		func(context.Context) (*pluginsv0alpha1.PluginClient, error) {
			return pluginsv0alpha1.NewPluginClient(client), nil
		},
	)
	return settingsSchemaFixture{storage: storage, schemas: schemas, access: access}
}

func settingsSchemaContext() context.Context {
	return identity.WithRequester(testContext("default"), &identity.StaticRequester{Type: authlib.TypeUser, UserUID: "u", OrgID: 1})
}

func TestSettingsSchemaStorage_List(t *testing.T) {
	f := newSettingsSchemaFixture(t)

	obj, err := f.storage.List(settingsSchemaContext(), nil)
	require.NoError(t, err)
	list := obj.(*pluginsv0alpha1.SettingsSchemaList)

	names := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		names = append(names, item.Name)
	}
	// Panels, child plugins, alpha plugins, plugins without or with an unusable
	// schema, and plugins the caller may not configure are left out; the rest
	// is sorted by name.
	assert.Equal(t, []string{"a-app", "b-app"}, names)

	a := list.Items[0]
	assert.Equal(t, "default", a.Namespace)
	assert.Equal(t, pluginsv0alpha1.SettingsSchemaKind().GroupVersionKind(), a.GroupVersionKind())
	assert.Equal(t, "a-app", a.Spec.PluginId)
	assert.Equal(t, "2.0.0", a.Spec.Version)
	got, err := json.Marshal(a.Spec.Settings)
	require.NoError(t, err)
	assert.JSONEq(t, testSchemaJSON, string(got), "the schema is published as the plugin wrote it")

	for _, c := range f.access.checks {
		assert.Equal(t, "get", c.Verb)
		assert.Equal(t, pluginsv0alpha1.APIGroup, c.Group)
		assert.Equal(t, "settingsschemas", c.Resource)
		assert.NotEqual(t, "child-app", c.Name, "child plugins are not checked")
	}
	for _, ref := range f.schemas.refs {
		assert.NotEqual(t, "denied-app", ref.ID, "a schema the caller may not get is not read")
		if ref.ID == "b-app" {
			assert.Equal(t, settingsschema.PluginRef{ID: "b-app", Version: "1.0.0", BaseURL: "https://cdn.example.com/b-app/1.0.0"}, ref)
		}
	}
}

func TestSettingsSchemaStorage_List_NothingAllowed(t *testing.T) {
	f := newSettingsSchemaFixture(t)
	f.access.allowed = map[string]bool{}

	obj, err := f.storage.List(settingsSchemaContext(), nil)
	require.NoError(t, err)
	assert.Empty(t, obj.(*pluginsv0alpha1.SettingsSchemaList).Items)
	assert.Empty(t, f.schemas.refs)
}

func TestSettingsSchemaStorage_Get(t *testing.T) {
	f := newSettingsSchemaFixture(t)

	obj, err := f.storage.Get(settingsSchemaContext(), "b-app", &metav1.GetOptions{})
	require.NoError(t, err)
	s := obj.(*pluginsv0alpha1.SettingsSchema)
	assert.Equal(t, "b-app", s.Name)
	assert.Equal(t, "1.0.0", s.Spec.Version)
	require.Len(t, s.Spec.Settings.SecureValues, 2)
	assert.Equal(t, "apiKey", s.Spec.Settings.SecureValues[0].Key)
	require.NotNil(t, s.Spec.Settings.SecureValues[0].Required)
	assert.True(t, *s.Spec.Settings.SecureValues[0].Required)
	assert.Nil(t, s.Spec.Settings.SecureValues[1].Required)
}

func TestSettingsSchemaStorage_Get_NotFound(t *testing.T) {
	f := newSettingsSchemaFixture(t)

	for _, name := range []string{"not-installed", "test-panel", "child-app", "noschema-app", "alpha-app"} {
		t.Run(name, func(t *testing.T) {
			_, err := f.storage.Get(settingsSchemaContext(), name, &metav1.GetOptions{})
			require.True(t, apierrors.IsNotFound(err), "got %v", err)
			var status apierrors.APIStatus
			require.ErrorAs(t, err, &status)
			assert.Equal(t, "settingsschemas", status.Status().Details.Kind)
		})
	}
}

func TestSettingsSchemaStorage_Get_UnusableSchema(t *testing.T) {
	f := newSettingsSchemaFixture(t)

	_, err := f.storage.Get(settingsSchemaContext(), "broken-app", &metav1.GetOptions{})
	require.Error(t, err)
	assert.True(t, apierrors.IsInternalError(err), "got %v", err)
}
