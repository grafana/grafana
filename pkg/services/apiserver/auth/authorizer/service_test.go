package authorizer

import (
	"testing"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

func TestServiceAuthorizerSubresourceGrants(t *testing.T) {
	for _, tc := range []struct {
		name        string
		permission  string
		subresource string
		delegated   bool
		allowed     bool
	}{
		{
			name:       "parent grant allows parent",
			permission: "example.grafana.app/widgets:get",
			allowed:    true,
		},
		{
			name:        "parent grant allows status during migration",
			permission:  "example.grafana.app/widgets:get",
			subresource: "status",
			allowed:     true,
		},
		{
			name:        "sibling grant does not allow status",
			permission:  "example.grafana.app/widgets/other:get",
			subresource: "status",
		},
		{
			name:        "status grant allows status",
			permission:  "example.grafana.app/widgets/status:get",
			subresource: "status",
			allowed:     true,
		},
		{
			name:       "status grant does not allow parent",
			permission: "example.grafana.app/widgets/status:get",
		},
		{
			name:        "group grant allows status",
			permission:  "example.grafana.app:get",
			subresource: "status",
			allowed:     true,
		},
		{
			name:        "delegated parent grant allows status during migration",
			permission:  "example.grafana.app/widgets:get",
			subresource: "status",
			delegated:   true,
			allowed:     true,
		},
		{
			name:        "delegated status grant allows status",
			permission:  "example.grafana.app/widgets/status:get",
			subresource: "status",
			delegated:   true,
			allowed:     true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &identity.StaticRequester{
				Type: types.TypeAccessPolicy,
				AccessTokenClaims: &authn.Claims[authn.AccessTokenClaims]{
					Rest: authn.AccessTokenClaims{Permissions: []string{tc.permission}},
				},
			}
			if tc.delegated {
				caller.Type = types.TypeUser
				caller.AccessTokenClaims.Rest.Permissions = nil
				caller.AccessTokenClaims.Rest.DelegatedPermissions = []string{tc.permission}
			}
			decision, _, err := NewServiceAuthorizer().Authorize(types.WithAuthInfo(t.Context(), caller), authorizer.AttributesRecord{
				ResourceRequest: true,
				APIGroup:        "example.grafana.app",
				Resource:        "widgets",
				Subresource:     tc.subresource,
				Verb:            "get",
			})
			require.NoError(t, err)
			require.Equal(t, tc.allowed, decision == authorizer.DecisionAllow)
		})
	}
}
