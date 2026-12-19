package sso

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/ini.v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/services/ssosettings/models"
	"github.com/grafana/grafana/pkg/services/ssosettings/ssosettingstests"
	"github.com/grafana/grafana/pkg/setting"
)

type fakeConfigProvider struct {
	cfg   *setting.Cfg
	err   error
	calls int
}

func (f *fakeConfigProvider) Get(context.Context) (*setting.Cfg, error) {
	f.calls++
	return f.cfg, f.err
}

func (f *fakeConfigProvider) GetSections(context.Context, ...string) (*ini.File, error) {
	return ini.Empty(), nil
}

func TestLoginConfigHandler_LDAP(t *testing.T) {
	for _, tc := range []struct {
		name          string
		configEnabled bool
		stored        map[string]any
		want          bool
	}{
		{name: "disabled by default"},
		{name: "enabled by config", configEnabled: true, want: true},
		{name: "missing enabled keeps config", configEnabled: true, stored: map[string]any{}, want: true},
		{name: "stored true overrides config", stored: map[string]any{"enabled": true}, want: true},
		{name: "stored false overrides config", configEnabled: true, stored: map[string]any{"enabled": false}},
		{name: "stored string true overrides config", stored: map[string]any{"enabled": "true"}, want: true},
		{name: "stored string false overrides config", configEnabled: true, stored: map[string]any{"enabled": "false"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.LDAPAuthEnabled = tc.configEnabled
			fake := ssosettingstests.NewFakeService()
			if tc.stored != nil {
				fake.ExpectedSSOSettings = []*models.SSOSettings{{Provider: "ldap", Settings: tc.stored}}
			}

			dto, err := NewLoginConfigHandler(mustConfigProvider(t, cfg), fake).build(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.want, dto.LdapEnabled)
			assert.NotContains(t, dto.OAuth, "ldap")
		})
	}
}

func TestLoginConfigHandler(t *testing.T) {
	errBoom := errors.New("boom")

	t.Run("maps config and enabled providers", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.DisableLoginForm = true
		cfg.AllowUserSignUp = false
		cfg.LoginHint = "user hint"
		cfg.PasswordHint = "pass hint"
		cfg.LDAPAuthEnabled = true

		fake := ssosettingstests.NewFakeService()
		fake.ExpectedSSOSettings = []*models.SSOSettings{
			{Provider: "generic_oauth", Settings: map[string]any{"enabled": true, "name": "OAuth", "icon": "signin", "client_secret": "topsecret"}},
			{Provider: "unknown", Settings: map[string]any{"enabled": true}},
			{Provider: "github", Settings: map[string]any{"enabled": false, "name": "GitHub", "icon": "github"}},
			{Provider: "ldap", Settings: map[string]any{
				"enabled": true,
				"config":  map[string]any{"servers": []any{map[string]any{"bind_password": "ldap-secret"}}},
			}},
			{Provider: "saml", Settings: map[string]any{"enabled": "true", "name": "MySAML"}},
		}

		dto, err := NewLoginConfigHandler(mustConfigProvider(t, cfg), fake).build(t.Context())
		require.NoError(t, err)

		assert.True(t, dto.DisableLoginForm)
		assert.True(t, dto.DisableUserSignUp)
		assert.Equal(t, "user hint", dto.LoginHint)
		assert.Equal(t, "pass hint", dto.PasswordHint)
		assert.True(t, dto.LdapEnabled)
		assert.Equal(t, map[string]LoginOAuthProvider{"generic_oauth": {Name: "OAuth", Icon: "signin"}}, dto.OAuth)
		assert.True(t, dto.SamlEnabled)
		assert.Equal(t, "MySAML", dto.SamlName)

		raw, err := json.Marshal(dto)
		assert.NoError(t, err)
		assert.NotContains(t, string(raw), "ldap-secret")
		assert.NotContains(t, string(raw), "topsecret", "DTO must never carry a secret")
	})

	t.Run("reads the config on every request", func(t *testing.T) {
		cfg := setting.NewCfg()
		provider := &fakeConfigProvider{cfg: cfg}
		h := NewLoginConfigHandler(provider, ssosettingstests.NewFakeService())

		dto, err := h.build(t.Context())
		require.NoError(t, err)
		assert.Empty(t, dto.LoginHint)

		cfg.LoginHint = "updated hint"
		dto, err = h.build(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "updated hint", dto.LoginHint)
		assert.Equal(t, 2, provider.calls)
	})

	t.Run("build fails when the config read fails", func(t *testing.T) {
		h := NewLoginConfigHandler(&fakeConfigProvider{err: errBoom}, ssosettingstests.NewFakeService())

		_, err := h.build(t.Context())
		require.ErrorIs(t, err, errBoom)
	})

	t.Run("build fails when listing sso settings fails", func(t *testing.T) {
		fake := ssosettingstests.NewFakeService()
		fake.ExpectedError = errBoom
		h := NewLoginConfigHandler(&fakeConfigProvider{cfg: setting.NewCfg()}, fake)

		_, err := h.build(t.Context())
		require.ErrorIs(t, err, errBoom)
	})

	t.Run("handle returns 500 without exposing SSO list errors", func(t *testing.T) {
		fake := ssosettingstests.NewFakeService()
		fake.ExpectedError = errors.New("SAML fallback failed")
		h := NewLoginConfigHandler(&fakeConfigProvider{cfg: setting.NewCfg()}, fake)

		rec := httptest.NewRecorder()
		h.handle(rec, httptest.NewRequest(http.MethodGet, "/"+loginConfigPath, nil))

		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.NotContains(t, rec.Body.String(), fake.ExpectedError.Error())
	})

	t.Run("handle responds 500 without leaking the cause", func(t *testing.T) {
		h := NewLoginConfigHandler(&fakeConfigProvider{err: fmt.Errorf("request failed: %w", apierrors.NewInternalError(errors.New("leak")))}, ssosettingstests.NewFakeService())

		rec := httptest.NewRecorder()
		h.handle(rec, httptest.NewRequest(http.MethodGet, "/"+loginConfigPath, nil))

		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.NotContains(t, rec.Body.String(), "leak")
	})
}

func TestTruthy(t *testing.T) {
	tests := []struct {
		in   any
		want bool
	}{
		{true, true},
		{false, false},
		{"true", true},
		{"false", false},
		{"1", true},
		{"0", false},
		{"yes", false}, // not parseable -> false
		{"", false},
		{int64(1), false}, // non-string -> false
		{nil, false},
	}
	for _, tc := range tests {
		assert.Equalf(t, tc.want, truthy(tc.in), "truthy(%#v)", tc.in)
	}
}

func mustConfigProvider(t *testing.T, cfg *setting.Cfg) configprovider.ConfigProvider {
	t.Helper()
	provider, err := configprovider.ProvideService(cfg)
	require.NoError(t, err)
	return provider
}
