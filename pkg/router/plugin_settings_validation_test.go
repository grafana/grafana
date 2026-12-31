package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	claims "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

const validatedSettingsSchema = `{
	"Settings": {
		"type": "object",
		"required": ["spec", "secure"],
		"properties": {
			"spec": {"$ref": "#/components/schemas/SettingsSpec"},
			"secure": {"type": "object"}
		}
	},
	"SettingsSpec": {
		"type": "object",
		"required": ["endpoint"],
		"properties": {
			"endpoint": {"type": "string"},
			"limits": {"$ref": "#/components/schemas/Limits"}
		}
	},
	"Limits": {"type": "object", "properties": {"rows": {"type": "integer", "maximum": 10}}}
}`

func TestSettingsSpecValidation(t *testing.T) {
	const (
		valid      = `{"endpoint":"a","limits":{"rows":5}}`
		invalid    = `{"endpoint":"a","limits":{"rows":50}}`
		incomplete = `{"limits":{"rows":5}}`
	)
	for _, tc := range []struct {
		name     string
		v2       bool // not published with a plugin.api.json
		noSchema bool
		stored   string // empty when the app is not enabled
		method   string
		spec     string
		query    string
		status   int
		message  string
		warning  string
	}{
		{name: "valid", stored: `{}`, method: http.MethodPut, spec: valid, status: http.StatusOK},
		{name: "invalid", stored: `{}`, method: http.MethodPut, spec: invalid, status: http.StatusUnprocessableEntity, message: "spec.limits.rows"},
		{name: "missing field", stored: `{}`, method: http.MethodPut, spec: incomplete, status: http.StatusUnprocessableEntity, message: "spec.endpoint"},
		{name: "strict", stored: `{}`, method: http.MethodPut, spec: invalid, query: "?fieldValidation=Strict", status: http.StatusUnprocessableEntity, message: "spec.limits.rows"},
		{name: "warn", stored: `{}`, method: http.MethodPut, spec: invalid, query: "?fieldValidation=Warn", status: http.StatusOK, warning: "spec.limits.rows"},
		{name: "ignore", stored: `{}`, method: http.MethodPut, spec: invalid, query: "?fieldValidation=Ignore", status: http.StatusOK},
		{name: "patch", stored: valid, method: http.MethodPatch, spec: `{"limits":{"rows":50}}`, status: http.StatusUnprocessableEntity, message: "spec.limits.rows"},
		{name: "patch with warn", stored: valid, method: http.MethodPatch, spec: `{"limits":{"rows":50}}`, query: "?fieldValidation=Warn", status: http.StatusOK, warning: "spec.limits.rows"},
		{name: "unchanged", stored: invalid, method: http.MethodPut, spec: invalid, status: http.StatusOK},
		{name: "create invalid", method: http.MethodPost, spec: invalid, status: http.StatusUnprocessableEntity, message: "spec.limits.rows"},
		{name: "create with warn", method: http.MethodPost, spec: invalid, query: "?fieldValidation=Warn", status: http.StatusCreated, warning: "spec.limits.rows"},
		{name: "create invalid through put", method: http.MethodPut, spec: invalid, status: http.StatusUnprocessableEntity, message: "spec.limits.rows"},
		{name: "enable before configuring", method: http.MethodPost, spec: `{}`, status: http.StatusCreated},
		{name: "delete invalid", stored: invalid, method: http.MethodDelete, status: http.StatusOK},
		{name: "no declared schema", noSchema: true, stored: `{}`, method: http.MethodPut, spec: invalid, status: http.StatusOK},
		{name: "v2 plugin", v2: true, stored: `{}`, method: http.MethodPut, spec: invalid, status: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kind := manifest.VersionedKindDefinition{}
			if !tc.noSchema {
				var raw map[string]any
				require.NoError(t, json.Unmarshal([]byte(validatedSettingsSchema), &raw))
				var err error
				kind.Schema, err = manifest.RawSchemaFromMap(raw, "Settings")
				require.NoError(t, err)
			}
			store := &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{}}
			if tc.stored != "" {
				dto := &pluginsettings.DTO{PluginID: "example-app", OrgID: 1, Enabled: true}
				require.NoError(t, json.Unmarshal([]byte(tc.stored), &dto.JSONData))
				store.Plugins["example-app"] = dto
			}
			b, err := newPluginSettingsBackend(definition.PluginDefinition{
				JSONData:            plugins.JSONData{ID: "example-app", Type: plugins.TypeApp, Backend: true},
				ShipsPluginManifest: !tc.v2,
				Plugin: &manifest.PluginManifest{ID: "example-app", APIs: []manifest.GroupDefinition{{
					Group:    "example-app",
					Versions: []manifest.VersionDefinition{{Name: "v0alpha1", Served: true}},
					Kinds: map[string]manifest.KindDefinition{"Settings": {
						Resource: "app", FixedNames: []string{"instance"},
						Versions: map[string]manifest.VersionedKindDefinition{"v0alpha1": kind},
					}},
				}}},
			}, func(context.Context, string) (plugins.Client, clientv3.Client, error) {
				return &healthPluginV2{}, &healthPluginV3{}, nil
			}, PluginDependencies{
				DualWrite:       dualwrite.ProvideServiceForTests(nil),
				AccessControl:   &actest.FakeAccessControl{ExpectedEvaluate: true},
				ContextProvider: namespacePluginContext{},
				Unified:         &resource.MockResourceClient{},
				TokenExchanger:  &recordingExchanger{},
				Settings: SettingsDependencies{
					AccessChecker: func(context.Context, identity.Requester, string) (authorizer.Decision, string, error) {
						return authorizer.DecisionAllow, "", nil
					},
					LegacyStore: func(_ context.Context, id string) (grafanarest.Storage, error) {
						return appsettings.NewLegacySettingsStore(id, id, store), nil
					},
				},
			})
			require.NoError(t, err)
			h, err := b.Load(t.Context())
			require.NoError(t, err)
			t.Cleanup(h.(interface{ Destroy() }).Destroy)

			path := "/apis/example-app/v0alpha1/namespaces/default/app"
			if tc.method != http.MethodPost {
				path += "/instance"
			}
			body, contentType := "", "application/json"
			if tc.spec != "" {
				body = `{"apiVersion":"example-app/v0alpha1","kind":"Settings","metadata":{"name":"instance"},"spec":` + tc.spec + `}`
			}
			if tc.method == http.MethodPatch {
				contentType = "application/merge-patch+json"
			}
			req := httptest.NewRequest(tc.method, path+tc.query, strings.NewReader(body))
			req.Header.Set("Content-Type", contentType)
			req = req.WithContext(identity.WithRequester(req.Context(), &identity.StaticRequester{
				Type: claims.TypeUser, OrgID: 1, Namespace: "default",
			}))
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)

			require.Equal(t, tc.status, res.Code, res.Body.String())
			require.Contains(t, res.Body.String(), tc.message)
			if tc.warning == "" {
				require.Empty(t, res.Header().Values("Warning"))
			} else {
				require.Len(t, res.Header().Values("Warning"), 1)
				require.Contains(t, res.Header().Get("Warning"), tc.warning)
			}
		})
	}
}
