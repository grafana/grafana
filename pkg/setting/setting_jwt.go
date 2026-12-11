package setting

import (
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/grafana/grafana/pkg/util"
)

const (
	ExtJWTAccessTokenExpectAudience = "grafana"
	RouterDiscoveryAudience         = "discovery"
)

type AuthJWTSettings struct {
	// JWT Auth
	Enabled                 bool          `mapstructure:"enabled" toml:"enabled"`
	HeaderName              string        `mapstructure:"header_name" toml:"header_name"`
	URLLogin                bool          `mapstructure:"url_login" toml:"url_login"`
	EmailClaim              string        `mapstructure:"email_claim" toml:"header_name"`
	UsernameClaim           string        `mapstructure:"username_claim" toml:"header_name"`
	ExpectClaims            string        `mapstructure:"expect_claims" toml:"header_name"`
	JWKSetURL               string        `mapstructure:"jwk_set_url" toml:"header_name"`
	JWKSetBearerTokenFile   string        `mapstructure:"jwk_set_bearer_token_file" toml:"jwk_set_bearer_token_file"`
	CacheTTL                time.Duration `mapstructure:"cache_ttl" toml:"cache_ttl"`
	KeyFile                 string        `mapstructure:"key_file" toml:"key_file"`
	KeyValue                string        `mapstructure:"key_value" toml:"key_value"`
	KeyID                   string        `mapstructure:"key_id" toml:"key_id"`
	JWKSetFile              string        `mapstructure:"jwk_set_file" toml:"jwk_set_file"`
	JWKSetValue             string        `mapstructure:"jwk_set_value" toml:"jwk_set_value"`
	AutoSignUp              bool          `mapstructure:"auto_sign_up" toml:"auto_sign_up"`
	RoleAttributePath       string        `mapstructure:"role_attribute_path" toml:"role_attribute_path"`
	RoleAttributeStrict     bool          `mapstructure:"role_attribute_strict" toml:"role_attribute_strict"`
	OrgMapping              []string      `mapstructure:"org_mapping" toml:"org_mapping"`
	OrgAttributePath        string        `mapstructure:"org_attribute_path" toml:"org_attribute_path"`
	AllowAssignGrafanaAdmin bool          `mapstructure:"allow_assign_grafana_admin" toml:"allow_assign_grafana_admin"`
	SkipOrgRoleSync         bool          `mapstructure:"skip_org_role_sync" toml:"skip_org_role_sync"`
	GroupsAttributePath     string        `mapstructure:"groups_attribute_path" toml:"groups_attribute_path"`
	EmailAttributePath      string        `mapstructure:"email_attribute_path" toml:"email_attribute_path"`
	UsernameAttributePath   string        `mapstructure:"username_attribute_path" toml:"username_attribute_path"`
	TlsClientCa             string        `mapstructure:"tls_client_ca" toml:"tls_client_ca"`
	TlsSkipVerifyInsecure   bool          `mapstructure:"tls_skip_verify_insecure" toml:"tls_skip_verify_insecure"`
}

func CreateAuthJWTSettingsFromKeyValues(settingsKV map[string]any) (*AuthJWTSettings, error) {
	var jwtConfig AuthJWTSettings
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Result:           &jwtConfig,
		WeaklyTypedInput: true,
	})

	if err != nil {
		return nil, err
	}

	err = decoder.Decode(settingsKV)
	if err != nil {
		return nil, err
	}

	return &jwtConfig, err

}

type ExtJWTSettings struct {
	Enabled       bool
	ExpectIssuer  string
	JWKSUrl       string
	Audiences     []string
	WildcardOrgID int64
}

func (cfg *Cfg) readAuthExtJWTSettings() {
	authExtendedJWT := cfg.SectionWithEnvOverrides("auth.extended_jwt")
	jwtSettings := ExtJWTSettings{}
	jwtSettings.Enabled = authExtendedJWT.Key("enabled").MustBool(false)
	jwtSettings.JWKSUrl = authExtendedJWT.Key("jwks_url").MustString("")
	jwtSettings.WildcardOrgID = authExtendedJWT.Key("wildcard_org_id").MustInt64(0)
	// for Grafana, this defaults to hard coded value, but we leave it as a configurable param for other use-cases
	audiences := ExtJWTAccessTokenExpectAudience
	if authExtendedJWT.HasKey("audiences") {
		audiences = authExtendedJWT.Key("audiences").String()
	}
	jwtSettings.Audiences = util.SplitString(audiences)

	cfg.ExtJWTAuth = jwtSettings
}

func (cfg *Cfg) readAuthJWTSettings() {
	jwtSettings := AuthJWTSettings{}
	authJWT := cfg.Raw.Section("auth.jwt")
	jwtSettings.Enabled = authJWT.Key("enabled").MustBool(false)
	jwtSettings.HeaderName = valueAsString(authJWT, "header_name", "")
	jwtSettings.URLLogin = authJWT.Key("url_login").MustBool(false)
	jwtSettings.EmailClaim = valueAsString(authJWT, "email_claim", "")
	jwtSettings.UsernameClaim = valueAsString(authJWT, "username_claim", "")
	jwtSettings.ExpectClaims = valueAsString(authJWT, "expect_claims", "{}")
	jwtSettings.JWKSetURL = valueAsString(authJWT, "jwk_set_url", "")
	jwtSettings.JWKSetBearerTokenFile = valueAsString(authJWT, "jwk_set_bearer_token_file", "")
	jwtSettings.CacheTTL = authJWT.Key("cache_ttl").MustDuration(time.Minute * 60)
	jwtSettings.KeyFile = valueAsString(authJWT, "key_file", "")
	jwtSettings.KeyValue = valueAsString(authJWT, "key_value", "")
	jwtSettings.KeyID = authJWT.Key("key_id").MustString("")
	jwtSettings.JWKSetFile = valueAsString(authJWT, "jwk_set_file", "")
	jwtSettings.JWKSetValue = valueAsString(authJWT, "jwk_set_value", "")
	jwtSettings.AutoSignUp = authJWT.Key("auto_sign_up").MustBool(false)
	jwtSettings.RoleAttributePath = valueAsString(authJWT, "role_attribute_path", "")
	jwtSettings.RoleAttributeStrict = authJWT.Key("role_attribute_strict").MustBool(false)
	jwtSettings.AllowAssignGrafanaAdmin = authJWT.Key("allow_assign_grafana_admin").MustBool(false)
	jwtSettings.SkipOrgRoleSync = authJWT.Key("skip_org_role_sync").MustBool(false)
	jwtSettings.GroupsAttributePath = valueAsString(authJWT, "groups_attribute_path", "")
	jwtSettings.EmailAttributePath = valueAsString(authJWT, "email_attribute_path", "")
	jwtSettings.UsernameAttributePath = valueAsString(authJWT, "username_attribute_path", "")
	jwtSettings.TlsClientCa = valueAsString(authJWT, "tls_client_ca", "")
	jwtSettings.TlsSkipVerifyInsecure = authJWT.Key("tls_skip_verify_insecure").MustBool(false)
	jwtSettings.OrgAttributePath = valueAsString(authJWT, "org_attribute_path", "")
	jwtSettings.OrgMapping = util.SplitString(valueAsString(authJWT, "org_mapping", ""))

	cfg.JWTAuth = jwtSettings
}
