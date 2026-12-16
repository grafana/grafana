package provisioning

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/ini.v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"

	apisprovisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	"github.com/grafana/grafana/pkg/router/routertest"
	"github.com/grafana/grafana/pkg/setting"
)

func TestConnectionFactoryUsesConfiguredTypes(t *testing.T) {
	configuredType := apisprovisioning.ConnectionType("configured")
	extras := make([]connection.Extra, 0, 2)
	for _, connectionType := range []apisprovisioning.ConnectionType{
		apisprovisioning.GithubConnectionType,
		configuredType,
	} {
		extra := connection.NewMockExtra(t)
		extra.On("Type").Return(connectionType)
		extras = append(extras, extra)
	}

	cfg := ProvisioningRunner{
		Runtime:          testRuntime(&setting.Cfg{ProvisioningConnectionTypes: []string{string(configuredType)}}),
		connectionExtras: extras,
	}
	factory, err := cfg.ConnectionFactory()
	require.NoError(t, err)
	require.ElementsMatch(t, []apisprovisioning.ConnectionType{configuredType}, factory.Types())
}

func TestConnectionFactoryEnablesAllRegisteredTypesByDefault(t *testing.T) {
	registeredTypes := []apisprovisioning.ConnectionType{
		apisprovisioning.GithubConnectionType,
		apisprovisioning.GithubEnterpriseConnectionType,
		apisprovisioning.GithubOAuthConnectionType,
		apisprovisioning.GithubEnterpriseOAuthConnectionType,
		apisprovisioning.BitbucketOAuthConnectionType,
		apisprovisioning.GitlabOAuthConnectionType,
		apisprovisioning.GitOAuthConnectionType,
	}
	extras := make([]connection.Extra, 0, len(registeredTypes))
	for _, connectionType := range registeredTypes {
		extra := connection.NewMockExtra(t)
		extra.On("Type").Return(connectionType)
		extras = append(extras, extra)
	}

	cfg := ProvisioningRunner{
		Runtime:          testRuntime(&setting.Cfg{}),
		connectionExtras: extras,
	}
	factory, err := cfg.ConnectionFactory()
	require.NoError(t, err)
	require.ElementsMatch(t, registeredTypes, factory.Types())
}

// The keys-only re-list posts to a route the typed clientset has no method for, so
// it uses ProvisioningRESTClient. That client has to carry the same exchanged
// access token as every other call the operator makes, or it authenticates as
// nobody on a real cluster. Asserted end to end through a stub signer.
func TestProvisioningRESTClientCarriesTheExchangedToken(t *testing.T) {
	signer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// authlib wraps the token in a data envelope.
		_, _ = w.Write([]byte(`{"data":{"token":"exchanged-access-token"}}`))
	}))
	t.Cleanup(signer.Close)

	var gotAuth, gotPath string
	apiserver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("X-Access-Token")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"apiVersion":"storage.grafana.app/v0alpha1","kind":"ListKeyResponse","resourceVersion":"1","items":[]}`))
	}))
	t.Cleanup(apiserver.Close)

	raw := ini.Empty()
	grpcSec, err := raw.NewSection("grpc_client_authentication")
	require.NoError(t, err)
	_, err = grpcSec.NewKey("token", "operator-token")
	require.NoError(t, err)
	_, err = grpcSec.NewKey("token_exchange_url", signer.URL)
	require.NoError(t, err)
	operatorSec, err := raw.NewSection("operator")
	require.NoError(t, err)
	_, err = operatorSec.NewKey("router_url", apiserver.URL)
	require.NoError(t, err)

	cfg := &ProvisioningRunner{Runtime: testRuntime(&setting.Cfg{Raw: raw})}

	client, err := cfg.ProvisioningRESTClient()
	require.NoError(t, err)

	_, err = client.Post().AbsPath("/apis", apisprovisioning.GROUP, apisprovisioning.VERSION, "connections", "list-keys").
		Body([]byte(`{}`)).DoRaw(t.Context())
	require.NoError(t, err)

	assert.Equal(t, "Bearer exchanged-access-token", gotAuth,
		"the REST client must send the exchanged token, as the clientset's transport does")
	assert.Equal(t, "/apis/provisioning.grafana.app/v0alpha1/connections/list-keys", gotPath)
}

// The router publishes the app manifests and serves every group. The manifests request carries a
// token for the router's discovery group and each resource request a token for its own group.
func TestClientsServeManifestKindsFromTheRouter(t *testing.T) {
	router := routertest.NewServer(t, map[string]string{
		"/apis/discovery/v1alpha2/manifests":                          `{"apiVersion":"apps.grafana.app/v1alpha2","kind":"AppManifestList","items":[{"apiVersion":"apps.grafana.app/v1alpha2","kind":"AppManifest","metadata":{"name":"example"},"spec":{"appName":"example","group":"example.ext.grafana.app","versions":[{"name":"v1","served":true,"kinds":[{"kind":"Widget","scope":"Namespaced","extensions":{"provisioning":{"enabled":true}}}]}]}}]}`,
		"/apis/" + stubRouterGroup + "/v1":                            `{"kind":"APIResourceList","apiVersion":"v1","groupVersion":"example.ext.grafana.app/v1","resources":[{"name":"widgets","namespaced":true,"kind":"Widget","verbs":["get","list"]}]}`,
		"/apis/" + stubRouterGroup + "/v1/namespaces/default/widgets": `{"apiVersion":"example.ext.grafana.app/v1","kind":"WidgetList","items":[]}`,
	})
	cfg := newClientsConfig(t, newStubSigner(t).URL, map[string]string{"router_url": router.URL})

	factory, err := cfg.ClientFactory()
	require.NoError(t, err)
	require.NoError(t, services.StartAndAwaitRunning(t.Context(), cfg.manifestWatcher))
	t.Cleanup(cfg.manifestWatcher.StopAsync)

	clients, err := factory.Clients(t.Context(), "default")
	require.NoError(t, err)
	widget := schema.GroupVersionKind{Group: stubRouterGroup, Version: "v1", Kind: "Widget"}
	require.True(t, slices.ContainsFunc(clients.SupportedResources(), func(supported resources.SupportedResource) bool {
		return supported.GroupKind == widget.GroupKind() && supported.IsFolderScoped()
	}), "the manifest registers Widget as folder-scoped")

	client, _, err := clients.ForKind(t.Context(), widget)
	require.NoError(t, err)
	_, err = client.List(t.Context(), metav1.ListOptions{})
	require.NoError(t, err)

	require.Equal(t, "Bearer token-for-discovery", router.AccessToken("/apis/discovery/v1alpha2/manifests"))
	require.Equal(t, "Bearer token-for-"+stubRouterGroup, router.AccessToken("/apis/"+stubRouterGroup+"/v1/namespaces/default/widgets"))
}

func TestClientsUseTheRouterForDashboards(t *testing.T) {
	dashboards := "/apis/dashboard.grafana.app/v1/namespaces/default/dashboards"
	router := routertest.NewServer(t, map[string]string{
		"/api":                           `{"kind":"APIVersions","versions":[]}`,
		"/apis":                          `{"kind":"APIGroupList","apiVersion":"v1","groups":[{"name":"dashboard.grafana.app","versions":[{"groupVersion":"dashboard.grafana.app/v1","version":"v1"}],"preferredVersion":{"groupVersion":"dashboard.grafana.app/v1","version":"v1"}}]}`,
		"/apis/dashboard.grafana.app/v1": `{"kind":"APIResourceList","apiVersion":"v1","groupVersion":"dashboard.grafana.app/v1","resources":[{"name":"dashboards","namespaced":true,"kind":"Dashboard","verbs":["list"]}]}`,
		dashboards:                       `{"apiVersion":"dashboard.grafana.app/v1","kind":"DashboardList","items":[]}`,
	})
	cfg := newClientsConfig(t, newStubSigner(t).URL, map[string]string{"router_url": router.URL})

	factory, err := cfg.ClientFactory()
	require.NoError(t, err)
	clients, err := factory.Clients(t.Context(), "default")
	require.NoError(t, err)
	client, _, err := clients.ForKind(t.Context(), resources.DashboardResource.GroupVersion().WithKind("Dashboard"))
	require.NoError(t, err)
	_, err = client.List(t.Context(), metav1.ListOptions{})
	require.NoError(t, err)

	require.Equal(t, "Bearer token-for-dashboard.grafana.app", router.AccessToken(dashboards))

	_, _, err = clients.ForKind(t.Context(), schema.GroupVersionKind{Group: resources.DashboardResource.Group, Kind: "Dashboard"})
	require.NoError(t, err)
	require.Equal(t, "Bearer token-for-discovery", router.AccessToken("/apis"), "root discovery names no group, so it uses the discovery audience")
}

func TestClientsRequireTheRouter(t *testing.T) {
	cfg := newClientsConfig(t, newStubSigner(t).URL, nil)

	_, err := cfg.ClientFactory()
	require.ErrorContains(t, err, "router_url is required")
}

// The provisioning clientset and the setting service send their requests through the router,
// with a token for the group of each request.
func TestEveryClientUsesTheRouter(t *testing.T) {
	repositories := "/apis/provisioning.grafana.app/v0alpha1/namespaces/default/repositories"
	settings := "/apis/setting.grafana.app/v1/namespaces/default/settings"
	router := routertest.NewServer(t, map[string]string{
		repositories: `{"apiVersion":"provisioning.grafana.app/v0alpha1","kind":"RepositoryList","items":[]}`,
		settings:     `{"apiVersion":"setting.grafana.app/v1","kind":"SettingList","metadata":{},"items":[]}`,
	})
	cfg := newClientsConfig(t, newStubSigner(t).URL, map[string]string{"router_url": router.URL})

	provisioningClient, err := cfg.ProvisioningClient()
	require.NoError(t, err)
	_, err = provisioningClient.ProvisioningV0alpha1().Repositories("default").List(t.Context(), metav1.ListOptions{})
	require.NoError(t, err)
	settingService, err := cfg.SettingService()
	require.NoError(t, err)
	_, err = settingService.ListAsIni(request.WithNamespace(t.Context(), "default"), metav1.LabelSelector{})
	require.NoError(t, err)

	require.Equal(t, "Bearer token-for-"+apisprovisioning.GROUP, router.AccessToken(repositories))
	require.Equal(t, "Bearer token-for-setting.grafana.app", router.AccessToken(settings))
}

func TestClientsAcceptTheOldRouterKey(t *testing.T) {
	for name, operator := range map[string]func(routerURL string) map[string]string{
		"aggregated_server_url only": func(routerURL string) map[string]string {
			return map[string]string{"aggregated_server_url": routerURL}
		},
		"router_url wins": func(routerURL string) map[string]string {
			return map[string]string{"router_url": routerURL, "aggregated_server_url": "http://127.0.0.1:1"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			repositories := "/apis/provisioning.grafana.app/v0alpha1/namespaces/default/repositories"
			settings := "/apis/setting.grafana.app/v1/namespaces/default/settings"
			dashboards := "/apis/dashboard.grafana.app/v1/namespaces/default/dashboards"
			router := routertest.NewServer(t, map[string]string{
				"/api":                           `{"kind":"APIVersions","versions":[]}`,
				"/apis":                          `{"kind":"APIGroupList","apiVersion":"v1","groups":[{"name":"dashboard.grafana.app","versions":[{"groupVersion":"dashboard.grafana.app/v1","version":"v1"}],"preferredVersion":{"groupVersion":"dashboard.grafana.app/v1","version":"v1"}}]}`,
				"/apis/dashboard.grafana.app/v1": `{"kind":"APIResourceList","apiVersion":"v1","groupVersion":"dashboard.grafana.app/v1","resources":[{"name":"dashboards","namespaced":true,"kind":"Dashboard","verbs":["list"]}]}`,
				dashboards:                       `{"apiVersion":"dashboard.grafana.app/v1","kind":"DashboardList","items":[]}`,
				repositories:                     `{"apiVersion":"provisioning.grafana.app/v0alpha1","kind":"RepositoryList","items":[]}`,
				settings:                         `{"apiVersion":"setting.grafana.app/v1","kind":"SettingList","metadata":{},"items":[]}`,
			})
			cfg := newClientsConfig(t, newStubSigner(t).URL, operator(router.URL))

			provisioningClient, err := cfg.ProvisioningClient()
			require.NoError(t, err)
			_, err = provisioningClient.ProvisioningV0alpha1().Repositories("default").List(t.Context(), metav1.ListOptions{})
			require.NoError(t, err)
			settingService, err := cfg.SettingService()
			require.NoError(t, err)
			_, err = settingService.ListAsIni(request.WithNamespace(t.Context(), "default"), metav1.LabelSelector{})
			require.NoError(t, err)
			factory, err := cfg.ClientFactory()
			require.NoError(t, err)
			clients, err := factory.Clients(t.Context(), "default")
			require.NoError(t, err)
			client, _, err := clients.ForKind(t.Context(), resources.DashboardResource.GroupVersion().WithKind("Dashboard"))
			require.NoError(t, err)
			_, err = client.List(t.Context(), metav1.ListOptions{})
			require.NoError(t, err)

			require.Equal(t, "Bearer token-for-"+apisprovisioning.GROUP, router.AccessToken(repositories))
			require.Equal(t, "Bearer token-for-setting.grafana.app", router.AccessToken(settings))
			require.Equal(t, "Bearer token-for-dashboard.grafana.app", router.AccessToken(dashboards))
		})
	}
}

// Building the REST client fails rather than returning a nil lister, which
// would silently fall back to the full-object re-list.
func TestProvisioningKeysListerRequiresARESTClient(t *testing.T) {
	cfg := &ProvisioningRunner{Runtime: testRuntime(&setting.Cfg{Raw: ini.Empty()})}

	_, err := cfg.ProvisioningKeysLister(apisprovisioning.RepositoryResourceInfo.GroupVersionResource())
	require.Error(t, err)
}

func TestProvisioningRunnerResourceLister(t *testing.T) {
	newConfig := func() *ProvisioningRunner {
		cfg := setting.NewCfg()
		cfg.ProvisioningResources = []string{"folder.grafana.app/Folder:folder"}
		return &ProvisioningRunner{
			Runtime: testRuntime(cfg),
			clients: resources.NewMockClientFactory(t),
		}
	}

	t.Run("reads the provisioning API server", func(t *testing.T) {
		c := newConfig()
		for section, keys := range map[string]map[string]string{
			"grpc_client_authentication": {"token": "t", "token_exchange_url": "http://localhost/exchange"},
			"operator":                   {"router_url": "http://localhost:3000"},
		} {
			for k, v := range keys {
				_, err := c.Cfg.Raw.Section(section).NewKey(k, v)
				require.NoError(t, err)
			}
		}

		lister, err := c.ResourceLister()
		require.NoError(t, err, "no [unified_storage] section is configured, so a dial would fail")
		require.IsType(t, &resources.ResourceListerFromProvisioningAPI{}, lister)
	})

	t.Run("fails without a provisioning server to read from", func(t *testing.T) {
		_, err := newConfig().ResourceLister()
		require.ErrorContains(t, err, "failed to create provisioning REST client")
	})
}

const stubRouterGroup = "example.ext.grafana.app"

// newClientsConfig returns a config with the settings that Clients needs, plus the given
// [operator] keys.
func newClientsConfig(t *testing.T, signerURL string, operator map[string]string) *ProvisioningRunner {
	t.Helper()
	cfg := setting.NewCfg()
	cfg.ProvisioningResources = []string{"folder.grafana.app/Folder:folder", "dashboard.grafana.app/Dashboard:folder"}
	sections := map[string]map[string]string{
		"grpc_client_authentication": {"token": "operator-token", "token_exchange_url": signerURL},
		"operator":                   {},
	}
	for k, v := range operator {
		sections["operator"][k] = v
	}
	for section, keys := range sections {
		for k, v := range keys {
			_, err := cfg.Raw.Section(section).NewKey(k, v)
			require.NoError(t, err)
		}
	}
	return &ProvisioningRunner{Runtime: testRuntime(cfg)}
}

// newStubSigner returns a token exchange server. Each token names the audiences of its request.
func newStubSigner(t *testing.T) *httptest.Server {
	t.Helper()
	signer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Audiences []string `json:"audiences"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"token": "token-for-" + strings.Join(req.Audiences, ",")}})
	}))
	t.Cleanup(signer.Close)
	return signer
}

func TestOperatorDefaultsKeepPreviousValues(t *testing.T) {
	for _, op := range []runner.Operator{RepoOperator, ConnectionOperator, JobsOperator, JobQueueOperator} {
		require.Equal(t, runner.Options{Workers: 1, Resync: 60 * time.Second, DrainTimeout: 30 * time.Second}, op.Defaults, op.Name)
	}
}

func testRuntime(cfg *setting.Cfg) *runner.Runtime {
	return &runner.Runtime{Cfg: cfg, Registerer: prometheus.NewRegistry(), Tracer: tracing.NewNoopTracerService(), Clients: runner.NewClients(cfg)}
}
