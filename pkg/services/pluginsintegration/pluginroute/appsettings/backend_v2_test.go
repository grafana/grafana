package appsettings

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
)

func TestV2BackendTranslatesSettings(t *testing.T) {
	client := &fakeSubresourceClient{health: &backend.CheckHealthResult{}}
	var got *backend.AppInstanceSettings
	b := &v2Backend{
		pluginID: "example-app",
		client:   client,
		contextProvider: settingsContextFunc(func(ctx context.Context, pluginID string, settings *backend.AppInstanceSettings) (context.Context, backend.PluginContext, error) {
			require.Equal(t, "example-app", pluginID)
			got = settings
			return ctx, backend.PluginContext{AppInstanceSettings: settings}, nil
		}),
	}
	settings := &apppluginV0.Settings{Spec: common.Unstructured{Object: map[string]any{"endpoint": "https://example.com"}}}
	secure := func(context.Context) (map[string]string, error) { return map[string]string{"token": "value"}, nil }

	_, err := b.CheckHealth(t.Context(), settings, secure)
	require.NoError(t, err)
	require.JSONEq(t, `{"endpoint":"https://example.com"}`, string(got.JSONData))
	require.Equal(t, map[string]string{"token": "value"}, got.DecryptedSecureJSONData)

	req := httptest.NewRequest(http.MethodGet, "/apis/example-app/v0alpha1/namespaces/default/app/instance/resources/items", nil)
	b.ServeResources(httptest.NewRecorder(), req, settings, secure)
	require.Same(t, got, client.resource.PluginContext.AppInstanceSettings)
}

func TestHealthHandlerKeepsV2Results(t *testing.T) {
	for _, tt := range []struct {
		status backend.HealthStatus
		name   string
		code   int
	}{
		{backend.HealthStatusOk, "OK", http.StatusOK},
		{backend.HealthStatusError, "ERROR", http.StatusBadRequest},
		{backend.HealthStatusUnknown, "UNKNOWN", http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			handler := &healthHandler{
				group: "example-app",
				backend: &v2Backend{
					client: &fakeSubresourceClient{health: &backend.CheckHealthResult{
						Status: tt.status, Message: "message", JSONDetails: []byte(`{"key":"value"}`),
					}},
					contextProvider: settingsContextFunc(func(ctx context.Context, _ string, _ *backend.AppInstanceSettings) (context.Context, backend.PluginContext, error) {
						return ctx, backend.PluginContext{}, nil
					}),
				},
				settings: func(context.Context) (*apppluginV0.Settings, pluginsettings.DecryptedSecureJSONLoader, error) {
					return &apppluginV0.Settings{}, pluginsettings.EmptyDecryptedSecureJSONLoader, nil
				},
			}
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/", nil))
			require.Equal(t, tt.code, res.Code)
			var result apppluginV0.HealthCheckResult
			require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
			require.Equal(t, int(tt.status), result.Code)
			require.Equal(t, tt.name, result.Status)
			require.Equal(t, "message", result.Message)
			require.Equal(t, "value", result.Details.Object["key"])
		})
	}
}

func TestV2BackendDoesNotCallThePluginWithoutSecureValues(t *testing.T) {
	client := &fakeSubresourceClient{}
	b := &v2Backend{pluginID: "example-app", client: client}
	secure := func(context.Context) (map[string]string, error) { return nil, errors.New("decrypt failed") }

	_, err := b.CheckHealth(t.Context(), &apppluginV0.Settings{}, secure)
	require.ErrorContains(t, err, "decrypt failed")

	res := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/apis/example-app/v0alpha1/namespaces/default/app/instance/resources/items", nil)
	b.ServeResources(res, req, &apppluginV0.Settings{}, secure)
	require.Equal(t, http.StatusInternalServerError, res.Code)
	require.Nil(t, client.resource)
}
