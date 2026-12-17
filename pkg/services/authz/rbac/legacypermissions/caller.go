package legacypermissions

import (
	"github.com/go-jose/go-jose/v4/jwt"
	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
)

const LegacyUserPermissionsSearchGrant = "authz.grafana.app/legacyuserpermissions:search"

func LegacySearchPermissionCaller(namespace string) types.AuthInfo {
	return authnlib.NewAccessTokenAuthInfo(authnlib.Claims[authnlib.AccessTokenClaims]{
		Claims: jwt.Claims{Subject: "access-policy:embedded-grafana"},
		Rest:   authnlib.AccessTokenClaims{Namespace: namespace, Permissions: []string{LegacyUserPermissionsSearchGrant}},
	})
}
