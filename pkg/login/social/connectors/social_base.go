package connectors

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"golang.org/x/oauth2"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/remotecache"
	"github.com/grafana/grafana/pkg/login/social"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/ssosettings/validation"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/util"
)

type SocialBase struct {
	*oauth2.Config
	info          *social.OAuthInfo
	cfgProvider   configprovider.ConfigProvider
	reloadMutex   sync.RWMutex
	log           log.Logger
	features      featuremgmt.FeatureToggles
	orgRoleMapper *OrgRoleMapper
	orgMappingCfg MappingConfiguration
	cache         remotecache.CacheStorage
	providerName  string
}

func newSocialBase(name string,
	ctx context.Context,
	orgRoleMapper *OrgRoleMapper,
	info *social.OAuthInfo,
	features featuremgmt.FeatureToggles,
	cfgProvider configprovider.ConfigProvider,
) (*SocialBase, error) {
	return newSocialBaseWithCache(name, ctx, orgRoleMapper, info, features, cfgProvider, nil)
}

func newSocialBaseWithCache(name string,
	ctx context.Context,
	orgRoleMapper *OrgRoleMapper,
	info *social.OAuthInfo,
	features featuremgmt.FeatureToggles,
	cfgProvider configprovider.ConfigProvider,
	cache remotecache.CacheStorage,
) (*SocialBase, error) {
	logger := log.New("oauth." + name)
	cfg, err := cfgProvider.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("get configuration for OAuth provider %q: %w", name, err)
	}

	return &SocialBase{
		Config:        createOAuthConfig(info, cfg, name),
		info:          info,
		log:           logger,
		features:      features,
		cfgProvider:   cfgProvider,
		orgRoleMapper: orgRoleMapper,
		orgMappingCfg: orgRoleMapper.ParseOrgMappingSettings(ctx, info.OrgMapping, info.RoleAttributeStrict),
		providerName:  name,
		cache:         cache,
	}, nil
}

func (s *SocialBase) updateInfo(ctx context.Context, name string, info *social.OAuthInfo) error {
	cfg, err := s.cfgProvider.Get(ctx)
	if err != nil {
		return fmt.Errorf("get configuration for OAuth provider %q: %w", name, err)
	}

	s.Config = createOAuthConfig(info, cfg, name)
	s.info = info
	s.orgMappingCfg = s.orgRoleMapper.ParseOrgMappingSettings(ctx, info.OrgMapping, info.RoleAttributeStrict)
	return nil
}

type groupStruct struct {
	Groups []string `json:"groups"`
}

func (s *SocialBase) SupportBundleContent(bf *bytes.Buffer) error {
	s.reloadMutex.RLock()
	defer s.reloadMutex.RUnlock()

	return s.getBaseSupportBundleContent(bf)
}

func (s *SocialBase) GetOAuthInfo() *social.OAuthInfo {
	s.reloadMutex.RLock()
	defer s.reloadMutex.RUnlock()

	return s.info
}

func (s *SocialBase) AuthCodeURL(state string, opts ...oauth2.AuthCodeOption) string {
	s.reloadMutex.RLock()
	defer s.reloadMutex.RUnlock()

	return s.getAuthCodeURL(state, opts...)
}

func (s *SocialBase) getAuthCodeURL(state string, opts ...oauth2.AuthCodeOption) string {
	if s.info.LoginPrompt != "" {
		promptOpt := oauth2.SetAuthURLParam("prompt", s.info.LoginPrompt)

		// Prepend the prompt option to the opts slice to ensure it is applied last.
		// This is necessary in case the caller provides an option that overrides the prompt,
		// such as `oauth2.ApprovalForce`.
		opts = append([]oauth2.AuthCodeOption{promptOpt}, opts...)
	}

	return s.Config.AuthCodeURL(state, opts...)
}

func (s *SocialBase) Exchange(ctx context.Context, code string, opts ...oauth2.AuthCodeOption) (*oauth2.Token, error) {
	s.reloadMutex.RLock()
	defer s.reloadMutex.RUnlock()

	return s.Config.Exchange(ctx, code, opts...)
}

func (s *SocialBase) Client(ctx context.Context, t *oauth2.Token) *http.Client {
	s.reloadMutex.RLock()
	defer s.reloadMutex.RUnlock()

	return s.Config.Client(ctx, t)
}

func (s *SocialBase) TokenSource(ctx context.Context, t *oauth2.Token) oauth2.TokenSource {
	s.reloadMutex.RLock()
	defer s.reloadMutex.RUnlock()

	return s.Config.TokenSource(ctx, t)
}

func (s *SocialBase) getBaseSupportBundleContent(bf *bytes.Buffer) error {
	cfg, err := s.cfgProvider.Get(context.Background())
	if err != nil {
		return fmt.Errorf("get OAuth support bundle configuration: %w", err)
	}

	bf.WriteString("## Client configuration\n\n")
	bf.WriteString("```ini\n")
	fmt.Fprintf(bf, "allow_assign_grafana_admin = %v\n", s.info.AllowAssignGrafanaAdmin)
	fmt.Fprintf(bf, "allow_sign_up = %v\n", s.info.AllowSignup)
	fmt.Fprintf(bf, "allowed_domains = %v\n", s.info.AllowedDomains)
	fmt.Fprintf(bf, "auto_assign_org_role = %v\n", cfg.AutoAssignOrgRole)
	fmt.Fprintf(bf, "role_attribute_path = %v\n", s.info.RoleAttributePath)
	fmt.Fprintf(bf, "role_attribute_strict = %v\n", s.info.RoleAttributeStrict)
	fmt.Fprintf(bf, "skip_org_role_sync = %v\n", s.info.SkipOrgRoleSync)
	fmt.Fprintf(bf, "client_authentication = %v\n", s.info.ClientAuthentication)
	fmt.Fprintf(bf, "client_id = %v\n", s.ClientID)
	fmt.Fprintf(bf, "client_secret = %v ; issue if empty\n", strings.Repeat("*", len(s.ClientSecret)))
	fmt.Fprintf(bf, "managed_identity_client_id = %v\n", s.info.ManagedIdentityClientID)
	fmt.Fprintf(bf, "federated_credential_audience = %v\n", s.info.FederatedCredentialAudience)
	fmt.Fprintf(bf, "workload_identity_token_file = %v\n", s.info.WorkloadIdentityTokenFile)
	fmt.Fprintf(bf, "auth_url = %v\n", s.Endpoint.AuthURL)
	fmt.Fprintf(bf, "token_url = %v\n", s.Endpoint.TokenURL)
	fmt.Fprintf(bf, "auth_style = %v\n", s.Endpoint.AuthStyle)
	fmt.Fprintf(bf, "redirect_url = %v\n", s.RedirectURL)
	fmt.Fprintf(bf, "scopes = %v\n", s.Scopes)
	bf.WriteString("```\n\n")

	return nil
}

func (s *SocialBase) isDev(ctx context.Context) bool {
	cfg, err := s.cfgProvider.Get(ctx)
	if err != nil {
		s.log.FromContext(ctx).Warn("Failed to get configuration while checking environment", "error", err)
		return false
	}
	return cfg.Env == setting.Dev
}

func (s *SocialBase) extractRoleAndAdminOptional(rawJSON []byte, groups []string) (org.RoleType, bool, error) {
	if s.info.RoleAttributePath == "" {
		if s.info.RoleAttributeStrict {
			return "", false, errRoleAttributePathNotSet.Errorf("role_attribute_path not set and role_attribute_strict is set")
		}
		return "", false, nil
	}

	if role, gAdmin := s.searchRole(rawJSON, groups); role.IsValid() {
		return role, gAdmin, nil
	} else if role != "" {
		return "", false, errInvalidRole.Errorf("invalid role: %s", role)
	}

	if s.info.RoleAttributeStrict {
		return "", false, errRoleAttributeStrictViolation.Errorf("idP did not return a role attribute, but role_attribute_strict is set")
	}

	return "", false, nil
}

func (s *SocialBase) searchRole(rawJSON []byte, groups []string) (org.RoleType, bool) {
	role, err := util.SearchJSONForStringAttr(s.info.RoleAttributePath, rawJSON)
	if err == nil && role != "" {
		return getRoleFromSearch(role)
	}

	if groupBytes, err := json.Marshal(groupStruct{groups}); err == nil {
		role, err := util.SearchJSONForStringAttr(s.info.RoleAttributePath, groupBytes)
		if err == nil && role != "" {
			return getRoleFromSearch(role)
		}
	}

	return "", false
}

func (s *SocialBase) extractOrgs(rawJSON []byte) ([]string, error) {
	if s.info.OrgAttributePath == "" {
		return []string{}, nil
	}

	return util.SearchJSONForStringSliceAttr(s.info.OrgAttributePath, rawJSON)
}

func (s *SocialBase) isGroupMember(groups []string) bool {
	if len(s.info.AllowedGroups) == 0 {
		return true
	}

	for _, allowedGroup := range s.info.AllowedGroups {
		if slices.Contains(groups, allowedGroup) {
			return true
		}
	}

	return false
}

func (s *SocialBase) retrieveRawJWTPayload(token any) ([]byte, error) {
	tokenString, ok := token.(string)
	if !ok {
		return nil, fmt.Errorf("token is not a string")
	}

	jwtRegexp := regexp.MustCompile("^([-_a-zA-Z0-9=]+)[.]([-_a-zA-Z0-9=]+)[.]([-_a-zA-Z0-9=]+)$")
	matched := jwtRegexp.FindStringSubmatch(tokenString)
	if matched == nil {
		return nil, fmt.Errorf("token is not in JWT format")
	}

	rawJSON, err := base64.RawURLEncoding.DecodeString(matched[2])
	if err != nil {
		return nil, fmt.Errorf("error base64 decoding token payload: %w", err)
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(matched[1])
	if err != nil {
		return nil, fmt.Errorf("error base64 decoding header: %w", err)
	}

	var header map[string]any
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, fmt.Errorf("error deserializing header: %w", err)
	}

	if compressionVal, exists := header["zip"]; exists {
		compression, ok := compressionVal.(string)
		if !ok {
			return nil, fmt.Errorf("unrecognized compression header: %v", compressionVal)
		}

		if compression != "DEF" {
			return nil, fmt.Errorf("unknown compression algorithm: %s", compression)
		}

		fr, err := zlib.NewReader(bytes.NewReader(rawJSON))
		if err != nil {
			return nil, fmt.Errorf("error creating zlib reader: %w", err)
		}
		defer func() {
			if err := fr.Close(); err != nil {
				s.log.Warn("Failed closing zlib reader", "error", err)
			}
		}()

		rawJSON, err = io.ReadAll(fr)
		if err != nil {
			return nil, fmt.Errorf("error decompressing payload: %w", err)
		}
	}

	return rawJSON, nil
}

// getJWKSCacheKeyPrefix returns the cache key prefix for the provider
func (s *SocialBase) getJWKSCacheKeyPrefix() string {
	return s.providerName + "_oauth_jwks-"
}

// getJWKSCacheKeyForURL returns a cache key for the given JWKS URL (prefix + hash of URL).
func (s *SocialBase) getJWKSCacheKeyForURL(jwkSetURL string) string {
	sum := sha256.Sum256([]byte(jwkSetURL))
	return s.getJWKSCacheKeyPrefix() + hex.EncodeToString(sum[:])
}

// retrieveJWKSFromCache retrieves JWKS from cache by cache key.
func (s *SocialBase) retrieveJWKSFromCache(ctx context.Context, cacheKey string) (*keySetJWKS, time.Duration, error) {
	logger := s.log.FromContext(ctx)
	if s.cache == nil {
		return &keySetJWKS{}, 0, nil
	}

	if val, err := s.cache.Get(ctx, cacheKey); err == nil {
		var jwks keySetJWKS
		err := json.Unmarshal(val, &jwks)
		logger.Debug("Retrieved cached key set", "cacheKey", cacheKey)
		return &jwks, 0, err
	}
	logger.Debug("Keyset not found in cache")

	return &keySetJWKS{}, 0, nil
}

// cacheJWKS caches the JWKS under the given cache key.
func (s *SocialBase) cacheJWKS(ctx context.Context, cacheKey string, jwks *keySetJWKS, cacheExpiration time.Duration) error {
	logger := s.log.FromContext(ctx)
	if s.cache == nil {
		return nil
	}

	var jsonBuf bytes.Buffer
	if err := json.NewEncoder(&jsonBuf).Encode(jwks); err != nil {
		return err
	}

	if err := s.cache.Set(ctx, cacheKey, jsonBuf.Bytes(), cacheExpiration); err != nil {
		logger.Warn("Failed to cache key set", "err", err)
	}

	return nil
}

const (
	defaultCacheExpiration = 5 * time.Minute
)

func getCacheExpiration(header string) time.Duration {
	if header == "" {
		return defaultCacheExpiration
	}

	// Cache-Control: public, max-age=14400 (or "max-age = 14400" with spaces)
	cacheControl := strings.SplitSeq(header, ",")
	for v := range cacheControl {
		if strings.Contains(v, "max-age") {
			parts := strings.Split(v, "=")
			if len(parts) == 2 {
				seconds, err := strconv.Atoi(strings.TrimSpace(parts[1]))
				if err != nil {
					return defaultCacheExpiration
				}
				return time.Duration(seconds) * time.Second
			}
		}
	}

	return defaultCacheExpiration
}

// retrieveJWKSFromURL retrieves JWKS from the configured URL
func (s *SocialBase) retrieveJWKSFromURL(ctx context.Context, client *http.Client, jwkSetURL string) (*keySetJWKS, time.Duration, error) {
	logger := s.log.FromContext(ctx)
	if jwkSetURL == "" {
		return nil, 0, fmt.Errorf("JWK Set URL is not configured")
	}

	resp, err := s.httpGet(ctx, client, jwkSetURL)
	if err != nil {
		return nil, 0, err
	}

	bytesReader := bytes.NewReader(resp.Body)
	var jwks keySetJWKS
	if err := json.NewDecoder(bytesReader).Decode(&jwks); err != nil {
		return nil, 0, err
	}

	cacheExpiration := getCacheExpiration(resp.Headers.Get("cache-control"))
	logger.Debug("Retrieved key set from URL", "url", jwkSetURL, "cacheExpiration", cacheExpiration)

	return &jwks, cacheExpiration, nil
}

// validateIDTokenSignatureWithURLs validates the JWT signature using JWKS from the given URLs.
// For each URL, the cache is checked first (keyed by hash of URL), then the URL is fetched if needed.
// Tries each URL in order until a key verifies the signature.
func (s *SocialBase) validateIDTokenSignatureWithURLs(ctx context.Context, client *http.Client, idTokenString string, jwkSetURLs []string) ([]byte, error) {
	logger := s.log.FromContext(ctx)
	parsedToken, err := jwt.ParseSigned(idTokenString, []jose.SignatureAlgorithm{
		jose.EdDSA, jose.HS256, jose.HS384, jose.HS512,
		jose.RS256, jose.RS384, jose.RS512,
		jose.ES256, jose.ES384, jose.ES512,
		jose.PS256, jose.PS384, jose.PS512,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to parse JWT token: %w", err)
	}

	if len(parsedToken.Headers) == 0 {
		return nil, fmt.Errorf("JWT token has no headers")
	}

	keyID := parsedToken.Headers[0].KeyID

	for _, jwkSetURL := range jwkSetURLs {
		if jwkSetURL == "" {
			continue
		}
		cacheKey := s.getJWKSCacheKeyForURL(jwkSetURL)

		// Try cache first for this URL
		keyset, expiry, err := s.retrieveJWKSFromCache(ctx, cacheKey)
		if err != nil {
			logger.Warn("Error retrieving JWKS from cache", "url", jwkSetURL, "error", err)
		}
		// If cache miss or empty, fetch from URL
		if keyset == nil || len(keyset.Keys) == 0 {
			keyset, expiry, err = s.retrieveJWKSFromURL(ctx, client, jwkSetURL)
			if err != nil {
				logger.Warn("Error retrieving JWKS from URL", "url", jwkSetURL, "error", err)
				continue
			}
		}

		keys := keyset.Key(keyID)
		for _, key := range keys {
			logger.Debug("Trying to verify token with key", "kid", key.KeyID)
			var claims map[string]any
			if err := parsedToken.Claims(key, &claims); err == nil {
				// Successfully verified, cache the keyset if we got it from URL (expiry > 0)
				if expiry != 0 {
					logger.Debug("Caching key set", "kid", key.KeyID, "expiry", expiry)
					if err := s.cacheJWKS(ctx, cacheKey, keyset, expiry); err != nil {
						logger.Warn("Failed to cache key set", "err", err)
					}
				}

				rawJSON, err := json.Marshal(claims)
				if err != nil {
					return nil, fmt.Errorf("failed to marshal verified claims: %w", err)
				}
				return rawJSON, nil
			}
			logger.Debug("Failed to verify token with key", "kid", key.KeyID, "err", err)
		}
	}

	return nil, fmt.Errorf("signing key not found for kid: %s", keyID)
}

// validateIDTokenSignature validates the JWT signature using JWKS from cache and the given URL,
// and rejects a token whose exp claim is missing or in the past.
func (s *SocialBase) validateIDTokenSignature(ctx context.Context, client *http.Client, idTokenString string, jwkSetURL string) ([]byte, error) {
	rawJSON, err := s.validateIDTokenSignatureWithURLs(ctx, client, idTokenString, []string{jwkSetURL})
	if err != nil {
		return nil, err
	}

	if err := validateIDTokenExpiry(rawJSON); err != nil {
		return nil, err
	}

	return rawJSON, nil
}

// validateIDTokenExpiry checks the exp claim of verified ID token claims against the current time,
// allowing for the default clock skew leeway of the JWT library.
func validateIDTokenExpiry(rawJSON []byte) error {
	var claims struct {
		Expiry *jwt.NumericDate `json:"exp"`
	}
	if err := json.Unmarshal(rawJSON, &claims); err != nil {
		return fmt.Errorf("failed to parse ID token exp claim: %w", err)
	}

	if claims.Expiry == nil {
		return errors.New("ID token has no exp claim")
	}

	if err := (jwt.Claims{Expiry: claims.Expiry}).Validate(jwt.Expected{Time: time.Now()}); err != nil {
		return fmt.Errorf("failed to validate ID token: %w", err)
	}

	return nil
}

// match grafana admin role and translate to org role and bool.
// treat the JSON search result to ensure correct casing.
func getRoleFromSearch(role string) (org.RoleType, bool) {
	if strings.EqualFold(role, social.RoleGrafanaAdmin) {
		return org.RoleAdmin, true
	}

	return org.RoleType(cases.Title(language.Und).String(role)), false
}

func validateInfo(info *social.OAuthInfo, oldInfo *social.OAuthInfo, requester identity.Requester) error {
	return validation.Validate(info, requester,
		validation.RequiredValidator(info.ClientId, "Client Id"),
		validation.AllowAssignGrafanaAdminValidator(info, oldInfo, requester),
		validation.SkipOrgRoleSyncAllowAssignGrafanaAdminValidator,
		validation.OrgAttributePathValidator(info, oldInfo, requester),
		validation.OrgMappingValidator(info, oldInfo, requester),
		validation.LoginPromptValidator,
	)
}
