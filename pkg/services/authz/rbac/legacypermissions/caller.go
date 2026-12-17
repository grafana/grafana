package legacypermissions

import (
	"github.com/go-jose/go-jose/v4/jwt"
	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
)

// UserPermissionsGrant allows enumeration on the embedded client and on the
// remote server. The modern GetUserPermissions RPC checks the same grant.
const UserPermissionsGrant = "authz.grafana.app/userpermissions:get"

// LegacyPermissionCaller represents only the trusted in-process Grafana service,
// never the user whose permissions are being enumerated.
func LegacyPermissionCaller(namespace string) types.AuthInfo {
	return authnlib.NewAccessTokenAuthInfo(authnlib.Claims[authnlib.AccessTokenClaims]{
		Claims: jwt.Claims{Subject: "access-policy:embedded-grafana"},
		Rest:   authnlib.AccessTokenClaims{Namespace: namespace, Permissions: []string{UserPermissionsGrant}},
	})
}

const LegacyUserPermissionsSearchGrant = "authz.grafana.app/legacyuserpermissions:search"

func LegacySearchPermissionCaller(namespace string) types.AuthInfo {
	return authnlib.NewAccessTokenAuthInfo(authnlib.Claims[authnlib.AccessTokenClaims]{
		Claims: jwt.Claims{Subject: "access-policy:embedded-grafana"},
		Rest:   authnlib.AccessTokenClaims{Namespace: namespace, Permissions: []string{LegacyUserPermissionsSearchGrant}},
	})
}
