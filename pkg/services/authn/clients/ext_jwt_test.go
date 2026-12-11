package clients

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authnlib "github.com/grafana/authlib/authn"
	claims "github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/authn"
	"github.com/grafana/grafana/pkg/services/login"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
)

type (
	idTokenClaims     = authnlib.Claims[authnlib.IDTokenClaims]
	accessTokenClaims = authnlib.Claims[authnlib.AccessTokenClaims]
)

var (
	validAccessTokenClaims = accessTokenClaims{
		Claims: jwt.Claims{
			Subject:  "access-policy:this-uid",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.AccessTokenClaims{
			Scopes:               []string{"profile", "groups"},
			DelegatedPermissions: []string{"dashboards:create", "folders:read", "datasources:explore", "datasources.insights:read"},
			Permissions:          []string{"fixed:folders:reader", "folders:read"},
			Namespace:            "default", // org ID of 1 is special and translates to default
		},
	}
	validIDTokenClaims = idTokenClaims{
		Claims: jwt.Claims{
			Subject:  "user:2",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.IDTokenClaims{
			AuthenticatedBy: login.ExtendedJWTModule,
			Namespace:       "default", // org ID of 1 is special and translates to default
		},
	}
	validIDTokenClaimsWithServiceAccount = idTokenClaims{
		Claims: jwt.Claims{
			Subject:  "service-account:3",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.IDTokenClaims{
			AuthenticatedBy: login.ExtendedJWTModule,
			Namespace:       "default", // org ID of 1 is special and translates to default
		},
	}
	validIDTokenClaimsWithRenderService = idTokenClaims{
		Claims: jwt.Claims{
			Subject:  "render:0",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.IDTokenClaims{
			AuthenticatedBy: login.ExtendedJWTModule,
			Namespace:       "default",
		},
	}
	validIDTokenClaimsWithAnonymous = idTokenClaims{
		Claims: jwt.Claims{
			Subject:  "anonymous:0",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.IDTokenClaims{
			AuthenticatedBy: login.ExtendedJWTModule,
			Namespace:       "default",
		},
	}
	validIDTokenClaimsWithStackSet = idTokenClaims{
		Claims: jwt.Claims{
			Subject:  "user:2",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.IDTokenClaims{
			AuthenticatedBy: login.ExtendedJWTModule,
			Namespace:       "stacks-1234",
		},
	}
	validIDTokenClaimsWithDeprecatedStackClaimSet = idTokenClaims{
		Claims: jwt.Claims{
			Subject:  "user:2",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.IDTokenClaims{
			AuthenticatedBy: login.ExtendedJWTModule,
			Namespace:       "stack-1234",
		},
	}
	validAccessTokenClaimsWithActor = accessTokenClaims{
		Claims: jwt.Claims{
			Subject:  "access-policy:this-uid",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.AccessTokenClaims{
			Namespace:            "default",
			DelegatedPermissions: []string{"dashboards:create", "folders:read", "datasources:explore", "datasources.insights:read"},
			Actor: &authnlib.ActorClaims{
				Subject: "user:2",
				IDTokenClaims: authnlib.IDTokenClaims{
					Identifier: "abc123uid",
					Type:       claims.TypeUser,
				},
			},
		},
	}
	validAccessTokenClaimsWithRenderActor = accessTokenClaims{
		Claims: jwt.Claims{
			Subject:  "access-policy:this-uid",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.AccessTokenClaims{
			Namespace:            "default",
			DelegatedPermissions: []string{"dashboards:read"},
			Actor: &authnlib.ActorClaims{
				Subject: "render:0",
				IDTokenClaims: authnlib.IDTokenClaims{
					Identifier: "0",
					Type:       claims.TypeRenderService,
					Role:       string(org.RoleAdmin),
				},
			},
		},
	}
	validAccessTokenClaimsWithAnonymousActor = accessTokenClaims{
		Claims: jwt.Claims{
			Subject:  "access-policy:this-uid",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.AccessTokenClaims{
			Namespace:            "default",
			DelegatedPermissions: []string{"dashboards:read"},
			Actor: &authnlib.ActorClaims{
				Subject: "anonymous:0",
				IDTokenClaims: authnlib.IDTokenClaims{
					Identifier: "0",
					Type:       claims.TypeAnonymous,
					Role:       string(org.RoleViewer),
				},
			},
		},
	}
	// validAccessTokenClaimsWithActorChain simulates a multi-hop OBO chain:
	// MT Query → MT Datasource (intermediate service) → HG Instance (this instance).
	// The user is the innermost actor; the intermediate service is the first-level actor.
	validAccessTokenClaimsWithActorChain = accessTokenClaims{
		Claims: jwt.Claims{
			Subject:  "access-policy:this-uid",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.AccessTokenClaims{
			Namespace:            "default",
			DelegatedPermissions: []string{"dashboards:create", "folders:read"},
			Actor: &authnlib.ActorClaims{
				Subject: "access-policy:intermediate-service",
				IDTokenClaims: authnlib.IDTokenClaims{
					Type: claims.TypeAccessPolicy,
				},
				Actor: &authnlib.ActorClaims{
					Subject: "user:2",
					IDTokenClaims: authnlib.IDTokenClaims{
						Identifier: "abc123uid",
						Type:       claims.TypeUser,
					},
				},
			},
		},
	}
	validAccessTokenClaimsWildcard = accessTokenClaims{
		Claims: jwt.Claims{
			Subject:  "access-policy:this-uid",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.AccessTokenClaims{
			Namespace: "*",
		},
	}
	validAccessTokenClaimsWithStackSet = accessTokenClaims{
		Claims: jwt.Claims{
			Subject:  "access-policy:this-uid",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.AccessTokenClaims{
			Namespace: "stacks-1234",
		},
	}
	validAccessTokenClaimsWithDeprecatedStackClaimSet = accessTokenClaims{
		Claims: jwt.Claims{
			Subject:  "access-policy:this-uid",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.AccessTokenClaims{
			Namespace: "stack-1234",
		},
	}
	invalidNamespaceIDTokenClaims = idTokenClaims{
		Claims: jwt.Claims{
			Subject:  "user:2",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.IDTokenClaims{
			AuthenticatedBy: login.ExtendedJWTModule,
			Namespace:       "org-2",
		},
	}
	invalidSubjectIDTokenClaims = idTokenClaims{
		Claims: jwt.Claims{
			Subject:  "api-key:2",
			Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
			IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
		},
		Rest: authnlib.IDTokenClaims{
			AuthenticatedBy: login.ExtendedJWTModule,
			Namespace:       "default",
		},
	}

	// generate ES256 key
	pk, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
)

var _ authnlib.Verifier[authnlib.IDTokenClaims] = (*mockIDVerifier)(nil)

type mockIDVerifier struct {
	Claims idTokenClaims
	Error  error
}

func (m *mockIDVerifier) Verify(ctx context.Context, token string) (*idTokenClaims, error) {
	return &m.Claims, m.Error
}

var _ authnlib.Verifier[authnlib.AccessTokenClaims] = (*mockVerifier)(nil)

type mockVerifier struct {
	Claims accessTokenClaims
	Error  error
}

func (m *mockVerifier) Verify(ctx context.Context, token string) (*accessTokenClaims, error) {
	return &m.Claims, m.Error
}

func TestExtendedJWT_Test(t *testing.T) {
	type testCase struct {
		name           string
		cfg            *setting.Cfg
		authHeaderFunc func() string
		want           bool
	}

	testCases := []testCase{
		{
			name: "should return false when extended jwt is disabled",
			cfg: &setting.Cfg{
				ExtJWTAuth: setting.ExtJWTSettings{
					Enabled: false,
					// A real signer, so the client does not trust local plugin tokens either.
					JWKSUrl: "https://auth.example.com/jwks",
				},
			},
			authHeaderFunc: func() string { return generateToken(t, validAccessTokenClaims, pk, jose.ES256) },
			want:           false,
		},
		{
			name:           "should return true when Authorization header contains Bearer prefix",
			authHeaderFunc: func() string { return "Bearer " + generateToken(t, validAccessTokenClaims, pk, jose.ES256) },
			want:           true,
		},
		{
			name:           "should return true when Authorization header only contains the token",
			authHeaderFunc: func() string { return generateToken(t, validAccessTokenClaims, pk, jose.ES256) },
			want:           true,
		},
		{
			name:           "should return false when Authorization header is empty",
			authHeaderFunc: func() string { return "" },
			want:           false,
		},
		{
			name:           "should return false when jwt.ParseSigned fails",
			authHeaderFunc: func() string { return "invalid token" },
			want:           false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			env := setupTestCtx(tc.cfg)

			validHTTPReq := &http.Request{
				Header: map[string][]string{
					"X-Access-Token": {tc.authHeaderFunc()},
				},
			}

			actual := env.s.Test(t.Context(), &authn.Request{
				HTTPRequest: validHTTPReq,
			})

			assert.Equal(t, tc.want, actual)
		})
	}
}

func TestExtendedJWT_Authenticate(t *testing.T) {
	type testCase struct {
		name        string
		cfg         *setting.Cfg // optional, only used when overriding the cfg provided by default test setup
		accessToken *accessTokenClaims
		idToken     *idTokenClaims
		orgID       int64
		want        *authn.Identity
		wantErr     error
	}
	testCases := []testCase{
		{
			name:        "should authenticate as service",
			accessToken: &validAccessTokenClaims,
			orgID:       1,
			want: &authn.Identity{
				ID:                "this-uid",
				UID:               "this-uid",
				Name:              "this-uid",
				Type:              claims.TypeAccessPolicy,
				OrgID:             1,
				AccessTokenClaims: &validAccessTokenClaims,
				Namespace:         "default",
				AuthenticatedBy:   login.ExtendedJWTModule,
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					SyncPermissions:        true,
					FetchPermissionsParams: authn.FetchPermissionsParams{Roles: []string{"fixed:folders:reader"}, AllowedActions: []string{"folders:read"}, K8s: []string{}}},
			},
		},
		{
			name:        "should authenticate as user via OBO (access token with Actor, no ID token)",
			accessToken: &validAccessTokenClaimsWithActor,
			orgID:       1,
			want: &authn.Identity{
				ID:                "2",
				UID:               "abc123uid",
				Type:              claims.TypeUser,
				OrgID:             1,
				AccessTokenClaims: &validAccessTokenClaimsWithActor,
				Namespace:         "default",
				AuthenticatedBy:   login.ExtendedJWTModule,
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					FetchSyncedUser: true,
					SyncPermissions: true,
					FetchPermissionsParams: authn.FetchPermissionsParams{
						RestrictedActions:    []string{"dashboards:create", "folders:read", "datasources:explore", "datasources.insights:read"},
						K8sRestrictedActions: []string{},
					},
				},
			},
		},
		{
			name:        "should authenticate as user via multi-hop OBO (access token with nested Actor chain, no ID token)",
			accessToken: &validAccessTokenClaimsWithActorChain,
			orgID:       1,
			want: &authn.Identity{
				ID:                "2",
				UID:               "abc123uid",
				Type:              claims.TypeUser,
				OrgID:             1,
				AccessTokenClaims: &validAccessTokenClaimsWithActorChain,
				Namespace:         "default",
				AuthenticatedBy:   login.ExtendedJWTModule,
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					FetchSyncedUser: true,
					SyncPermissions: true,
					FetchPermissionsParams: authn.FetchPermissionsParams{
						RestrictedActions:    []string{"dashboards:create", "folders:read"},
						K8sRestrictedActions: []string{},
					},
				},
			},
		},
		{
			name:        "should authenticate as render service via OBO",
			accessToken: &validAccessTokenClaimsWithRenderActor,
			orgID:       1,
			want: &authn.Identity{
				ID:                "0",
				UID:               "0",
				Type:              claims.TypeRenderService,
				OrgID:             1,
				OrgRoles:          map[int64]org.RoleType{1: org.RoleAdmin},
				AccessTokenClaims: &validAccessTokenClaimsWithRenderActor,
				Namespace:         "default",
				AuthenticatedBy:   login.ExtendedJWTModule,
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					SyncPermissions: true,
					FetchPermissionsParams: authn.FetchPermissionsParams{
						RestrictedActions:    []string{"dashboards:read"},
						K8sRestrictedActions: []string{},
					},
				},
			},
		},
		{
			name:        "should authenticate as anonymous via OBO with the configured anonymous role",
			accessToken: &validAccessTokenClaimsWithAnonymousActor,
			orgID:       1,
			cfg: &setting.Cfg{
				Anonymous: setting.AnonymousSettings{
					OrgRole: string(org.RoleEditor),
				},
			},
			want: &authn.Identity{
				ID:                "0",
				UID:               "0",
				Type:              claims.TypeAnonymous,
				OrgID:             1,
				OrgRoles:          map[int64]org.RoleType{1: org.RoleEditor},
				AccessTokenClaims: &validAccessTokenClaimsWithAnonymousActor,
				Namespace:         "default",
				AuthenticatedBy:   login.ExtendedJWTModule,
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					SyncPermissions: true,
					FetchPermissionsParams: authn.FetchPermissionsParams{
						RestrictedActions:    []string{"dashboards:read"},
						K8sRestrictedActions: []string{},
					},
				},
			},
		},
		{
			name:        "should authenticate as service using wildcard namespace",
			accessToken: &validAccessTokenClaimsWildcard,
			orgID:       1,
			want: &authn.Identity{
				ID:                "this-uid",
				UID:               "this-uid",
				Name:              "this-uid",
				Type:              claims.TypeAccessPolicy,
				OrgID:             1,
				AccessTokenClaims: &validAccessTokenClaimsWildcard,
				Namespace:         "*",
				AuthenticatedBy:   login.ExtendedJWTModule,
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					SyncPermissions: true,
				},
			},
		},
		{
			name:        "should authenticate as user",
			accessToken: &validAccessTokenClaims,
			idToken:     &validIDTokenClaims,
			orgID:       1,
			want: &authn.Identity{
				ID:                "2",
				Type:              claims.TypeUser,
				OrgID:             1,
				AccessTokenClaims: &validAccessTokenClaims,
				IDTokenClaims:     &validIDTokenClaims,
				Namespace:         "default",
				AuthenticatedBy:   login.ExtendedJWTModule,
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					FetchSyncedUser: true,
					SyncPermissions: true,
					FetchPermissionsParams: authn.FetchPermissionsParams{
						RestrictedActions: []string{"dashboards:create", "folders:read", "datasources:explore", "datasources.insights:read"}, K8sRestrictedActions: []string{},
					},
				},
			},
		},
		{
			name:        "should authenticate as service account",
			accessToken: &validAccessTokenClaims,
			idToken:     &validIDTokenClaimsWithServiceAccount,
			orgID:       1,
			want: &authn.Identity{
				ID:                "3",
				Type:              claims.TypeServiceAccount,
				OrgID:             1,
				AccessTokenClaims: &validAccessTokenClaims,
				IDTokenClaims:     &validIDTokenClaimsWithServiceAccount,
				Namespace:         "default",
				AuthenticatedBy:   login.ExtendedJWTModule,
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					FetchSyncedUser: true,
					SyncPermissions: true,
					FetchPermissionsParams: authn.FetchPermissionsParams{
						RestrictedActions: []string{"dashboards:create", "folders:read", "datasources:explore", "datasources.insights:read"}, K8sRestrictedActions: []string{},
					},
				},
			},
		},
		{
			name:        "should authenticate as render service",
			accessToken: &validAccessTokenClaims,
			idToken:     &validIDTokenClaimsWithRenderService,
			orgID:       1,
			want: &authn.Identity{
				ID:                "0",
				Type:              claims.TypeRenderService,
				OrgID:             1,
				AccessTokenClaims: &validAccessTokenClaims,
				IDTokenClaims:     &validIDTokenClaimsWithRenderService,
				Namespace:         "default",
				AuthenticatedBy:   login.ExtendedJWTModule,
				OrgRoles:          map[int64]org.RoleType{1: org.RoleAdmin},
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					FetchSyncedUser: false,
					SyncPermissions: true,
					FetchPermissionsParams: authn.FetchPermissionsParams{
						RestrictedActions: []string{"dashboards:create", "folders:read", "datasources:explore", "datasources.insights:read"}, K8sRestrictedActions: []string{},
					},
				},
			},
		},
		{
			name:        "should authenticate as anonymous",
			accessToken: &validAccessTokenClaims,
			idToken:     &validIDTokenClaimsWithAnonymous,
			orgID:       1,
			cfg: &setting.Cfg{
				Anonymous: setting.AnonymousSettings{
					OrgRole: string(org.RoleEditor),
				},
			},
			want: &authn.Identity{
				ID:                "0",
				Type:              claims.TypeAnonymous,
				OrgID:             1,
				AccessTokenClaims: &validAccessTokenClaims,
				IDTokenClaims:     &validIDTokenClaimsWithAnonymous,
				Namespace:         "default",
				OrgRoles:          map[int64]org.RoleType{1: org.RoleEditor},
				AuthenticatedBy:   login.ExtendedJWTModule,
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					FetchSyncedUser: false,
					SyncPermissions: true,
					FetchPermissionsParams: authn.FetchPermissionsParams{
						RestrictedActions: []string{"dashboards:create", "folders:read", "datasources:explore", "datasources.insights:read"}, K8sRestrictedActions: []string{},
					},
				},
			},
		},
		{
			name:        "should authenticate as user in the user namespace",
			accessToken: &validAccessTokenClaimsWildcard,
			idToken:     &validIDTokenClaims,
			orgID:       1,
			want: &authn.Identity{
				ID:                "2",
				Type:              claims.TypeUser,
				OrgID:             1,
				AccessTokenClaims: &validAccessTokenClaimsWildcard,
				IDTokenClaims:     &validIDTokenClaims,
				Namespace:         "default",
				AuthenticatedBy:   login.ExtendedJWTModule,
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					FetchSyncedUser:        true,
					SyncPermissions:        true,
					FetchPermissionsParams: authn.FetchPermissionsParams{RestrictedActions: []string{}, K8sRestrictedActions: []string{}},
				},
			},
		},
		{
			name:        "should authenticate as user using wildcard namespace for access token, setting allowed namespace to specific",
			accessToken: &validAccessTokenClaimsWildcard,
			idToken:     &validIDTokenClaimsWithStackSet,
			orgID:       1,
			cfg: &setting.Cfg{
				// default org set up by the authenticator is 1
				StackID: "1234",
				ExtJWTAuth: setting.ExtJWTSettings{
					Enabled:      true,
					ExpectIssuer: "http://localhost:3000",
				},
			},
			want: &authn.Identity{
				ID:                "2",
				Type:              claims.TypeUser,
				OrgID:             1,
				AccessTokenClaims: &validAccessTokenClaimsWildcard,
				IDTokenClaims:     &validIDTokenClaimsWithStackSet,
				Namespace:         "stacks-1234",
				AuthenticatedBy:   login.ExtendedJWTModule,
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					FetchSyncedUser:        true,
					SyncPermissions:        true,
					FetchPermissionsParams: authn.FetchPermissionsParams{RestrictedActions: []string{}, K8sRestrictedActions: []string{}},
				},
			},
		},
		{
			name:        "should authenticate as service using specific namespace claim in access token",
			accessToken: &validAccessTokenClaimsWithStackSet,
			orgID:       1,
			cfg: &setting.Cfg{
				// default org set up by the authenticator is 1
				StackID: "1234",
				ExtJWTAuth: setting.ExtJWTSettings{
					Enabled:      true,
					ExpectIssuer: "http://localhost:3000",
				},
			},
			want: &authn.Identity{
				ID:                "this-uid",
				UID:               "this-uid",
				Name:              "this-uid",
				Type:              claims.TypeAccessPolicy,
				OrgID:             1,
				AccessTokenClaims: &validAccessTokenClaimsWithStackSet,
				Namespace:         "stacks-1234",
				AuthenticatedBy:   login.ExtendedJWTModule,
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					SyncPermissions: true,
				},
			},
		},
		{
			name:        "should authenticate as service using specific deprecated namespace claim in access token",
			accessToken: &validAccessTokenClaimsWithDeprecatedStackClaimSet,
			orgID:       1,
			cfg: &setting.Cfg{
				// default org set up by the authenticator is 1
				StackID: "1234",
				ExtJWTAuth: setting.ExtJWTSettings{
					Enabled:      true,
					ExpectIssuer: "http://localhost:3000",
				},
			},
			wantErr: errExtJWTDisallowedNamespaceClaim,
		},
		{
			name:        "should NOT authenticate as user using specific deprecated namespace claim in access and id tokens",
			accessToken: &validAccessTokenClaimsWithDeprecatedStackClaimSet,
			idToken:     &validIDTokenClaimsWithDeprecatedStackClaimSet,
			orgID:       1,
			cfg: &setting.Cfg{
				// default org set up by the authenticator is 1
				StackID: "1234",
				ExtJWTAuth: setting.ExtJWTSettings{
					Enabled:      true,
					ExpectIssuer: "http://localhost:3000",
				},
			},
			wantErr: errExtJWTDisallowedNamespaceClaim,
		},
		{
			name:        "should authenticate as user using wildcard namespace for access token, setting allowed namespace to specific",
			accessToken: &validAccessTokenClaimsWildcard,
			idToken:     &validIDTokenClaimsWithStackSet,
			orgID:       1,
			cfg: &setting.Cfg{
				// default org set up by the authenticator is 1
				StackID: "1234",
				ExtJWTAuth: setting.ExtJWTSettings{
					Enabled:      true,
					ExpectIssuer: "http://localhost:3000",
				},
			},
			want: &authn.Identity{
				ID:                "2",
				Type:              claims.TypeUser,
				OrgID:             1,
				AccessTokenClaims: &validAccessTokenClaimsWildcard,
				IDTokenClaims:     &validIDTokenClaimsWithStackSet,
				Namespace:         "stacks-1234",
				AuthenticatedBy:   login.ExtendedJWTModule,
				AuthID:            "access-policy:this-uid",
				ClientParams: authn.ClientParams{
					FetchSyncedUser:        true,
					SyncPermissions:        true,
					FetchPermissionsParams: authn.FetchPermissionsParams{RestrictedActions: []string{}, K8sRestrictedActions: []string{}},
				},
			},
		},
		{
			name:        "should return error when id token has an invalid namespace",
			accessToken: &validAccessTokenClaims,
			idToken:     &invalidNamespaceIDTokenClaims,
			orgID:       1,
			wantErr:     errExtJWTDisallowedNamespaceClaim,
		},

		{
			name:        "should return error when id token subject is not tied to a user",
			accessToken: &validAccessTokenClaims,
			idToken:     &invalidSubjectIDTokenClaims,
			orgID:       1,
			wantErr:     errExtJWTInvalidSubject,
		},

		{
			name: "should return error when the subject is not an access-policy",
			accessToken: &accessTokenClaims{
				Claims: jwt.Claims{
					Issuer:   "http://localhost:3000",
					Subject:  "user:2",
					Audience: jwt.Audience{"http://localhost:3000"},
					ID:       "1234567890",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Permissions: []string{"fixed:folders:reader"},
					Namespace:   "default",
				},
			},
			orgID:   1,
			wantErr: errExtJWTInvalidSubject,
		},
		{
			name: "should return error when OBO access token has disallowed namespace",
			accessToken: &accessTokenClaims{
				Claims: jwt.Claims{
					Subject:  "access-policy:this-uid",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Namespace: "org-99",
					Actor: &authnlib.ActorClaims{
						Subject: "user:2",
						IDTokenClaims: authnlib.IDTokenClaims{
							Type: claims.TypeUser,
						},
					},
				},
			},
			orgID:   1,
			wantErr: errExtJWTDisallowedNamespaceClaim,
		},
		{
			name: "should return error when OBO access token subject is unparseable",
			accessToken: &accessTokenClaims{
				Claims: jwt.Claims{
					Subject:  "garbage",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Namespace: "default",
					Actor: &authnlib.ActorClaims{
						Subject: "user:2",
						IDTokenClaims: authnlib.IDTokenClaims{
							Type: claims.TypeUser,
						},
					},
				},
			},
			orgID:   1,
			wantErr: errExtJWTInvalidSubject,
		},
		{
			name: "should return error when OBO access token subject is not access-policy",
			accessToken: &accessTokenClaims{
				Claims: jwt.Claims{
					Subject:  "user:99",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Namespace: "default",
					Actor: &authnlib.ActorClaims{
						Subject: "user:2",
						IDTokenClaims: authnlib.IDTokenClaims{
							Type: claims.TypeUser,
						},
					},
				},
			},
			orgID:   1,
			wantErr: errExtJWTInvalid,
		},
		{
			name: "should return error when OBO actor has empty subject",
			accessToken: &accessTokenClaims{
				Claims: jwt.Claims{
					Subject:  "access-policy:this-uid",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Namespace: "default",
					Actor: &authnlib.ActorClaims{
						Subject: "",
						IDTokenClaims: authnlib.IDTokenClaims{
							Type: claims.TypeUser,
						},
					},
				},
			},
			orgID:   1,
			wantErr: errExtJWTInvalid,
		},
		{
			name: "should return error when OBO actor subject is unparseable",
			accessToken: &accessTokenClaims{
				Claims: jwt.Claims{
					Subject:  "access-policy:this-uid",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Namespace: "default",
					Actor: &authnlib.ActorClaims{
						Subject: "not-a-valid-type-id",
						IDTokenClaims: authnlib.IDTokenClaims{
							Type: claims.TypeUser,
						},
					},
				},
			},
			orgID:   1,
			wantErr: errExtJWTInvalid,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			env := setupTestCtx(tc.cfg)

			signedAccessToken := generateToken(t, *tc.accessToken, pk, jose.ES256)
			validHTTPReq := &http.Request{
				Header: map[string][]string{
					"X-Access-Token": {signedAccessToken},
				},
			}

			env.s.accessTokenVerifier = &mockVerifier{Claims: *tc.accessToken}
			if tc.idToken != nil {
				env.s.idTokenVerifier = &mockIDVerifier{Claims: *tc.idToken}
				validHTTPReq.Header.Add(ExtJWTAuthorizationHeaderName, generateIDToken(t, *tc.idToken, pk, jose.ES256))
			}

			id, err := env.s.Authenticate(t.Context(), &authn.Request{
				OrgID:       tc.orgID,
				HTTPRequest: validHTTPReq,
			})
			if tc.wantErr != nil {
				assert.ErrorIs(t, err, tc.wantErr)
				assert.Nil(t, id)
			} else {
				require.NoError(t, err)
				tc.want.AccessToken = signedAccessToken
				assert.EqualValues(t, tc.want, id, fmt.Sprintf("%+v", id))
			}
		})
	}
}

// TestExtendedJWT_authenticateAsUserViaOBO_defensive calls authenticateAsUserViaOBO
// directly to exercise error branches that are unreachable through Authenticate.
// When IsOnBehalfOfUser (authlib) is working correctly these scenarios are impossible:
// getIdentityActor only returns non-nil for user, service account, render and anonymous
// actors, so an actor with a disallowed type (e.g. TypeAPIKey) never enters the OBO path.
// These tests exist purely as a safety net against future changes in the authlib contract.
func TestExtendedJWT_authenticateAsUserViaOBO_defensive(t *testing.T) {
	env := setupTestCtx(nil)

	t.Run("should return error when OBO actor identity type is disallowed", func(t *testing.T) {
		token := accessTokenClaims{
			Claims: jwt.Claims{
				Subject:  "access-policy:this-uid",
				Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
				IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
			},
			Rest: authnlib.AccessTokenClaims{
				Namespace: "default",
				Actor: &authnlib.ActorClaims{
					Subject: "api-key:42",
					IDTokenClaims: authnlib.IDTokenClaims{
						Type: claims.TypeAPIKey,
					},
				},
			},
		}

		id, err := env.s.authenticateAsUserViaOBO(token, "signed-token", env.s.cfg.DefaultOrgID())
		assert.ErrorIs(t, err, errExtJWTInvalidSubject)
		assert.Nil(t, id)
	})
}

// https://datatracker.ietf.org/doc/html/rfc9068#name-data-structure
func TestVerifyRFC9068TokenFailureScenarios(t *testing.T) {
	type testCase struct {
		name             string
		payload          *accessTokenClaims
		idPayload        *idTokenClaims
		alg              jose.SignatureAlgorithm
		generateWrongTyp bool
	}

	testCases := []testCase{
		{
			name: "missing iss",
			payload: &accessTokenClaims{
				Claims: jwt.Claims{
					Subject:  "access-policy:this-uid",
					Audience: jwt.Audience{"http://localhost:3000"},
					ID:       "1234567890",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Scopes: []string{"profile", "groups"},
				},
			},
		},
		{
			name: "missing expiry",
			payload: &accessTokenClaims{
				Claims: jwt.Claims{
					Issuer:   "http://localhost:3000",
					Subject:  "access-policy:this-uid",
					Audience: jwt.Audience{"http://localhost:3000"},
					ID:       "1234567890",
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Scopes: []string{"profile", "groups"},
				},
			},
		},
		{
			name: "expired token",
			payload: &accessTokenClaims{
				Claims: jwt.Claims{
					Issuer:   "http://localhost:3000",
					Subject:  "access-policy:this-uid",
					Audience: jwt.Audience{"http://localhost:3000"},
					ID:       "1234567890",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Scopes: []string{"profile", "groups"},
				},
			},
		},
		{
			name: "missing aud",
			payload: &accessTokenClaims{
				Claims: jwt.Claims{
					Issuer:   "http://localhost:3000",
					Subject:  "access-policy:this-uid",
					ID:       "1234567890",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Scopes: []string{"profile", "groups"},
				},
			},
		},
		{
			name: "wrong aud",
			payload: &accessTokenClaims{
				Claims: jwt.Claims{
					Issuer:   "http://localhost:3000",
					Subject:  "access-policy:this-uid",
					Audience: jwt.Audience{"http://some-other-host:3000"},
					ID:       "1234567890",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Scopes: []string{"profile", "groups"},
				},
			},
		},
		{
			name:             "wrong typ",
			idPayload:        &validIDTokenClaims,
			generateWrongTyp: true,
		},
		{
			name: "missing sub",
			payload: &accessTokenClaims{
				Claims: jwt.Claims{
					Issuer:   "http://localhost:3000",
					Audience: jwt.Audience{"http://localhost:3000"},
					ID:       "1234567890",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Scopes: []string{"profile", "groups"},
				},
			},
		},
		{
			name: "missing iat",
			payload: &accessTokenClaims{
				Claims: jwt.Claims{
					Issuer:   "http://localhost:3000",
					Subject:  "access-policy:this-uid",
					Audience: jwt.Audience{"http://localhost:3000"},
					ID:       "1234567890",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Scopes: []string{"profile", "groups"},
				},
			},
		},
		{
			name: "iat later than current time",
			payload: &accessTokenClaims{
				Claims: jwt.Claims{
					Issuer:   "http://localhost:3000",
					Subject:  "access-policy:this-uid",
					Audience: jwt.Audience{"http://localhost:3000"},
					ID:       "1234567890",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 2, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Scopes: []string{"profile", "groups"},
				},
			},
		},
		{
			name: "unsupported alg",
			payload: &accessTokenClaims{
				Claims: jwt.Claims{
					Issuer:   "http://localhost:3000",
					Subject:  "access-policy:this-uid",
					Audience: jwt.Audience{"http://localhost:3000"},
					ID:       "1234567890",
					Expiry:   jwt.NewNumericDate(time.Date(2023, 5, 3, 0, 0, 0, 0, time.UTC)),
					IssuedAt: jwt.NewNumericDate(time.Date(2023, 5, 2, 0, 0, 0, 0, time.UTC)),
				},
				Rest: authnlib.AccessTokenClaims{
					Scopes: []string{"profile", "groups"},
				},
			},
			alg: jose.RS384,
		},
	}

	env := setupTestCtx(nil)

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.alg == "" {
				tc.alg = jose.ES256
			}

			var tokenToTest string
			if tc.generateWrongTyp {
				tokenToTest = generateIDToken(t, *tc.idPayload, pk, tc.alg)
			} else {
				tokenToTest = generateToken(t, *tc.payload, pk, tc.alg)
			}
			_, err := env.s.accessTokenVerifier.Verify(t.Context(), tokenToTest)
			require.Error(t, err)
		})
	}
}

func setupTestCtx(cfg *setting.Cfg) *testEnv {
	if cfg == nil {
		cfg = &setting.Cfg{
			// default org set up by the authenticator is 1
			ExtJWTAuth: setting.ExtJWTSettings{
				Enabled:      true,
				ExpectIssuer: "http://localhost:3000",
			},
		}
	}

	extJwtClient := ProvideExtendedJWT(cfg, tracing.InitializeTracerForTest())

	return &testEnv{
		s: extJwtClient,
	}
}

type testEnv struct {
	s *ExtendedJWT
}

func TestExtendedJWTConfiguredSignerGroupAudience(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	otherKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "default", Algorithm: string(jose.ES256), Use: "sig"}}}))
	}))
	t.Cleanup(server.Close)
	cfg := setting.NewCfg()
	cfg.ExtJWTAuth.JWKSUrl = server.URL
	cfg.ExtJWTAuth.Audiences = []string{"custom-grafana"}
	client := ProvideExtendedJWT(cfg, tracing.InitializeTracerForTest())

	for _, audience := range []string{"custom-grafana", "iam.grafana.app", "example-app", "example-aisdk-app", "github-datasource"} {
		for _, target := range []string{"/apis/iam.grafana.app/v0alpha1/whoami", "/apis/folder.grafana.app/v1/folders", "/apis", "/api/user", "/apis/example-app/v1", "/apis/example-aisdk-app/v1", "/apis/github-datasource/v1", "/apis/example-aisdk-app%2fv1", "/apis/example-aisdk-app/../github-datasource/v1", "/apis/iam.grafana.app/../folder.grafana.app/v1"} {
			t.Run(audience+target, func(t *testing.T) {
				payload := accessTokenClaims{
					Claims: jwt.Claims{Subject: "access-policy:policy-1", Audience: jwt.Audience{audience}, Expiry: jwt.NewNumericDate(time.Now().Add(time.Hour))},
					Rest:   authnlib.AccessTokenClaims{Namespace: "default"},
				}
				req := httptest.NewRequest(http.MethodGet, target, nil)
				req.Header.Set(ExtJWTAuthenticationHeaderName, generateToken(t, payload, key, jose.ES256))
				identity, err := client.Authenticate(t.Context(), &authn.Request{HTTPRequest: req})
				if audience == "custom-grafana" ||
					audience == "iam.grafana.app" && target == "/apis/iam.grafana.app/v0alpha1/whoami" ||
					audience == "example-app" && target == "/apis/example-app/v1" ||
					audience == "example-aisdk-app" && target == "/apis/example-aisdk-app/v1" ||
					audience == "github-datasource" && target == "/apis/github-datasource/v1" {
					require.NoError(t, err)
					require.Equal(t, "policy-1", identity.ID)
				} else {
					require.ErrorIs(t, err, authnlib.ErrInvalidAudience)
					require.Nil(t, identity)
				}
			})
		}
	}

	for _, name := range []string{"expired", "not yet valid", "invalid signature", "ID token", "invalid namespace"} {
		t.Run(name, func(t *testing.T) {
			payload := accessTokenClaims{
				Claims: jwt.Claims{Subject: "access-policy:policy-1", Audience: jwt.Audience{"iam.grafana.app"}, Expiry: jwt.NewNumericDate(time.Now().Add(time.Hour))},
				Rest:   authnlib.AccessTokenClaims{Namespace: "default"},
			}
			signingKey := key
			switch name {
			case "expired":
				payload.Expiry = jwt.NewNumericDate(time.Now().Add(-time.Hour))
			case "not yet valid":
				payload.NotBefore = jwt.NewNumericDate(time.Now().Add(time.Hour))
			case "invalid signature":
				signingKey = otherKey
			case "invalid namespace":
				payload.Rest.Namespace = "org-2"
			}
			token := generateToken(t, payload, signingKey, jose.ES256)
			if name == "ID token" {
				token = generateIDToken(t, idTokenClaims{Claims: payload.Claims}, key, jose.ES256)
			}
			req := httptest.NewRequest(http.MethodGet, "/apis/iam.grafana.app/v0alpha1/whoami", nil)
			req.Header.Set(ExtJWTAuthenticationHeaderName, token)
			identity, err := client.Authenticate(t.Context(), &authn.Request{HTTPRequest: req})
			require.Error(t, err)
			require.Nil(t, identity)
		})
	}
}

func generateToken(t *testing.T, payload accessTokenClaims, signingKey any, alg jose.SignatureAlgorithm) string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: signingKey}, &jose.SignerOptions{
		ExtraHeaders: map[jose.HeaderKey]any{
			jose.HeaderType: authnlib.TokenTypeAccess,
			"kid":           "default",
		}})
	if err != nil {
		// For incompatible algorithm/key combinations (like RS384 with ECDSA key),
		// return invalid token to test verification failure
		if alg == jose.RS384 {
			return "invalid.token"
		}
		require.NoError(t, err)
	}

	result, err := jwt.Signed(signer).Claims(payload).Serialize()
	require.NoError(t, err)
	return result
}

func generateIDToken(t *testing.T, payload idTokenClaims, signingKey any, alg jose.SignatureAlgorithm) string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: signingKey}, &jose.SignerOptions{
		ExtraHeaders: map[jose.HeaderKey]any{
			jose.HeaderType: authnlib.TokenTypeID,
			"kid":           "default",
		}})
	if err != nil {
		if alg == jose.RS384 {
			return "invalid.token"
		}
		require.NoError(t, err)
	}

	result, err := jwt.Signed(signer).Claims(payload).Serialize()
	require.NoError(t, err)
	return result
}
