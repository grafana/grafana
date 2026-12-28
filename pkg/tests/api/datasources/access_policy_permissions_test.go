package datasources

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4/jwt"
	authnlib "github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/api/dtos"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationDataSourceAccessPolicyPermissions(t *testing.T) {
	testinfra.RunWithFeatureToggle(t, featuremgmt.FlagAuthzUseLegacyCheck, testIntegrationDataSourceAccessPolicyPermissions)
}

func testIntegrationDataSourceAccessPolicyPermissions(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	sign := setupExtendedJWT(t)
	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{DisableAnonymous: true})
	env := helper.GetEnv()
	target := createResolverDataSource(t, &env, "policy-target", "Policy target", helper.Org1.OrgID)
	other := createResolverDataSource(t, &env, "policy-other", "Policy other", helper.Org1.OrgID)

	// There is no stored user for this policy: authentication must derive its grants from the signed token.
	for _, namespace := range []string{helper.Namespacer(helper.Org1.OrgID), "*"} {
		t.Run("standalone access policy/"+namespace, func(t *testing.T) {
			for _, tc := range []struct {
				name        string
				permissions []string
				wantStatus  int
			}{
				{name: "read action", permissions: []string{datasources.ActionRead}, wantStatus: http.StatusOK},
				{name: "reader role", permissions: []string{"fixed:datasources:reader"}, wantStatus: http.StatusOK},
				{name: "Kubernetes read grant", permissions: []string{"datasource.grafana.app/datasources:get"}, wantStatus: http.StatusOK},
				{name: "Kubernetes query grant does not grant read", permissions: []string{"query.grafana.app/query:create"}, wantStatus: http.StatusForbidden},
				{name: "query does not grant read", permissions: []string{datasources.ActionQuery}, wantStatus: http.StatusForbidden},
				{name: "no permissions", wantStatus: http.StatusForbidden},
			} {
				t.Run(tc.name, func(t *testing.T) {
					claims := authnlib.Claims[authnlib.AccessTokenClaims]{
						Claims: jwt.Claims{
							Subject: "access-policy:standalone-test", Audience: jwt.Audience{"grafana"},
							IssuedAt: jwt.NewNumericDate(time.Now()), Expiry: jwt.NewNumericDate(time.Now().Add(time.Hour)),
						},
						Rest: authnlib.AccessTokenClaims{Namespace: namespace, Permissions: tc.permissions},
					}
					headers := map[string]string{"X-Access-Token": sign(authnlib.TokenTypeAccess, claims)}
					for _, ds := range []*datasources.DataSource{target, other} {
						for _, path := range []string{"/api/datasources/uid/" + ds.UID, "/api/datasources/name/" + url.PathEscape(ds.Name)} {
							response := apis.DoRequest(helper, apis.RequestParams{Path: path, Headers: headers}, &dtos.DataSource{})
							require.Equal(t, tc.wantStatus, response.Response.StatusCode, "%s: %s", path, response.Body)
							if tc.wantStatus == http.StatusOK {
								require.Equal(t, ds.UID, response.Result.UID)
							}
						}
					}
				})
			}
		})
	}
}
