package plugins

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
)

type permissionAccessControl struct{ accesscontrol.AccessControl }

func (permissionAccessControl) Evaluate(_ context.Context, user identity.Requester, evaluator accesscontrol.Evaluator) (bool, error) {
	return evaluator.Evaluate(user.GetPermissions()), nil
}

func TestStandaloneSettingsWriteAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name, scope     string
		enabled, exists bool
		want            int
	}{
		{"enable", "plugins:id:my-app", true, false, http.StatusOK},
		{"update", "plugins:id:my-app", true, true, http.StatusOK},
		{"disable", "plugins:id:my-app", false, true, http.StatusOK},
		{"other plugin", "plugins:id:other-app", true, false, http.StatusForbidden},
		{"no permissions", "", true, false, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "Bearer service-access-token", r.Header.Get("Authorization"))
				require.Empty(t, r.Header.Get("Cookie"))
				require.Empty(t, r.Header.Get("X-Grafana-Id"))
				calls = append(calls, r.Method+" "+r.URL.Path)
				if r.Method == http.MethodGet {
					if !tc.exists {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					_, _ = w.Write([]byte(`{"spec":{},"metadata":{"name":"instance"}}`))
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer backend.Close()
			target, err := url.Parse(backend.URL)
			require.NoError(t, err)
			serviceAPI := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(target)
				pr.Out.Header.Set("Authorization", "Bearer service-access-token")
				pr.Out.Header.Del("Cookie")
				pr.Out.Header.Del("X-Grafana-Id")
			}}
			caller := &identity.StaticRequester{OrgID: 1, Namespace: "default", Permissions: map[int64]map[string][]string{1: {pluginaccesscontrol.ActionWrite: {tc.scope}}}}
			checker := pluginaccesscontrol.NewSettingsWriteChecker(permissionAccessControl{})
			checked := false
			h := &Handler{
				API: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					require.Equal(t, metadataPath, r.URL.Path, "caller credentials must not reach settings storage")
					_, _ = w.Write([]byte(appMetadata))
				}),
				SettingsWriteChecker: func(ctx context.Context, user identity.Requester, id string) (authorizer.Decision, string, error) {
					checked = true
					require.Same(t, caller, user)
					require.Equal(t, "my-app", id)
					require.Equal(t, "default", request.NamespaceValue(ctx))
					info, ok := request.RequestInfoFrom(ctx)
					require.True(t, ok)
					require.Equal(t, "update", info.Verb)
					require.Equal(t, "plugins.grafana.app", info.APIGroup)
					require.Equal(t, "app", info.Resource)
					require.Equal(t, "my-app", info.Name)
					require.Equal(t, "default", info.Namespace)
					return checker(ctx, user, id)
				},
				SettingsWriteAPI: serviceAPI,
			}
			body := `{"enabled":false}`
			if tc.enabled {
				body = `{"enabled":true,"jsonData":{"value":"saved"}}`
			}
			r := httptest.NewRequest(http.MethodPost, "/api/plugins/my-app/settings", strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer caller-token")
			r.Header.Set("Cookie", "session=caller")
			r.Header.Set("X-Grafana-Id", "caller-id")
			r = r.WithContext(identity.WithRequester(r.Context(), caller))
			w := httptest.NewRecorder()
			h.Serve(w, r, "default", Call{PluginID: "my-app", Subresource: Settings})
			require.Equal(t, tc.want, w.Code, w.Body.String())
			require.True(t, checked)
			if tc.want == http.StatusForbidden {
				require.Empty(t, calls)
			} else if !tc.enabled {
				require.Equal(t, []string{"DELETE " + testSettingsPath}, calls)
			} else if tc.exists {
				require.Equal(t, []string{"GET " + testSettingsPath, "PUT " + testSettingsPath}, calls)
			} else {
				require.Equal(t, []string{"GET " + testSettingsPath, "POST " + strings.TrimSuffix(testSettingsPath, "/instance")}, calls)
			}
			require.Equal(t, "Bearer caller-token", r.Header.Get("Authorization"))
		})
	}
}

func TestSettingsWriteFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		authenticated, configured bool
		decision                  authorizer.Decision
		err                       error
		want                      int
	}{
		{name: "missing identity", want: http.StatusUnauthorized},
		{name: "missing write dependencies", authenticated: true, want: http.StatusServiceUnavailable},
		{name: "no opinion", authenticated: true, configured: true, decision: authorizer.DecisionNoOpinion, want: http.StatusForbidden},
		{name: "check failure", authenticated: true, configured: true, err: errors.New("authz unavailable"), want: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{API: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, metadataPath, r.URL.Path)
				_, _ = w.Write([]byte(appMetadata))
			})}
			if tc.configured {
				h.SettingsWriteChecker = func(context.Context, identity.Requester, string) (authorizer.Decision, string, error) {
					return tc.decision, "", tc.err
				}
				h.SettingsWriteAPI = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("unauthorized write") })
			}
			r := httptest.NewRequest(http.MethodPost, "/api/plugins/my-app/settings", strings.NewReader(`{"enabled":true}`))
			if tc.authenticated {
				r = r.WithContext(identity.WithRequester(r.Context(), &identity.StaticRequester{OrgID: 1}))
			}
			w := httptest.NewRecorder()
			h.Serve(w, r, "default", Call{PluginID: "my-app", Subresource: Settings})
			require.Equal(t, tc.want, w.Code, w.Body.String())
		})
	}
}
