package strategies

import (
	"context"
	"time"

	"github.com/grafana/grafana/pkg/login/social"
	"github.com/grafana/grafana/pkg/services/ssosettings"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/util"
)

type JWTStrategy struct {
	cfg *setting.Cfg
}

var _ ssosettings.FallbackStrategy = (*JWTStrategy)(nil)

func NewJWTStrategy(cfg *setting.Cfg) *JWTStrategy {
	return &JWTStrategy{
		cfg: cfg,
	}
}

func (s *JWTStrategy) IsMatch(_ context.Context, provider string) bool {
	return provider == social.JWTProviderName
}

func (s *JWTStrategy) GetProviderConfig(_ context.Context, _ string) (map[string]any, error) {
	section := s.cfg.Raw.Section("auth.jwt")

	result := map[string]any{
		"enabled":                    section.Key("enabled").MustBool(false),
		"header_name":                section.Key("header_name").MustString(""),
		"url_login":                  section.Key("url_login").MustBool(false),
		"email_claim":                section.Key("email_claim").MustString(""),
		"username_claim":             section.Key("username_claim").MustString(""),
		"expect_claims":              section.Key("expect_claims").MustString("{}"),
		"jwk_set_url":                section.Key("jwk_set_url").MustString(""),
		"jwk_set_bearer_token_file":  section.Key("jwk_set_bearer_token_file").MustString(""),
		"cache_ttl":                  section.Key("cache_ttl").MustDuration(time.Minute * 60),
		"key_file":                   section.Key("key_file").MustString(""),
		"key_value":                  section.Key("key_value").MustString(""),
		"key_id":                     section.Key("key_id").MustString(""),
		"jwk_set_file":               section.Key("jwk_set_file").MustString(""),
		"jwk_set_value":              section.Key("jwk_set_value").MustString(""),
		"auto_sign_up":               section.Key("auto_sign_up").MustBool(false),
		"role_attribute_path":        section.Key("role_attribute_path").MustString(""),
		"role_attribute_strict":      section.Key("role_attribute_strict").MustBool(false),
		"allow_assign_grafana_admin": section.Key("allow_assign_grafana_admin").MustBool(false),
		"skip_org_role_sync":         section.Key("skip_org_role_sync").MustBool(false),
		"groups_attribute_path":      section.Key("groups_attribute_path").MustString(""),
		"email_attribute_path":       section.Key("email_attribute_path").MustString(""),
		"username_attribute_path":    section.Key("username_attribute_path").MustString(""),
		"tls_client_ca":              section.Key("tls_client_ca").MustString(""),
		"tls_skip_verify_insecure":   section.Key("tls_skip_verify_insecure").MustBool(false),
		"org_attribute_path":         section.Key("org_attribute_path").MustString(""),
		"org_mapping":                util.SplitString(section.Key("org_mapping").MustString("")),
	}

	return result, nil
}
