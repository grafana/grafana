package libraryelements

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	clientrest "k8s.io/client-go/rest"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/libraryelements/model"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/log"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/folder/foldertest"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web"
)

type libraryPanelCheckClient struct {
	authlib.AccessClient
	check func(context.Context, authlib.AuthInfo, authlib.CheckRequest, string) (authlib.CheckResponse, error)
}

func (c libraryPanelCheckClient) Check(ctx context.Context, info authlib.AuthInfo, req authlib.CheckRequest, folder string) (authlib.CheckResponse, error) {
	return c.check(ctx, info, req, folder)
}

type libraryPanelRoundTripper func(*http.Request) (*http.Response, error)

func (f libraryPanelRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type libraryPanelRestConfigProvider struct {
	testDirectRestConfigProvider
	transport http.RoundTripper
}

func (p libraryPanelRestConfigProvider) GetDirectRestConfig(*contextmodel.ReqContext) *clientrest.Config {
	return &clientrest.Config{Host: "https://grafana.example", Transport: p.transport}
}

func TestGetK8sLibraryElementAuthorizesOriginalRequester(t *testing.T) {
	flag := featuremgmt.FlagLibraryelementsKubernetesLibraryPanels
	require.NoError(t, openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		flag: {Key: flag, DefaultVariant: "enabled", Variants: map[string]any{"enabled": true}},
	})))
	t.Cleanup(func() { _ = openfeature.SetProviderAndWait(openfeature.NoopProvider{}) })

	for _, tc := range []struct {
		name          string
		stackID       string
		namespace     string
		folderUID     string
		allowed       bool
		checkErr      error
		missingClient bool
		missingPanel  bool
		wantStatus    int
	}{
		{name: "allowed in org namespace", namespace: "org-7", folderUID: "folder-a", allowed: true, wantStatus: http.StatusOK},
		{name: "allowed in stack namespace", stackID: "42", namespace: "stacks-42", folderUID: "folder-a", allowed: true, wantStatus: http.StatusOK},
		{name: "root folder", namespace: "org-7", allowed: true, wantStatus: http.StatusOK},
		{name: "denied", namespace: "org-7", folderUID: "folder-a", wantStatus: http.StatusForbidden},
		{name: "check error fails closed", namespace: "org-7", folderUID: "folder-a", allowed: true, checkErr: errors.New("authz unavailable"), wantStatus: http.StatusInternalServerError},
		{name: "missing client fails closed", namespace: "org-7", missingClient: true, wantStatus: http.StatusInternalServerError},
		{name: "missing panel", namespace: "org-7", missingPanel: true, wantStatus: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.StackID = tc.stackID
			requester := &user.SignedInUser{UserID: 11, UserUID: "reader", OrgID: 7}
			req := httptest.NewRequest(http.MethodGet, "/api/library-elements/panel-a", nil)
			req = req.WithContext(identity.WithRequester(req.Context(), requester))
			req = web.SetURLParams(req, map[string]string{":uid": "panel-a"})
			recorder := httptest.NewRecorder()
			c := &contextmodel.ReqContext{
				Context:      &web.Context{Req: req, Resp: web.NewResponseWriter("", recorder)},
				SignedInUser: requester,
				Logger:       log.NewNopLogger(),
			}

			fetches, checks := 0, 0
			provider := libraryPanelRestConfigProvider{transport: libraryPanelRoundTripper(func(req *http.Request) (*http.Response, error) {
				fetches++
				require.True(t, identity.IsServiceIdentity(req.Context()))
				require.Equal(t, "/apis/dashboard.grafana.app/v0alpha1/namespaces/"+tc.namespace+"/librarypanels/panel-a", req.URL.Path)
				status := http.StatusOK
				body := `{"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"LibraryPanel","metadata":{"name":"panel-a","annotations":{"grafana.app/folder":"` + tc.folderUID + `"}},"spec":{"type":"text","title":"Secret panel","panelTitle":"Secret panel"}}`
				if tc.missingPanel {
					status = http.StatusNotFound
					body = `{"apiVersion":"v1","kind":"Status","status":"Failure","reason":"NotFound","code":404}`
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			})}
			var accessClient authlib.AccessClient
			if !tc.missingClient {
				accessClient = libraryPanelCheckClient{check: func(ctx context.Context, info authlib.AuthInfo, check authlib.CheckRequest, parent string) (authlib.CheckResponse, error) {
					checks++
					require.Equal(t, 1, fetches)
					require.False(t, identity.IsServiceIdentity(ctx))
					require.Same(t, requester, info)
					ctxRequester, err := identity.GetRequester(ctx)
					require.NoError(t, err)
					require.Same(t, requester, ctxRequester)
					require.Equal(t, authlib.CheckRequest{Verb: "get", Group: "dashboard.grafana.app", Resource: "librarypanels", Namespace: tc.namespace, Name: "panel-a"}, check)
					wantFolder := tc.folderUID
					if wantFolder == "" {
						wantFolder = ac.GeneralFolderUID
					}
					require.Equal(t, wantFolder, parent)
					return authlib.CheckResponse{Allowed: tc.allowed}, tc.checkErr
				}}
			}
			dashboardSvc := &dashboards.FakeDashboardService{}
			if tc.wantStatus == http.StatusOK {
				dashboardSvc.On("GetDashboardsByLibraryPanelUID", mock.Anything, "panel-a", int64(7)).Return([]*dashboards.DashboardRef{}, nil).Once()
			}
			service := &LibraryElementService{
				accessClient: accessClient,
				k8sHandler: newLibraryElementsK8sHandler(cfg, provider,
					&foldertest.FakeService{ExpectedFolder: &folder.Folder{UID: tc.folderUID, Title: "Folder"}}, nil, dashboardSvc),
			}

			require.Nil(t, service.getHandler(c))

			require.Equal(t, tc.wantStatus, recorder.Code, recorder.Body.String())
			require.Equal(t, 1, fetches)
			if tc.missingClient || tc.missingPanel {
				require.Zero(t, checks)
			} else {
				require.Equal(t, 1, checks)
			}
			if tc.wantStatus == http.StatusOK {
				var body struct {
					Result struct {
						UID string `json:"uid"`
					} `json:"result"`
				}
				require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
				require.Equal(t, "panel-a", body.Result.UID)
			} else {
				require.NotContains(t, recorder.Body.String(), "Secret panel")
			}
			dashboardSvc.AssertExpectations(t)
		})
	}
}

// The handler fixtures deliberately use in-memory grants that differ from their SQL user.
// This client double checks those grants; real RBAC inheritance is tested in the RBAC package.
func testLibraryPanelRBACClient(t *testing.T, accessControl ac.AccessControl) authlib.AccessClient {
	t.Helper()
	return libraryPanelCheckClient{check: func(ctx context.Context, info authlib.AuthInfo, req authlib.CheckRequest, parent string) (authlib.CheckResponse, error) {
		action, ok := map[string]string{"get": ActionLibraryPanelsRead, "update": ActionLibraryPanelsWrite, "delete": ActionLibraryPanelsDelete}[req.Verb]
		require.True(t, ok)
		require.Equal(t, "dashboard.grafana.app", req.Group)
		require.Equal(t, "librarypanels", req.Resource)
		allowed, err := accessControl.Evaluate(ctx, info.(identity.Requester), ac.EvalPermission(action, ScopeLibraryPanelsProvider.GetResourceScopeUID(req.Name), folder.ScopeFoldersProvider.GetResourceScopeUID(parent)))
		return authlib.CheckResponse{Allowed: allowed}, err
	}}
}

func TestAuthorizeLibraryPanelUIDChecksOriginalRequester(t *testing.T) {
	flag := featuremgmt.FlagLibraryelementsKubernetesLibraryPanels
	require.NoError(t, openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		flag: {Key: flag, DefaultVariant: "enabled", Variants: map[string]any{"enabled": true}},
	})))
	t.Cleanup(func() { _ = openfeature.SetProviderAndWait(openfeature.NoopProvider{}) })
	for _, verb := range []string{utils.VerbGet, utils.VerbUpdate, utils.VerbDelete} {
		for _, outcome := range []string{"allow", "deny", "error"} {
			t.Run(verb+"/"+outcome, func(t *testing.T) {
				cfg := setting.NewCfg()
				cfg.StackID = "42"
				requester := &user.SignedInUser{UserID: 11, UserUID: "reader", OrgID: 7}
				req := httptest.NewRequest(http.MethodGet, "/api/library-elements/panel-a", nil)
				req = req.WithContext(identity.WithRequester(req.Context(), requester))
				req = web.SetURLParams(req, map[string]string{":uid": "panel-a"})
				recorder := httptest.NewRecorder()
				c := &contextmodel.ReqContext{Context: &web.Context{Req: req, Resp: web.NewResponseWriter("", recorder)}, SignedInUser: requester, Logger: log.NewNopLogger()}
				checks := 0
				client := libraryPanelCheckClient{check: func(ctx context.Context, info authlib.AuthInfo, check authlib.CheckRequest, parent string) (authlib.CheckResponse, error) {
					checks++
					require.Same(t, requester, info)
					require.Equal(t, "stacks-42", check.Namespace)
					require.Equal(t, "librarypanels", check.Resource)
					require.Equal(t, "dashboard.grafana.app", check.Group)
					require.Equal(t, verb, check.Verb)
					require.Equal(t, "panel-a", check.Name)
					require.Equal(t, "folder-a", parent)
					if outcome == "error" {
						return authlib.CheckResponse{Allowed: true}, errors.New("unavailable")
					}
					return authlib.CheckResponse{Allowed: outcome == "allow"}, nil
				}}
				provider := libraryPanelRestConfigProvider{transport: libraryPanelRoundTripper(func(req *http.Request) (*http.Response, error) {
					require.True(t, identity.IsServiceIdentity(req.Context()))
					require.Equal(t, "/apis/dashboard.grafana.app/v0alpha1/namespaces/stacks-42/librarypanels/panel-a", req.URL.Path)
					return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"LibraryPanel","metadata":{"name":"panel-a","annotations":{"grafana.app/folder":"folder-a"}}}`))}, nil
				})}
				service := &LibraryElementService{Cfg: cfg, accessClient: client, k8sHandler: newLibraryElementsK8sHandler(cfg, provider, nil, nil, nil)}
				service.authorizeLibraryPanelUID(verb).(func(*contextmodel.ReqContext))(c)
				require.Equal(t, 1, checks)
				switch outcome {
				case "allow":
					require.False(t, c.Resp.Written())
				case "deny":
					require.Equal(t, 403, recorder.Code)
				case "error":
					require.Equal(t, 500, recorder.Code)
				}
			})
		}
	}
}

func TestFilterLibraryPanelsChecksEachStoredParent(t *testing.T) {
	requester := &user.SignedInUser{OrgID: 7}
	req := httptest.NewRequest(http.MethodGet, "/api/library-elements", nil)
	c := &contextmodel.ReqContext{Context: &web.Context{Req: req}, SignedInUser: requester}
	checked := []string{}
	service := &LibraryElementService{Cfg: setting.NewCfg(), log: log.NewNopLogger(), accessClient: libraryPanelCheckClient{check: func(ctx context.Context, info authlib.AuthInfo, req authlib.CheckRequest, parent string) (authlib.CheckResponse, error) {
		require.Same(t, requester, info)
		require.Equal(t, "org-7", req.Namespace)
		require.Equal(t, "get", req.Verb)
		checked = append(checked, req.Name)
		if req.Name == "root" {
			require.Equal(t, ac.GeneralFolderUID, parent)
		} else {
			require.Equal(t, "folder-a", parent)
		}
		if req.Name == "error" {
			return authlib.CheckResponse{}, errors.New("unavailable")
		}
		return authlib.CheckResponse{Allowed: req.Name != "denied"}, nil
	}}}
	result, err := service.filterLibraryPanelsByPermission(c, []model.LibraryElementDTO{{UID: "allowed", FolderUID: "folder-a"}, {UID: "denied", FolderUID: "folder-a"}, {UID: "error", FolderUID: "folder-a"}, {UID: "root"}})
	require.NoError(t, err)
	require.Equal(t, []string{"allowed", "denied", "error", "root"}, checked)
	require.Equal(t, []model.LibraryElementDTO{{UID: "allowed", FolderUID: "folder-a"}, {UID: "root"}}, result)
}

func TestK8sLibraryPanelListAuthorizesBeforePagination(t *testing.T) {
	for _, checkError := range []bool{false, true} {
		t.Run(map[bool]string{false: "filtered page", true: "authorization failure"}[checkError], func(t *testing.T) {
			requester := &user.SignedInUser{UserID: 11, UserUID: "reader", OrgID: 7}
			req := httptest.NewRequest(http.MethodGet, "/api/library-elements?perPage=1&page=2", nil)
			req = req.WithContext(identity.WithRequester(req.Context(), requester))
			recorder := httptest.NewRecorder()
			c := &contextmodel.ReqContext{Context: &web.Context{Req: req, Resp: web.NewResponseWriter("", recorder)}, SignedInUser: requester, Logger: log.NewNopLogger()}
			provider := libraryPanelRestConfigProvider{transport: libraryPanelRoundTripper(func(req *http.Request) (*http.Response, error) {
				require.Equal(t, "/apis/dashboard.grafana.app/v0alpha1/namespaces/org-7/librarypanels", req.URL.Path)
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"LibraryPanelList","items":[
     {"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"LibraryPanel","metadata":{"name":"hidden"},"spec":{"title":"A hidden","type":"text"}},
     {"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"LibraryPanel","metadata":{"name":"first"},"spec":{"title":"B first","type":"text"}},
     {"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"LibraryPanel","metadata":{"name":"second"},"spec":{"title":"C second","type":"text"}}
    ]}`))}, nil
			})}
			checks := 0
			client := libraryPanelCheckClient{check: func(ctx context.Context, info authlib.AuthInfo, req authlib.CheckRequest, parent string) (authlib.CheckResponse, error) {
				checks++
				require.Same(t, requester, info)
				require.Equal(t, "org-7", req.Namespace)
				require.Equal(t, ac.GeneralFolderUID, parent)
				if checkError {
					return authlib.CheckResponse{}, errors.New("unavailable")
				}
				return authlib.CheckResponse{Allowed: req.Name != "hidden"}, nil
			}}
			dashboardSvc := &dashboards.FakeDashboardService{}
			if !checkError {
				dashboardSvc.On("GetDashboardsByLibraryPanelUID", mock.Anything, "second", int64(7)).Return([]*dashboards.DashboardRef{}, nil).Once()
			}
			handler := newLibraryElementsK8sHandler(setting.NewCfg(), provider, nil, nil, dashboardSvc)
			handler.getAllK8sLibraryElements(c, model.SearchLibraryElementsQuery{PerPage: 1, Page: 2}, client)
			if checkError {
				require.Equal(t, 500, recorder.Code)
			} else {
				require.Equal(t, 200, recorder.Code, recorder.Body.String())
				var result model.LibraryElementSearchResponse
				require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result))
				require.Equal(t, int64(2), result.Result.TotalCount)
				require.Len(t, result.Result.Elements, 1)
				require.Equal(t, "second", result.Result.Elements[0].UID)
				require.Equal(t, 3, checks)
			}
			require.NotContains(t, recorder.Body.String(), "A hidden")
			dashboardSvc.AssertExpectations(t)
		})
	}
}
