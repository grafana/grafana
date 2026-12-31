package acimpl

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	authzv1 "github.com/grafana/authlib/authz/proto/v1"
	"github.com/open-feature/go-sdk/openfeature"
	promtest "github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/database"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	"github.com/grafana/grafana/pkg/services/apiserver"
	apiserveroptions "github.com/grafana/grafana/pkg/services/apiserver/options"
	"github.com/grafana/grafana/pkg/services/authz/rbac/legacypermissions"
	"github.com/grafana/grafana/pkg/services/contexthandler/ctxkey"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/licensing"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/services/user/userk8s"
	"github.com/grafana/grafana/pkg/setting"
)

type searchShadowDirectory struct {
	apiserver.DirectRestConfigProvider
	roundTrip func(*contextmodel.ReqContext, *http.Request) (*http.Response, error)
}

func (d searchShadowDirectory) GetDirectRestConfig(c *contextmodel.ReqContext) *rest.Config {
	return &rest.Config{Host: "https://iam.example.test", Transport: &apiserveroptions.RoundTripperFunc{
		Fn: func(req *http.Request) (*http.Response, error) { return d.roundTrip(c, req) },
	}}
}

func TestPermissionSearchShadowDetachedIAMDirectory(t *testing.T) {
	if !db.IsTestDbSQLite() {
		t.Skip("the local directory test uses SQLite")
	}
	enablePermissionSearchShadow(t)
	sql := db.NewTestStore(t)
	const namespace = "stacks-42"
	const idToken, accessToken = "fake-id-token", "fake-access-token"
	cfg := setting.NewCfg()
	cfg.StackID = "42"
	requester := &user.SignedInUser{
		OrgID: 1, Namespace: namespace, UserID: 5, UserUID: "caller",
		IDToken: idToken, AccessToken: accessToken,
		Permissions: map[int64]map[string][]string{1: {ac.ActionUsersPermissionsRead: {"users:id:3"}}},
	}
	const timeout = 5 * time.Second
	ctx, cancel := context.WithTimeout(identity.WithRequester(t.Context(), requester), timeout)
	defer cancel()
	eval := openfeature.NewEvaluationContext(namespace, map[string]any{"namespace": namespace})
	original := &contextmodel.ReqContext{SignedInUser: requester}
	ctx = ctxkey.Set(openfeature.ContextWithEvaluationContext(ctx, eval), original)

	release := make(chan struct{})
	var sawShadowLookup atomic.Bool
	directory := searchShadowDirectory{roundTrip: func(c *contextmodel.ReqContext, r *http.Request) (*http.Response, error) {
		if shadow.IsShadow(r.Context()) {
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			assert.NoError(t, r.Context().Err())
			assert.NotSame(t, original, c)
			sawShadowLookup.Store(true)
		}
		actual, err := identity.GetRequester(r.Context())
		if assert.NoError(t, err) {
			assert.Equal(t, idToken, actual.GetIDToken())
			assert.Equal(t, accessToken, actual.GetAccessToken())
		}
		assert.Equal(t, idToken, c.GetIDToken())
		assert.Equal(t, accessToken, c.GetAccessToken())
		assert.Equal(t, eval, openfeature.EvaluationContextFromContext(r.Context()))
		assert.False(t, identity.IsServiceIdentity(r.Context()))
		assert.Contains(t, r.URL.Path, "/namespaces/"+namespace+"/searchUsers")
		body := io.NopCloser(strings.NewReader(`{"hits":[{"internalId":3,"name":"target"}],"totalHits":1}`))
		return &http.Response{StatusCode: http.StatusOK, Body: body, Header: http.Header{"Content-Type": {"application/json"}}}, nil
	}}
	users := userk8s.NewUserK8sService(log.NewNopLogger(), cfg, directory, tracing.InitializeTracerForTest())
	migrated := &fakeZanzanaClient{listResp: &authzv1.ListResponse{Items: []string{"migrated-dashboard"}}}
	resolver := NewZanzanaPermissionResolver(migrated, users, nil, false)
	comparison, err := NewLegacyUserPermissionsSearchShadow(nil)
	require.NoError(t, err)
	catalog, actions, cache := legacypermissions.NewRoleCatalog(), resourcepermissions.NewActionSetService(), localcache.New(0, 0)
	loader := legacypermissions.NewLoader(sql, catalog, actions, cache, cfg, &licensing.OSSLicensingService{}, resolver)
	svc := &Service{
		cfg: cfg, store: database.ProvideService(sql), actionResolver: actions, cache: cache,
		log: log.NewNopLogger(), searchShadow: comparison, zanzanaResolver: resolver,
		legacyClient: legacypermissions.NewEmbeddedClient(loader, cfg),
	}

	got, err := svc.SearchUsersPermissions(ctx, requester, ac.SearchOptions{Action: "dashboards:read"})
	cancel()
	close(release)
	require.NoError(t, err)
	require.Equal(t, map[int64][]ac.Permission{3: {{Action: "dashboards:read", Scope: "dashboards:uid:migrated-dashboard"}}}, got)
	require.Eventually(t, func() bool {
		return promtest.ToFloat64(comparison.results.WithLabelValues(string(shadow.Match))) == 1
	}, timeout, 10*time.Millisecond)
	require.True(t, sawShadowLookup.Load())
}
