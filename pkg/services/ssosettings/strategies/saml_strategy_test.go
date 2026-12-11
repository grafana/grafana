package strategies

import (
	"context"
	"errors"
	"testing"
	"time"

	"gopkg.in/ini.v1"

	"github.com/grafana/grafana/pkg/login/social"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/stretchr/testify/require"
)

var (
	iniSAMLContent = `
	[auth.saml]
	enabled = true
	entity_id = custom-entity-id
	single_logout = true
	name = "SAML Test"
	allow_sign_up = true
	auto_login = true
	certificate = devenv/docker/blocks/auth/saml-enterprise/cert.crt
	certificate_path = /path/to/cert
	private_key = dGhpcyBpcyBteSBwcml2YXRlIGtleSB0aGF0IEkgd2FudCB0byBnZXQgZW5jb2RlZCBpbiBiYXNlIDY0
	private_key_path = devenv/docker/blocks/auth/saml-enterprise/key.pem
	signature_algorithm = rsa-sha256
	idp_metadata = dGhpcyBpcyBteSBwcml2YXRlIGtleSB0aGF0IEkgd2FudCB0byBnZXQgZW5jb2RlZCBpbiBiYXNlIDY0
	idp_metadata_path = /path/to/metadata
	idp_metadata_url = http://localhost:8086/realms/grafana/protocol/saml/descriptor
	max_issue_delay = 90s
	metadata_valid_duration = 48h
	allow_idp_initiated = false
	relay_state = relay_state
	assertion_attribute_name = name
	assertion_attribute_login = login
	assertion_attribute_email = email
	assertion_attribute_groups = groups
	assertion_attribute_role = roles
	assertion_attribute_org = orgs
	allowed_organizations = org1 org2
	org_mapping = org1:1:editor, *:2:viewer
	role_values_viewer = viewer
	role_values_editor = editor
	role_values_admin = admin
	role_values_grafana_admin = serveradmin
	name_id_format = urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress
	skip_org_role_sync = false
	role_values_none = guest disabled
	token_url = http://localhost:8086/auth/realms/grafana/protocol/openid-connect/token
	client_id = grafana
	client_secret = grafana
	force_use_graph_api = false
	`

	expectedSAMLInfo = map[string]any{
		"enabled":                          true,
		"entity_id":                        "custom-entity-id",
		"single_logout":                    true,
		"allow_sign_up":                    true,
		"auto_login":                       true,
		"name":                             "SAML Test",
		"certificate":                      "devenv/docker/blocks/auth/saml-enterprise/cert.crt",
		"certificate_path":                 "/path/to/cert",
		"private_key":                      "dGhpcyBpcyBteSBwcml2YXRlIGtleSB0aGF0IEkgd2FudCB0byBnZXQgZW5jb2RlZCBpbiBiYXNlIDY0",
		"private_key_path":                 "devenv/docker/blocks/auth/saml-enterprise/key.pem",
		"signature_algorithm":              "rsa-sha256",
		"idp_metadata":                     "dGhpcyBpcyBteSBwcml2YXRlIGtleSB0aGF0IEkgd2FudCB0byBnZXQgZW5jb2RlZCBpbiBiYXNlIDY0",
		"idp_metadata_path":                "/path/to/metadata",
		"idp_metadata_url":                 "http://localhost:8086/realms/grafana/protocol/saml/descriptor",
		"max_issue_delay":                  90 * time.Second,
		"metadata_valid_duration":          48 * time.Hour,
		"allow_idp_initiated":              false,
		"relay_state":                      "relay_state",
		"assertion_attribute_name":         "name",
		"assertion_attribute_login":        "login",
		"assertion_attribute_email":        "email",
		"assertion_attribute_external_uid": "",
		"assertion_attribute_groups":       "groups",
		"assertion_attribute_role":         "roles",
		"assertion_attribute_org":          "orgs",
		"allowed_organizations":            "org1 org2",
		"org_mapping":                      "org1:1:editor, *:2:viewer",
		"role_values_viewer":               "viewer",
		"role_values_editor":               "editor",
		"role_values_admin":                "admin",
		"role_values_grafana_admin":        "serveradmin",
		"name_id_format":                   "urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress",
		"skip_org_role_sync":               false,
		"role_values_none":                 "guest disabled",
		"token_url":                        "http://localhost:8086/auth/realms/grafana/protocol/openid-connect/token",
		"client_id":                        "grafana",
		"client_secret":                    "grafana",
		"force_use_graph_api":              false,
	}
)

func TestSAMLIsMatch(t *testing.T) {
	cfg := setting.NewCfg()
	strategy := NewSAMLStrategy(&setting.OSSImpl{Cfg: cfg})
	require.True(t, strategy.IsMatch(t.Context(), "saml"))
	require.False(t, strategy.IsMatch(t.Context(), "oauth"))
}

func TestSAMLGetProviderConfig(t *testing.T) {
	configurationFile, err := ini.Load([]byte(iniSAMLContent))
	require.NoError(t, err)

	cfg := setting.NewCfg()
	cfg.Raw = configurationFile

	strategy := NewSAMLStrategy(&setting.OSSImpl{Cfg: cfg})

	result, err := strategy.GetProviderConfig(t.Context(), "saml")
	require.NoError(t, err)

	require.Equal(t, expectedSAMLInfo, result)
}

type fakeConfigProvider struct {
	file *ini.File
	err  error
}

func (p fakeConfigProvider) Get(context.Context) (*setting.Cfg, error) {
	return nil, p.err
}

func (p fakeConfigProvider) GetSections(context.Context, ...string) (*ini.File, error) {
	return p.file, p.err
}

func TestConfigProviderSAMLStrategy(t *testing.T) {
	t.Run("reads auth.saml from the config provider", func(t *testing.T) {
		file, err := ini.Load([]byte("[auth.saml]\nenabled = true\nname = SAML Provider\n"))
		require.NoError(t, err)
		result, err := NewConfigProviderSAMLStrategy(fakeConfigProvider{file: file}).
			GetProviderConfig(t.Context(), social.SAMLProviderName)
		require.NoError(t, err)
		require.Equal(t, true, result["enabled"])
		require.Equal(t, "SAML Provider", result["name"])
		require.Equal(t, 90*time.Second, result["max_issue_delay"])
	})

	t.Run("empty config gives defaults", func(t *testing.T) {
		result, err := NewConfigProviderSAMLStrategy(fakeConfigProvider{file: ini.Empty()}).
			GetProviderConfig(t.Context(), social.SAMLProviderName)
		require.NoError(t, err)
		require.Equal(t, false, result["enabled"])
		require.Equal(t, "SAML", result["name"])
	})

	t.Run("does not expand ini references", func(t *testing.T) {
		file, err := ini.Load([]byte("[auth.saml]\nname = %(private_key)s\nprivate_key = top-secret\n"))
		require.NoError(t, err)
		result, err := NewConfigProviderSAMLStrategy(fakeConfigProvider{file: file}).
			GetProviderConfig(t.Context(), social.SAMLProviderName)
		require.NoError(t, err)
		require.Equal(t, "%(private_key)s", result["name"])
	})

	t.Run("parses booleans with strconv", func(t *testing.T) {
		for value, want := range map[string]bool{"true": true, "1": true, "yes": false, "on": false} {
			file, err := ini.Load([]byte("[auth.saml]\nenabled = " + value + "\n"))
			require.NoError(t, err)
			result, err := NewConfigProviderSAMLStrategy(fakeConfigProvider{file: file}).
				GetProviderConfig(t.Context(), social.SAMLProviderName)
			require.NoError(t, err)
			require.Equal(t, want, result["enabled"], value)
		}
	})

	t.Run("propagates config provider errors", func(t *testing.T) {
		errBoom := errors.New("boom")
		_, err := NewConfigProviderSAMLStrategy(fakeConfigProvider{err: errBoom}).
			GetProviderConfig(t.Context(), social.SAMLProviderName)
		require.Equal(t, errBoom, err)
	})

	t.Run("matches only saml", func(t *testing.T) {
		strategy := NewConfigProviderSAMLStrategy(nil)
		require.True(t, strategy.IsMatch(t.Context(), social.SAMLProviderName))
		require.False(t, strategy.IsMatch(t.Context(), social.LDAPProviderName))
		require.False(t, strategy.IsMatch(t.Context(), social.GitHubProviderName))
	})
}
