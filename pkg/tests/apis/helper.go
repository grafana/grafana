package apis

import (
	"bytes"
	"context"
	"encoding/json"
	goerrors "errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer/yaml"
	"k8s.io/apimachinery/pkg/types"
	yamlutil "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/kube-openapi/pkg/spec3"

	authlib "github.com/grafana/authlib/types"
	appsdk_k8s "github.com/grafana/grafana-app-sdk/k8s"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	githubConnection "github.com/grafana/grafana/apps/provisioning/pkg/connection/github"
	"github.com/grafana/grafana/apps/provisioning/pkg/quotas"
	githubRepository "github.com/grafana/grafana/apps/provisioning/pkg/repository/github"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/search"
	"github.com/grafana/grafana/pkg/server"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/ossaccesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/apiserver/options"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/org/orgimpl"
	"github.com/grafana/grafana/pkg/services/quota/quotaimpl"
	"github.com/grafana/grafana/pkg/services/quota/quotatest"
	"github.com/grafana/grafana/pkg/services/serviceaccounts"
	"github.com/grafana/grafana/pkg/services/supportbundles/supportbundlestest"
	"github.com/grafana/grafana/pkg/services/team"
	"github.com/grafana/grafana/pkg/services/team/teamimpl"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/services/user/userimpl"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/tests/testinfra"
)

const (
	Org1 = "Org1"
	Org2 = "OrgB"

	DefaultNamespace = "default"
)

var (
	sharedHTTPClient = &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			MaxIdleConns:        1000,
			MaxIdleConnsPerHost: 500,
			MaxConnsPerHost:     500,
			IdleConnTimeout:     90 * time.Second,
			DisableKeepAlives:   false,
			DisableCompression:  true,
			ForceAttemptHTTP2:   false,
		},
	}
)

// NewIsolatedHTTPClient gives a test its own connection pool with the default test
// HTTP settings.
func NewIsolatedHTTPClient(t *testing.T) *http.Client {
	t.Helper()
	client := *sharedHTTPClient
	client.Transport = sharedHTTPClient.Transport.(*http.Transport).Clone()
	t.Cleanup(client.CloseIdleConnections)
	return &client
}

type K8sTestHelper struct {
	t               *testing.T
	listenerAddress string
	env             server.TestEnv
	Namespacer      request.NamespaceMapper
	httpClient      *http.Client

	Org1 OrgUsers // default
	OrgB OrgUsers // some other id

	// // Registered groups
	groups []metav1.APIGroup

	orgSvc  org.Service
	teamSvc team.Service
	userSvc user.Service

	reuseExistingUsers bool
}

type K8sTestHelperOpts struct {
	testinfra.GrafanaOpts
	// If provided, these users will be used instead of creating new ones
	Org1Users *OrgUsers
	OrgBUsers *OrgUsers
	// CustomHTTPClient replaces the shared HTTP client for this helper only.
	// Discovery and resource clients reuse its transport when supplied.
	CustomHTTPClient *http.Client
	// ReuseExistingUsers looks up the default test users by login instead of failing when
	// they already exist, so a new process can start against a database provisioned by
	// another process. Service accounts and teams are not created in this mode, because
	// their tokens cannot be recovered from the database.
	ReuseExistingUsers bool
}

func NewK8sTestHelper(t *testing.T, opts testinfra.GrafanaOpts) *K8sTestHelper {
	return NewK8sTestHelperWithOpts(t, K8sTestHelperOpts{GrafanaOpts: opts})
}

func NewK8sTestHelperWithOpts(t *testing.T, opts K8sTestHelperOpts) *K8sTestHelper {
	t.Helper()
	opts = prepareK8sOpts(t, opts)
	listenerAddress, env, testDB := testinfra.StartGrafanaEnvWithDB(t, opts.Dir, opts.DirPath)
	if !opts.DisableDBCleanup {
		t.Cleanup(testDB.Cleanup)
	}
	return buildK8sTestHelper(t, opts, listenerAddress, env)
}

// NewK8sTestHelperShared is like NewK8sTestHelperWithOpts but uses
// StartGrafanaEnvWithManualCleanup so the server is not tied to t.Cleanup.
// The caller is responsible for invoking the returned shutdown function
// (typically in TestMain after m.Run).
func NewK8sTestHelperShared(t *testing.T, opts K8sTestHelperOpts) (*K8sTestHelper, func()) {
	t.Helper()
	ownsGrafDir := opts.Dir == "" && opts.DirPath == ""
	opts = prepareK8sOptsShared(t, opts)
	grafDir := opts.Dir
	listenerAddress, env, testDB, serverShutdown := testinfra.StartGrafanaEnvWithManualCleanup(t, opts.Dir, opts.DirPath)
	shutdownFunc := func() {
		serverShutdown()
		if !opts.DisableDBCleanup {
			testDB.Cleanup()
		}
		if ownsGrafDir {
			_ = os.RemoveAll(grafDir)
		}
	}
	return buildK8sTestHelper(t, opts, listenerAddress, env), shutdownFunc
}

func prepareK8sOpts(t *testing.T, opts K8sTestHelperOpts) K8sTestHelperOpts {
	t.Helper()
	return fillK8sOpts(t, opts, testinfra.CreateGrafDir)
}

func prepareK8sOptsShared(t *testing.T, opts K8sTestHelperOpts) K8sTestHelperOpts {
	t.Helper()
	return fillK8sOpts(t, opts, testinfra.CreateGrafDirShared)
}

func fillK8sOpts(t *testing.T, opts K8sTestHelperOpts, createDir func(*testing.T, testinfra.GrafanaOpts) (string, string)) K8sTestHelperOpts {
	t.Helper()
	// Use GRPC server when not configured
	if opts.APIServerStorageType == "" && opts.GRPCServerAddress == "" {
		// TODO, this really should be gRPC, but sometimes fails in drone
		// the two *should* be identical, but we have seen issues when using real gRPC vs channel
		opts.APIServerStorageType = options.StorageTypeUnified // TODO, should be GRPC
	}
	// Always enable `FlagAppPlatformGrpcClientAuth` for k8s integration tests, as this is the desired behavior.
	// The flag only exists to support the transition from the old to the new behavior in dev/ops/prod.
	opts.EnableFeatureToggles = append(opts.EnableFeatureToggles, featuremgmt.FlagAppPlatformGrpcClientAuth)
	if opts.Dir == "" && opts.DirPath == "" {
		opts.Dir, opts.DirPath = createDir(t, opts.GrafanaOpts)
	}
	return opts
}

func buildK8sTestHelper(t *testing.T, opts K8sTestHelperOpts, listenerAddress string, env *server.TestEnv) *K8sTestHelper {
	t.Helper()

	httpClient := sharedHTTPClient
	if opts.CustomHTTPClient != nil {
		httpClient = opts.CustomHTTPClient
	}
	c := &K8sTestHelper{
		env:             *env,
		listenerAddress: listenerAddress,
		t:               t,
		Namespacer:      request.GetNamespaceMapper(nil),
		httpClient:      httpClient,

		reuseExistingUsers: opts.ReuseExistingUsers,
	}

	cfgProvider, err := configprovider.ProvideService(c.env.Cfg)
	require.NoError(c.t, err)
	quotaService := quotaimpl.ProvideService(t.Context(), legacysql.NewDatabaseProvider(c.env.SQLStore), cfgProvider)
	orgSvc, err := orgimpl.ProvideService(legacysql.NewDatabaseProvider(c.env.SQLStore), c.env.Cfg, quotaService)
	require.NoError(c.t, err)
	c.orgSvc = orgSvc

	teamSvc, err := teamimpl.NewLegacyService(legacysql.NewDatabaseProvider(c.env.SQLStore), tracing.NewNoopTracerService(), nil)
	require.NoError(c.t, err)
	c.teamSvc = teamSvc

	userSvc, err := userimpl.NewLegacyService(
		legacysql.NewDatabaseProvider(c.env.SQLStore), orgSvc, c.env.Cfg, teamSvc,
		localcache.ProvideService(), tracing.NewNoopTracerService(), quotaService,
		supportbundlestest.NewFakeBundleService(), nil, nil)
	require.NoError(c.t, err)
	c.userSvc = userSvc

	_ = c.CreateOrg(Org1)
	_ = c.CreateOrg(Org2)

	if opts.Org1Users != nil {
		c.Org1 = *opts.Org1Users
		c.Org1.Admin.baseURL = listenerAddress
		c.Org1.Editor.baseURL = listenerAddress
		c.Org1.Viewer.baseURL = listenerAddress
		c.Org1.None.baseURL = listenerAddress
	} else {
		c.Org1 = c.createTestUsers(Org1)
	}
	if opts.OrgBUsers != nil {
		c.OrgB = *opts.OrgBUsers
		c.OrgB.Admin.baseURL = listenerAddress
		c.OrgB.Editor.baseURL = listenerAddress
		c.OrgB.Viewer.baseURL = listenerAddress
		c.OrgB.None.baseURL = listenerAddress
	} else {
		c.OrgB = c.createTestUsers(Org2)
	}

	c.loadAPIGroups()

	// ensure unified storage is alive and running
	ctx := identity.WithRequester(t.Context(), c.Org1.Admin.Identity)
	rsp, err := c.env.ResourceClient.IsHealthy(ctx, &resourcepb.HealthCheckRequest{}) //nolint:staticcheck
	require.NoError(t, err, "unable to read resource client health check")
	require.Equal(t, resourcepb.HealthCheckResponse_SERVING, rsp.Status)

	return c
}

func (c *K8sTestHelper) loadAPIGroups() {
	for {
		rsp := DoRequest(c, RequestParams{
			User: c.Org1.Viewer,
			Path: "/apis",
		}, &metav1.APIGroupList{})

		if rsp.Response.StatusCode == http.StatusOK {
			c.groups = rsp.Result.Groups
			return
		}

		time.Sleep(100 * time.Millisecond)
	}
}

// WaitForCoreApp waits until the router serves group from a core app. Until
// its first reconcile completes, the router leaves every request to the
// embedded API server, which would make a routed run test the legacy builder.
func (c *K8sTestHelper) WaitForCoreApp(group string) {
	c.t.Helper()
	c.WaitForRouterGroup(group, "core")
}

// WaitForRouterGroup waits until the router serves group from source, such as
// "core" or "custom-apis". Until then, requests for the group reach the
// embedded API server, which may not serve it at all.
func (c *K8sTestHelper) WaitForRouterGroup(group, source string) {
	c.t.Helper()
	require.EventuallyWithT(c.t, func(t *assert.CollectT) {
		rsp := DoRequest(c, RequestParams{
			User: c.Org1.Admin,
			Path: "/apis/discovery/v1alpha2/status",
		}, &struct {
			Ready  bool `json:"ready"`
			Groups []struct {
				Group  string `json:"group"`
				Source string `json:"source"`
			} `json:"groups"`
		}{})
		if !assert.Equal(t, http.StatusOK, rsp.Response.StatusCode, "router status: %s", rsp.Body) {
			return
		}
		assert.True(t, rsp.Result.Ready, "router is not ready")
		served := false
		for _, g := range rsp.Result.Groups {
			served = served || (g.Group == group && g.Source == source)
		}
		assert.True(t, served, "router does not serve %s from %s", group, source)
	}, 30*time.Second, 100*time.Millisecond)
}

func (c *K8sTestHelper) GetEnv() server.TestEnv {
	return c.env
}

func (c *K8sTestHelper) SetGithubConnectionFactory(f githubConnection.GithubFactory) {
	c.env.GithubConnectionFactory = f
}

func (c *K8sTestHelper) SetGithubRepositoryFactory(f *githubRepository.Factory) {
	c.env.GithubRepoFactory = f
}

func (c *K8sTestHelper) SetQuotaStatus(status provisioning.QuotaStatus) {
	c.env.QuotaGetter.(*quotas.FixedQuotaGetter).SetQuotaStatus(status)
}

func (c *K8sTestHelper) SetQuotaError(err error) {
	c.env.QuotaGetter.(*quotas.FixedQuotaGetter).SetError(err)
}

func (c *K8sTestHelper) GetListenerAddress() string {
	return c.listenerAddress
}

func (c *K8sTestHelper) Shutdown() {
	err := c.env.Server.Shutdown(context.Background(), "done")
	require.NoError(c.t, err)
}

type ResourceClientArgs struct {
	// Provide either a user or a service account token
	User                User
	ServiceAccountToken string
	Namespace           string
	GVR                 schema.GroupVersionResource
}

// Validate ensures that either User or ServiceAccountToken is provided, but not both
func (args ResourceClientArgs) Validate() error {
	if (args.User != User{}) && args.ServiceAccountToken != "" {
		return fmt.Errorf("cannot provide both User and ServiceAccountToken")
	}
	if (args.User == User{}) && args.ServiceAccountToken == "" {
		return fmt.Errorf("must provide either User or ServiceAccountToken")
	}
	return nil
}

type K8sResourceClient struct {
	t        *testing.T
	Args     ResourceClientArgs
	Resource dynamic.ResourceInterface
}

// newOptimizedRestConfig creates a base rest.Config optimized for integration tests.
// It disables client-side rate limiting and uses an optimized HTTP transport.
func newOptimizedRestConfig(host string) *rest.Config {
	return &rest.Config{
		Host: host,
		// For integration tests against a local server, client-side rate-limiting
		// is too low and can cause requests to be throttled.
		QPS:   10,
		Burst: 20,
		// Use a shared transport optimized for high-concurrency testing
		// against a single host.
		Transport: &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 50, // Default is 2, which is too low for test concurrency.
		},
	}
}

func (c *K8sTestHelper) restConfigWithCustomTransport(cfg *rest.Config) *rest.Config {
	if c.httpClient != sharedHTTPClient && c.httpClient.Transport != nil {
		cfg.Transport = c.httpClient.Transport
	}
	return cfg
}

// This will set the expected Group/Version/Resource and return the discovery info if found
func (c *K8sTestHelper) GetResourceClient(args ResourceClientArgs) *K8sResourceClient {
	c.t.Helper()

	// Validate that either User or ServiceAccountToken is provided, but not both
	err := args.Validate()
	require.NoError(c.t, err)

	if args.Namespace == "" {
		if args.User != (User{}) {
			args.Namespace = c.Namespacer(args.User.Identity.GetOrgID())
		} else {
			// For service account token, we need to pass the namespace directly
			require.NotEmpty(c.t, args.Namespace, "Namespace must be provided when using ServiceAccountToken")
		}
	}

	var cfg *rest.Config
	if args.User != (User{}) {
		cfg = args.User.NewRestConfig()
	} else {
		// Use service account token for authentication
		cfg = newOptimizedRestConfig(fmt.Sprintf("http://%s", c.env.Server.HTTPServer.Listener.Addr()))
		cfg.BearerToken = args.ServiceAccountToken
	}
	client, clientErr := dynamic.NewForConfig(c.restConfigWithCustomTransport(cfg))
	require.NoError(c.t, clientErr)

	return &K8sResourceClient{
		t:    c.t,
		Args: args,
		Resource: retryingResourceInterface{
			ResourceInterface: client.Resource(args.GVR).Namespace(args.Namespace),
		},
	}
}

// transientLockErrorRetries bounds how many times a request that fails with a
// transient SQLite "database is locked" error is retried.
const (
	transientLockErrorRetries = 10
	transientLockErrorDelay   = 20 * time.Millisecond
)

// isTransientLockError reports whether err is a transient SQLite busy/locked
// error surfaced through the API server. SQLite permits only a single writer,
// so a deferred read-then-write transaction can fail with SQLITE_BUSY when
// another connection is mid-write (for example the dual writer's background
// unified write racing a foreground legacy write). busy_timeout does not apply
// to lock upgrades, so these surface immediately. They are always transient and
// never an intentional API outcome, so retrying them in integration tests is
// safe and removes a class of flakes.
func isTransientLockError(err error) bool {
	if err == nil {
		return false
	}
	// errors.Is is not an option here: these errors reach us through the
	// client-go dynamic client, so the original typed sqlite3.Error has already
	// been serialized into a *apierrors.StatusError (a generic 500) by the API
	// server. The typed sentinel does not survive the HTTP boundary, and the
	// StatusError code is too broad to distinguish lock contention from other
	// internal errors, so the message string is the only reliable signal left.
	msg := err.Error()
	return strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "database table is locked") ||
		strings.Contains(msg, "SQLITE_BUSY")
}

func retryOnLockError[T any](fn func() (T, error)) (T, error) {
	var (
		res T
		err error
	)
	for i := 0; ; i++ {
		res, err = fn()
		if !isTransientLockError(err) || i >= transientLockErrorRetries {
			return res, err
		}
		time.Sleep(transientLockErrorDelay)
	}
}

// retryingResourceInterface decorates a dynamic.ResourceInterface so that
// operations failing with a transient SQLite "database is locked" error are
// retried. Methods that are not overridden are served by the embedded interface
// unchanged.
type retryingResourceInterface struct {
	dynamic.ResourceInterface
}

func (r retryingResourceInterface) Create(ctx context.Context, obj *unstructured.Unstructured, options metav1.CreateOptions, subresources ...string) (*unstructured.Unstructured, error) {
	return retryOnLockError(func() (*unstructured.Unstructured, error) {
		return r.ResourceInterface.Create(ctx, obj, options, subresources...)
	})
}

func (r retryingResourceInterface) Update(ctx context.Context, obj *unstructured.Unstructured, options metav1.UpdateOptions, subresources ...string) (*unstructured.Unstructured, error) {
	return retryOnLockError(func() (*unstructured.Unstructured, error) {
		return r.ResourceInterface.Update(ctx, obj, options, subresources...)
	})
}

func (r retryingResourceInterface) UpdateStatus(ctx context.Context, obj *unstructured.Unstructured, options metav1.UpdateOptions) (*unstructured.Unstructured, error) {
	return retryOnLockError(func() (*unstructured.Unstructured, error) {
		return r.ResourceInterface.UpdateStatus(ctx, obj, options)
	})
}

func (r retryingResourceInterface) Delete(ctx context.Context, name string, options metav1.DeleteOptions, subresources ...string) error {
	_, err := retryOnLockError(func() (struct{}, error) {
		return struct{}{}, r.ResourceInterface.Delete(ctx, name, options, subresources...)
	})
	return err
}

func (r retryingResourceInterface) DeleteCollection(ctx context.Context, options metav1.DeleteOptions, listOptions metav1.ListOptions) error {
	_, err := retryOnLockError(func() (struct{}, error) {
		return struct{}{}, r.ResourceInterface.DeleteCollection(ctx, options, listOptions)
	})
	return err
}

func (r retryingResourceInterface) Get(ctx context.Context, name string, options metav1.GetOptions, subresources ...string) (*unstructured.Unstructured, error) {
	return retryOnLockError(func() (*unstructured.Unstructured, error) {
		return r.ResourceInterface.Get(ctx, name, options, subresources...)
	})
}

func (r retryingResourceInterface) List(ctx context.Context, opts metav1.ListOptions) (*unstructured.UnstructuredList, error) {
	return retryOnLockError(func() (*unstructured.UnstructuredList, error) {
		return r.ResourceInterface.List(ctx, opts)
	})
}

func (r retryingResourceInterface) Patch(ctx context.Context, name string, pt types.PatchType, data []byte, options metav1.PatchOptions, subresources ...string) (*unstructured.Unstructured, error) {
	return retryOnLockError(func() (*unstructured.Unstructured, error) {
		return r.ResourceInterface.Patch(ctx, name, pt, data, options, subresources...)
	})
}

func (r retryingResourceInterface) Apply(ctx context.Context, name string, obj *unstructured.Unstructured, options metav1.ApplyOptions, subresources ...string) (*unstructured.Unstructured, error) {
	return retryOnLockError(func() (*unstructured.Unstructured, error) {
		return r.ResourceInterface.Apply(ctx, name, obj, options, subresources...)
	})
}

func (r retryingResourceInterface) ApplyStatus(ctx context.Context, name string, obj *unstructured.Unstructured, options metav1.ApplyOptions) (*unstructured.Unstructured, error) {
	return retryOnLockError(func() (*unstructured.Unstructured, error) {
		return r.ResourceInterface.ApplyStatus(ctx, name, obj, options)
	})
}

// Cast the error to status error
func (c *K8sTestHelper) AsStatusError(err error) *errors.StatusError {
	c.t.Helper()

	if err == nil {
		return nil
	}

	//nolint:errorlint
	statusError, ok := err.(*errors.StatusError)
	require.True(c.t, ok)
	return statusError
}

func (c *K8sTestHelper) EnsureStatusError(err error, expectedHttpStatus int, expectedMessage string) {
	statusError := c.AsStatusError(err)
	require.NotNil(c.t, statusError)
	require.Equal(c.t, int32(expectedHttpStatus), statusError.ErrStatus.Code)
	if expectedMessage != "" {
		require.Equal(c.t, expectedMessage, statusError.ErrStatus.Message)
	}
}

func (c *K8sResourceClient) SanitizeJSONList(v *unstructured.UnstructuredList, replaceMeta ...string) string {
	c.t.Helper()

	clean := &unstructured.UnstructuredList{}
	for _, item := range v.Items {
		copy := c.sanitizeObject(&item, replaceMeta...)
		clean.Items = append(clean.Items, *copy)
	}

	out, err := json.MarshalIndent(clean, "", "  ")
	require.NoError(c.t, err)
	return string(out)
}

func (c *K8sResourceClient) SpecJSON(v *unstructured.UnstructuredList) string {
	c.t.Helper()

	clean := make([]any, 0, len(v.Items))
	for _, item := range v.Items {
		clean = append(clean, item.Object["spec"])
	}

	out, err := json.MarshalIndent(clean, "", "  ")
	require.NoError(c.t, err)
	return string(out)
}

// remove the meta keys that are expected to change each time
func (c *K8sResourceClient) SanitizeJSON(v *unstructured.Unstructured, replaceMeta ...string) string {
	c.t.Helper()
	copy := c.sanitizeObject(v, replaceMeta...)

	out, err := json.MarshalIndent(copy, "", "  ")
	require.NoError(c.t, err)
	return string(out)
}

// remove the meta keys that are expected to change each time
func (c *K8sResourceClient) sanitizeObject(v *unstructured.Unstructured, replaceMeta ...string) *unstructured.Unstructured {
	c.t.Helper()

	deep := v.DeepCopy()
	deep.SetAnnotations(nil)
	deep.SetManagedFields(nil)
	copy := deep.Object
	meta, ok := copy["metadata"].(map[string]any)
	require.True(c.t, ok)

	// remove generation
	delete(meta, "generation")

	replaceMeta = append(replaceMeta, "creationTimestamp", "resourceVersion", "uid")
	for _, key := range replaceMeta {
		if key == "labels" {
			delete(meta, key)
			continue
		}

		old, ok := meta[key]
		if ok {
			require.NotEmpty(c.t, old)
			meta[key] = fmt.Sprintf("${%s}", key)
		}
	}
	deep.Object["metadata"] = meta
	return deep
}

type OrgUsers struct {
	Admin  User
	Editor User
	Viewer User
	None   User

	OrgID int64

	// Separate standalone service accounts with different roles
	AdminServiceAccount       serviceaccounts.ServiceAccountDTO
	AdminServiceAccountToken  string
	EditorServiceAccount      serviceaccounts.ServiceAccountDTO
	EditorServiceAccountToken string
	ViewerServiceAccount      serviceaccounts.ServiceAccountDTO
	ViewerServiceAccountToken string

	// The team with admin+editor in it (but not viewer)
	Staff team.Team
}

type User struct {
	Identity identity.Requester
	password string
	baseURL  string
}

func (c *User) NewRestConfig() *rest.Config {
	cfg := newOptimizedRestConfig(c.baseURL)
	cfg.Username = c.Identity.GetLogin()
	cfg.Password = c.password
	return cfg
}

// Implements: apiserver.RestConfigProvider
func (c *User) GetRestConfig(context.Context) (*rest.Config, error) {
	return c.NewRestConfig(), nil
}

func (c *User) ResourceClient(t *testing.T, gvr schema.GroupVersionResource) dynamic.NamespaceableResourceInterface {
	client, err := dynamic.NewForConfig(c.NewRestConfig())
	require.NoError(t, err)
	return client.Resource(gvr)
}

func (c *User) RESTClient(t *testing.T, gv *schema.GroupVersion) *rest.RESTClient {
	cfg := dynamic.ConfigFor(c.NewRestConfig()) // adds negotiated serializers!
	cfg.GroupVersion = gv
	cfg.APIPath = "apis" // the plural
	client, err := rest.RESTClientFor(cfg)
	require.NoError(t, err)
	return client
}

func (c *User) GetClientRegistry() *appsdk_k8s.ClientRegistry {
	restConfig := c.NewRestConfig()
	return appsdk_k8s.NewClientRegistry(*restConfig, appsdk_k8s.DefaultClientConfig())
}

type RequestParams struct {
	User        User
	Method      string // GET, POST, PATCH, etc
	Path        string
	Body        []byte
	ContentType string
	Accept      string
	Headers     map[string]string
}

type K8sResponse[T any] struct {
	Response *http.Response
	Body     []byte
	Result   *T
	Status   *metav1.Status
}

type (
	AnyResourceResponse     = K8sResponse[AnyResource]
	AnyResourceListResponse = K8sResponse[AnyResourceList]
)

func (c *K8sTestHelper) PostResource(user User, resource string, payload AnyResource) AnyResourceResponse {
	c.t.Helper()

	namespace := payload.Namespace
	if namespace == "" {
		namespace = c.Namespacer(user.Identity.GetOrgID())
	}

	path := fmt.Sprintf("/apis/%s/namespaces/%s/%s",
		payload.APIVersion, namespace, resource)
	if payload.Name != "" {
		path = fmt.Sprintf("%s/%s", path, payload.Name)
	}

	body, err := json.Marshal(payload)
	require.NoError(c.t, err)

	return DoRequest(c, RequestParams{
		Method: http.MethodPost,
		Path:   path,
		User:   user,
		Body:   body,
	}, &AnyResource{})
}

func (c *K8sTestHelper) PutResource(user User, resource string, payload AnyResource) AnyResourceResponse {
	c.t.Helper()

	path := fmt.Sprintf("/apis/%s/namespaces/%s/%s/%s",
		payload.APIVersion, payload.Namespace, resource, payload.Name)

	body, err := json.Marshal(payload)
	require.NoError(c.t, err)

	return DoRequest(c, RequestParams{
		Method: http.MethodPut,
		Path:   path,
		User:   user,
		Body:   body,
	}, &AnyResource{})
}

func (c *K8sTestHelper) List(user User, namespace string, gvr schema.GroupVersionResource) AnyResourceListResponse {
	c.t.Helper()

	return DoRequest(c, RequestParams{
		User: user,
		Path: fmt.Sprintf("/apis/%s/%s/namespaces/%s/%s",
			gvr.Group,
			gvr.Version,
			namespace,
			gvr.Resource),
	}, &AnyResourceList{})
}

func DoRequest[T any](c *K8sTestHelper, params RequestParams, result *T) K8sResponse[T] {
	t := c.t
	t.Helper()

	if params.Method == "" {
		params.Method = http.MethodGet
	}

	// Get the URL
	addr := c.env.Server.HTTPServer.Listener.Addr()
	baseUrl := fmt.Sprintf("http://%s", addr)
	// User may be zero when callers authenticate via params.Headers (bearer token).
	if params.User.Identity != nil {
		login := params.User.Identity.GetLogin()
		if login != "" && params.User.password != "" {
			baseUrl = fmt.Sprintf("http://%s:%s@%s", login, params.User.password, addr)
		}
	}

	contentType := params.ContentType
	var body io.Reader
	if params.Body != nil {
		body = bytes.NewReader(params.Body)
		if contentType == "" && json.Valid(params.Body) {
			contentType = "application/json"
		}
	}

	req, err := http.NewRequest(params.Method, fmt.Sprintf(
		"%s%s",
		baseUrl,
		params.Path,
	), body)
	require.NoError(t, err, "%s %s", params.Method, params.Path)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if params.Accept != "" {
		req.Header.Set("Accept", params.Accept)
	}
	for k, v := range params.Headers {
		req.Header.Set(k, v)
	}

	rsp, err := c.httpClient.Do(req)
	require.NoError(t, err, "%s %s", params.Method, params.Path)

	r := K8sResponse[T]{
		Response: rsp,
		Result:   result,
	}
	defer func() {
		_ = rsp.Body.Close() // ignore any close errors
	}()
	r.Body, err = io.ReadAll(rsp.Body)
	require.NoError(t, err, "read %s %s response", params.Method, params.Path)
	if json.Valid(r.Body) {
		_ = json.Unmarshal(r.Body, r.Result)

		s := &metav1.Status{}
		err := json.Unmarshal(r.Body, s)
		if err == nil && s.Kind == "Status" { // Usually an error!
			r.Status = s
			r.Result = nil
		}
	}
	return r
}

// Read local JSON or YAML file into a resource
func (c *K8sTestHelper) LoadYAMLOrJSONFile(fpath string) *unstructured.Unstructured {
	c.t.Helper()
	return c.LoadYAMLOrJSON(string(c.LoadFile(fpath)))
}

// Read local file into a byte slice. Does not need to be a resource.
func (c *K8sTestHelper) LoadFile(fpath string) []byte {
	c.t.Helper()

	//nolint:gosec
	raw, err := os.ReadFile(fpath)
	require.NoError(c.t, err)
	require.NotEmpty(c.t, raw)
	return raw
}

// Read local JSON or YAML file into a resource
func (c *K8sTestHelper) LoadYAMLOrJSON(body string) *unstructured.Unstructured {
	c.t.Helper()

	decoder := yamlutil.NewYAMLOrJSONDecoder(bytes.NewReader([]byte(body)), 100)
	var rawObj runtime.RawExtension
	err := decoder.Decode(&rawObj)
	require.NoError(c.t, err)

	obj, _, err := yaml.NewDecodingSerializer(unstructured.UnstructuredJSONScheme).Decode(rawObj.Raw, nil, nil)
	require.NoError(c.t, err)
	unstructuredMap, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	require.NoError(c.t, err)

	return &unstructured.Unstructured{Object: unstructuredMap}
}

func (c *K8sTestHelper) createTestUsers(orgName string) OrgUsers {
	c.t.Helper()
	users := OrgUsers{
		Admin:  c.CreateUser("admin2", orgName, org.RoleAdmin, nil),
		Editor: c.CreateUser("editor", orgName, org.RoleEditor, nil),
		Viewer: c.CreateUser("viewer", orgName, org.RoleViewer, nil),
		None:   c.CreateUser("none", orgName, org.RoleNone, nil),
	}
	users.OrgID = users.Admin.Identity.GetOrgID()
	if c.reuseExistingUsers {
		return users
	}

	// Create service accounts
	users.AdminServiceAccount = c.CreateServiceAccount(users.Admin, "admin-sa", users.OrgID, org.RoleAdmin)
	users.AdminServiceAccountToken = c.CreateServiceAccountToken(users.Admin, users.AdminServiceAccount.Id, users.OrgID, "admin-token", 0)

	users.EditorServiceAccount = c.CreateServiceAccount(users.Admin, "editor-sa", users.OrgID, org.RoleEditor)
	users.EditorServiceAccountToken = c.CreateServiceAccountToken(users.Admin, users.EditorServiceAccount.Id, users.OrgID, "editor-token", 0)

	users.ViewerServiceAccount = c.CreateServiceAccount(users.Admin, "viewer-sa", users.OrgID, org.RoleViewer)
	users.ViewerServiceAccountToken = c.CreateServiceAccountToken(users.Admin, users.ViewerServiceAccount.Id, users.OrgID, "viewer-token", 0)

	users.Staff = c.CreateTeam("staff", "staff@"+orgName, users.OrgID)

	// Add Admin and Editor to Staff team as Admin and Member, respectively.
	c.AddOrUpdateTeamMember(users.Admin, users.Staff.ID, team.PermissionTypeAdmin)
	c.AddOrUpdateTeamMember(users.Editor, users.Staff.ID, team.PermissionTypeMember)

	return users
}

func (c *K8sTestHelper) CreateOrg(name string) int64 {
	if name == Org1 {
		return 1
	}

	o, err := c.orgSvc.GetByName(context.Background(), &org.GetOrgByNameQuery{
		Name: name,
	})
	if goerrors.Is(err, org.ErrOrgNotFound) {
		// GetOrCreate needs auto-assignment disabled. Authentication reads the
		// running server's config concurrently, so use a separate fixture config.
		orgs, err := orgimpl.ProvideService(legacysql.NewDatabaseProvider(c.env.SQLStore), setting.NewCfg(), quotatest.New(false, nil))
		require.NoError(c.t, err)
		id, err := orgs.GetOrCreate(context.Background(), name)
		require.NoError(c.t, err)
		return id
	}

	require.NoError(c.t, err)
	return o.ID
}

func (c *K8sTestHelper) CreateUser(name string, orgName string, basicRole org.RoleType, permissions []resourcepermissions.SetResourcePermissionCommand) User {
	c.t.Helper()

	orgId := c.CreateOrg(orgName)

	baseUrl := fmt.Sprintf("http://%s", c.env.Server.HTTPServer.Listener.Addr())

	// make org1 admins grafana admins
	isGrafanaAdmin := basicRole == authlib.RoleAdmin && orgId == 1
	login := name
	if isGrafanaAdmin {
		login = "grafana-admin"
	} else if orgId > 1 {
		login = fmt.Sprintf("%s-%s", login, c.Namespacer(orgId))
	}

	var u *user.User
	var err error
	if c.reuseExistingUsers {
		u, err = c.userSvc.GetByLogin(context.Background(), &user.GetUserByLoginQuery{LoginOrEmail: login})
		if goerrors.Is(err, user.ErrUserNotFound) {
			u = nil
		} else {
			require.NoError(c.t, err)
		}
	}
	created := u == nil
	if created {
		u, err = c.userSvc.Create(context.Background(), &user.CreateUserCommand{
			DefaultOrgRole: string(basicRole),
			Password:       user.Password(name),
			Login:          login,
			OrgID:          orgId,
			IsAdmin:        isGrafanaAdmin,
			Name:           name,
			Email:          fmt.Sprintf("%s@example.com", login),
		})
		require.NoError(c.t, err)
	}

	// for tests to work we need to add grafana admins to every org
	if isGrafanaAdmin && created {
		orgs, err := c.orgSvc.Search(context.Background(), &org.SearchOrgsQuery{})
		require.NoError(c.t, err)
		for _, o := range orgs {
			_ = c.orgSvc.AddOrgUser(context.Background(), &org.AddOrgUserCommand{
				Role:   authlib.RoleAdmin,
				OrgID:  o.ID,
				UserID: u.ID,
			})
		}
	}

	require.NoError(c.t, err)
	require.Equal(c.t, orgId, u.OrgID)
	require.True(c.t, u.ID > 0)

	// should this always return a user with ID token?
	s, err := c.userSvc.GetSignedInUser(context.Background(), &user.GetSignedInUserQuery{
		UserID: u.ID,
		Login:  u.Login,
		Email:  u.Email,
		OrgID:  orgId,
	})
	require.NoError(c.t, err)
	require.Equal(c.t, orgId, s.OrgID)
	require.Equal(c.t, basicRole, s.OrgRole) // make sure the role was set properly

	idToken, idClaims, err := c.env.IDService.SignIdentity(context.Background(), s)
	require.NoError(c.t, err)
	s.IDToken = idToken
	s.IDTokenClaims = idClaims
	s.Namespace = c.Namespacer(orgId)

	usr := User{
		Identity: s,
		password: name,
		baseURL:  baseUrl,
	}

	if len(permissions) > 0 {
		c.SetPermissions(usr, permissions)
	}

	return usr
}

func (c *K8sTestHelper) AddUserToOrg(u User, orgName string, role org.RoleType) {
	c.t.Helper()
	orgID := c.CreateOrg(orgName)
	userID, err := identity.UserIdentifier(u.Identity.GetID())
	require.NoError(c.t, err)
	err = c.orgSvc.AddOrgUser(context.Background(), &org.AddOrgUserCommand{
		OrgID:  orgID,
		UserID: userID,
		Role:   role,
	})
	require.NoError(c.t, err)
}

func (c *K8sTestHelper) SetPermissions(user User, permissions []resourcepermissions.SetResourcePermissionCommand) {
	// nolint:staticcheck
	id, err := user.Identity.GetInternalID()
	require.NoError(c.t, err)

	permissionsStore := resourcepermissions.NewStore(c.env.Cfg, c.env.SQLStore, featuremgmt.WithFeatures())

	for _, permission := range permissions {
		_, err := permissionsStore.SetUserResourcePermission(context.Background(),
			user.Identity.GetOrgID(),
			accesscontrol.User{ID: id},
			permission, nil)
		require.NoError(c.t, err)
	}
}

func (c *K8sTestHelper) AddOrUpdateTeamMember(user User, teamID int64, permission team.PermissionType) {
	c.t.Helper()

	id, err := user.Identity.GetInternalID()
	require.NoError(c.t, err)

	actions := ossaccesscontrol.TeamMemberActions
	if permission == team.PermissionTypeAdmin {
		actions = ossaccesscontrol.TeamAdminActions
	}

	dbHelper, err := legacysql.NewDatabaseProvider(c.env.SQLStore)(context.Background())
	require.NoError(c.t, err)

	// The helper's seeded teams exist only in legacy SQL, so add membership through
	// the legacy store instead of the redirect-aware TeamPermissionsService.
	store := resourcepermissions.NewStore(c.env.Cfg, c.env.SQLStore, c.env.FeatureToggles)
	_, err = store.SetUserResourcePermission(context.Background(), user.Identity.GetOrgID(), accesscontrol.User{ID: id}, resourcepermissions.SetResourcePermissionCommand{
		Actions:           actions,
		Permission:        permission.String(),
		Resource:          "teams",
		ResourceID:        strconv.FormatInt(teamID, 10),
		ResourceAttribute: "id",
	}, func(session *db.Session, orgID int64, u accesscontrol.User, _, _ string) error {
		return teamimpl.AddOrUpdateTeamMemberHook(dbHelper, session, u.ID, orgID, teamID, false, permission)
	})
	require.NoError(c.t, err)
}

func (c *K8sTestHelper) NewAdminRestConfig() *rest.Config {
	c.t.Helper()

	baseUrl := fmt.Sprintf("http://%s", c.env.Server.HTTPServer.Listener.Addr())
	cfg := newOptimizedRestConfig(baseUrl)
	cfg.Username = c.Org1.Admin.Identity.GetLogin()
	cfg.Password = c.Org1.Admin.password
	return c.restConfigWithCustomTransport(cfg)
}

func (c *K8sTestHelper) NewDiscoveryClient() *discovery.DiscoveryClient {
	c.t.Helper()
	client, err := discovery.NewDiscoveryClientForConfig(c.NewAdminRestConfig())
	require.NoError(c.t, err)
	return client
}

func (c *K8sTestHelper) GetGroupVersionInfoJSON(group string) (string, error) {
	c.t.Helper()

	disco := c.NewDiscoveryClient()
	req := disco.RESTClient().Get().
		Prefix("apis").
		SetHeader("Accept", "application/json;g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList,application/json")

	result := req.Do(context.Background())
	require.NoError(c.t, result.Error())

	type DiscoItem struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
		Versions []any `json:"versions,omitempty"`
	}
	type DiscoList struct {
		Items []DiscoItem `json:"items"`
	}

	raw, err := result.Raw()
	require.NoError(c.t, err)
	all := &DiscoList{}
	err = json.Unmarshal(raw, all)
	require.NoError(c.t, err)

	for _, item := range all.Items {
		if item.Metadata.Name == group {
			v, err := json.MarshalIndent(item.Versions, "", "  ")
			require.NoError(c.t, err)
			return string(v), nil
		}
	}

	return "", goerrors.New("could not find discovery info for: " + group)
}

func (c *K8sTestHelper) CreateDS(cmd *datasources.AddDataSourceCommand) *datasources.DataSource {
	c.t.Helper()

	require.NotZero(c.t, cmd.OrgID, "requires a non zero orgId")
	dataSource, err := c.env.Server.HTTPServer.DataSourcesService.AddDataSource(context.Background(), cmd)
	require.NoError(c.t, err)
	if cmd.UID != "" {
		require.Equal(c.t, cmd.UID, dataSource.UID)
	}
	return dataSource
}

func (c *K8sTestHelper) CreateTeam(name, email string, orgID int64) team.Team {
	c.t.Helper()

	teamCmd := team.CreateTeamCommand{
		Name:  name,
		Email: email,
		OrgID: orgID,
	}
	team, err := c.teamSvc.CreateTeam(context.Background(), &teamCmd)
	require.NoError(c.t, err)
	return team
}

// Compare the OpenAPI schema from one api against a cached snapshot
func VerifyOpenAPISnapshots(t *testing.T, dir string, gv schema.GroupVersion, h *K8sTestHelper) {
	if gv.Group == "" {
		return // skip invalid groups
	}
	path := fmt.Sprintf("/openapi/v3/apis/%s/%s", gv.Group, gv.Version)
	t.Run(path[1:], func(t *testing.T) {
		rsp := DoRequest(h, RequestParams{
			Method: http.MethodGet,
			Path:   path,
			User:   h.Org1.Admin,
		}, &spec3.OpenAPI{})

		require.NotNil(t, rsp.Response)
		if rsp.Response.StatusCode != 200 {
			require.Failf(t, "Not OK", "Code[%d] %s", rsp.Response.StatusCode, string(rsp.Body))
		}

		var err error
		body := rsp.Body

		// Clear the plugin version and build stamp from snapshot
		if v, ok := rsp.Result.Info.Extensions["x-grafana-plugin"]; ok && v != nil {
			if pluginInfo, ok := v.(map[string]any); ok {
				delete(pluginInfo, "version")
				delete(pluginInfo, "build")

				body, err = rsp.Result.MarshalJSON()
				require.NoError(t, err)
			}
		}

		// Types a distribution adds to the global search are named apart, so this
		// snapshot covers only what every build serves.
		if dropAddedGlobalSearchTypes(rsp.Result) {
			body, err = rsp.Result.MarshalJSON()
			require.NoError(t, err)
		}

		var prettyJSON bytes.Buffer
		err = json.Indent(&prettyJSON, body, "", "  ")
		require.NoError(t, err)
		// The extension is served so unknown fields are kept, but the API client
		// generator ignores it and relies on the additionalProperties next to it, so
		// it stays out of the snapshots the clients are built from.
		// TODO: remove once the client generator understands the extension.
		pretty := dropPreserveUnknownFields(prettyJSON.String())

		write := false
		fpath := filepath.Join(dir, fmt.Sprintf("%s-%s.json", gv.Group, gv.Version))

		// nolint:gosec
		// We can ignore the gosec G304 warning since this is a test and the function is only called with explicit paths
		body, err = os.ReadFile(fpath)
		if err == nil {
			if !assert.JSONEq(t, string(body), pretty) {
				t.Logf("openapi spec has changed: %s", path)
				t.Fail()
				write = true
			}
		} else {
			t.Errorf("missing openapi spec for: %s", path)
			write = true
		}

		if write {
			e2 := os.WriteFile(fpath, []byte(pretty), 0o644)
			if e2 != nil {
				t.Errorf("error writing file: %s", e2.Error())
			}
		}
	})
}

// globalSearchPath is the global search route as the search group's OpenAPI
// spec names it.
const globalSearchPath = "/apis/" + searchv0.APIVERSION + "/namespaces/{namespace}/" + resource.GlobalSearchResource + "/" + searchv0.SearchPathSegment

// dropAddedGlobalSearchTypes removes the final paragraph of the global search
// description when it names the types a distribution adds, and reports whether
// it did. Nothing else is touched, so the snapshot still catches any other
// change to that description or to another route.
func dropAddedGlobalSearchTypes(api *spec3.OpenAPI) bool {
	if api == nil || api.Paths == nil {
		return false
	}
	path := api.Paths.Paths[globalSearchPath]
	if path == nil || path.Post == nil {
		return false
	}
	description := path.Post.Description
	last := strings.LastIndex(description, "\n\n")
	if last < 0 || !strings.HasPrefix(description[last+len("\n\n"):], search.GlobalSearchDeploymentTypesPrefix) {
		return false
	}
	path.Post.Description = description[:last]
	return true
}

// CreateServiceAccount creates a service account with the specified name, organization, and role using the HTTP API
func (c *K8sTestHelper) CreateServiceAccount(executingUser User, name string, orgID int64, role org.RoleType) serviceaccounts.ServiceAccountDTO {
	c.t.Helper()

	saForm := struct {
		Name       string       `json:"name"`
		Role       org.RoleType `json:"role"`
		IsDisabled bool         `json:"isDisabled"`
	}{
		Name:       name,
		Role:       role,
		IsDisabled: false,
	}

	body, err := json.Marshal(saForm)
	require.NoError(c.t, err)

	resp := DoRequest(c, RequestParams{
		User:   executingUser,
		Method: http.MethodPost,
		Path:   "/api/serviceaccounts/",
		Body:   body,
	}, &serviceaccounts.ServiceAccountDTO{})

	require.Equal(c.t, http.StatusCreated, resp.Response.StatusCode, "failed to create service account, body: %s", string(resp.Body))
	require.NotNil(c.t, resp.Result, "failed to parse response body: %s", string(resp.Body))

	return *resp.Result
}

// CreateServiceAccountToken creates a token for the specified service account using the HTTP API
func (c *K8sTestHelper) CreateServiceAccountToken(user User, saID int64, orgID int64, tokenName string, secondsToLive int64) string {
	c.t.Helper()

	tokenCmd := struct {
		Name          string `json:"name"`
		SecondsToLive int64  `json:"secondsToLive"`
	}{
		Name:          tokenName,
		SecondsToLive: secondsToLive,
	}

	body, err := json.Marshal(tokenCmd)
	require.NoError(c.t, err)

	resp := DoRequest(c, RequestParams{
		User:   user,
		Method: http.MethodPost,
		Path:   fmt.Sprintf("/api/serviceaccounts/%d/tokens", saID),
		Body:   body,
	}, &struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Key  string `json:"key"`
	}{})

	require.Equal(c.t, http.StatusOK, resp.Response.StatusCode, "failed to create token, body: %s", string(resp.Body))
	require.NotNil(c.t, resp.Result, "failed to parse response body: %s", string(resp.Body))

	return resp.Result.Key
}

// DeleteServiceAccountToken deletes a token for the specified service account using the HTTP API
func (c *K8sTestHelper) DeleteServiceAccountToken(user User, orgID int64, saID int64, tokenID int64) {
	c.t.Helper()

	resp := DoRequest(c, RequestParams{
		User:   user,
		Method: http.MethodDelete,
		Path:   fmt.Sprintf("/api/serviceaccounts/%d/tokens/%d", saID, tokenID),
	}, &struct{}{})

	require.Equal(c.t, http.StatusOK, resp.Response.StatusCode, "failed to delete token, body: %s", string(resp.Body))
}

// DeleteServiceAccount deletes a service account for the specified organization and ID using the HTTP API
func (c *K8sTestHelper) DeleteServiceAccount(user User, orgID int64, saID int64) {
	c.t.Helper()

	resp := DoRequest(c, RequestParams{
		User:   user,
		Method: http.MethodDelete,
		Path:   fmt.Sprintf("/api/serviceaccounts/%d", saID),
	}, &struct{}{})

	require.Equal(c.t, http.StatusOK, resp.Response.StatusCode, "failed to delete service account, body: %s", string(resp.Body))
}

func (c *K8sTestHelper) DeleteFolder(user User, folderUID string) error {
	c.t.Helper()

	resp := DoRequest(c, RequestParams{
		User:   user,
		Method: http.MethodDelete,
		Path:   fmt.Sprintf("/api/folders/%s", folderUID),
	}, &struct{}{})

	if resp.Response.StatusCode != http.StatusOK && resp.Response.StatusCode != http.StatusNotFound {
		return fmt.Errorf("failed to delete folder %s: status %d, body: %s", folderUID, resp.Response.StatusCode, string(resp.Body))
	}
	return nil
}

func (c *K8sTestHelper) DeleteUser(adminUser User, userID int64) error {
	c.t.Helper()

	resp := DoRequest(c, RequestParams{
		User:   adminUser,
		Method: http.MethodDelete,
		Path:   fmt.Sprintf("/api/admin/users/%d", userID),
	}, &struct{}{})

	if resp.Response.StatusCode != http.StatusOK && resp.Response.StatusCode != http.StatusNotFound {
		return fmt.Errorf("failed to delete user %d: status %d, body: %s", userID, resp.Response.StatusCode, string(resp.Body))
	}
	return nil
}

func (c *K8sTestHelper) CleanupTestResources(folderUIDs []string, userIDs []int64) func() {
	return func() {
		c.t.Helper()
		// Delete folders first (they may have dependencies)
		for _, uid := range folderUIDs {
			_ = c.DeleteFolder(c.Org1.Admin, uid)
		}
		// Then delete users
		for _, id := range userIDs {
			_ = c.DeleteUser(c.Org1.Admin, id)
		}
	}
}

// Ensures that the passed error is an APIStatus error and fails the test if it is not.
func (c *K8sTestHelper) RequireApiErrorStatus(err error, reason metav1.StatusReason, httpCode int) metav1.Status {
	require.Error(c.t, err)
	status, ok := utils.ExtractApiErrorStatus(err)
	if !ok {
		c.t.Fatalf("Expected error to be an APIStatus, but got %T", err)
	}

	if reason != metav1.StatusReasonUnknown {
		require.Equal(c.t, status.Reason, reason)
	}

	if httpCode != 0 {
		require.Equal(c.t, status.Code, int32(httpCode))
	}

	return status
}

// SearchDownTestEnv provides a two-step test environment for graceful degradation testing.
// Step 1 (Setup) starts Grafana normally so migrations complete and test data can be created.
// Step 2 (RestartWithSearchDown) shuts down step 1 and restarts with search_inject_failures_percent=100,
// so operations can be tested against a broken search indexer.
type SearchDownTestEnv struct {
	helper   *K8sTestHelper
	baseOpts testinfra.GrafanaOpts
}

// Setup returns the step 1 helper where search is working normally.
func (e *SearchDownTestEnv) Setup() *K8sTestHelper {
	return e.helper
}

// RestartWithSearchDown shuts down helper from step 1 and starts a new Grafana instance
// with search_inject_failures_percent=100. Returns the step 2 helper.
func (e *SearchDownTestEnv) RestartWithSearchDown(t *testing.T) *K8sTestHelper {
	t.Helper()

	helper := e.helper
	e.helper = nil // prevent use-after-shutdown

	// Shut down step 1
	helper.Shutdown()

	// Preserve DB data across restart
	t.Setenv("SKIP_DB_TRUNCATE", "true")

	// Step 2: Start with search failures, reusing orgs/users from step 1
	step2Opts := e.baseOpts
	step2Opts.SearchInjectFailuresPercent = 100

	return NewK8sTestHelperWithOpts(t, K8sTestHelperOpts{
		GrafanaOpts: step2Opts,
		Org1Users:   &helper.Org1,
		OrgBUsers:   &helper.OrgB,
	})
}

// NewSearchDownTestEnv creates a test environment for search graceful degradation tests.
// Step 1 starts Grafana normally (search works). Call RestartWithSearchDown to get step 2
// where search_inject_failures_percent=100.
func NewSearchDownTestEnv(t *testing.T, baseOpts testinfra.GrafanaOpts) *SearchDownTestEnv {
	t.Helper()

	// Share the same SQLite DB file between steps
	if db.IsTestDbSQLite() {
		tmpDir := t.TempDir()
		dbPath := tmpDir + "/no-search-graceful-degradation-test.db"
		t.Setenv("SQLITE_TEST_DB", dbPath)
	}

	// Step 1: Start normally (search working) with DB cleanup disabled
	baseOpts.DisableDBCleanup = true
	helper := NewK8sTestHelper(t, baseOpts)

	return &SearchDownTestEnv{
		helper:   helper,
		baseOpts: baseOpts,
	}
}

var (
	emptyAdditionalProperties = regexp.MustCompile(`("model": \{\n\s*"type": "object",\n\s*)"additionalProperties": true,\n\s*"x-kubernetes-preserve-unknown-fields": true`)
	unstructuredSchema        = regexp.MustCompile(`((?:Unstructured|jsonData|valueListDefinition|properties)": \{\n(?:\s*"description": "[^\n]*",\n)?\s*"type": "object",\n\s*"additionalProperties": true,\n\s*)"x-kubernetes-preserve-unknown-fields"`)
	// preserveUnknownFieldsMiddle matches the extension followed by more keys.
	preserveUnknownFieldsMiddle = regexp.MustCompile(`\n\s*"x-kubernetes-preserve-unknown-fields": true,`)
	// preserveUnknownFieldsLast matches the extension as the final key, along with
	// the comma on the key before it.
	preserveUnknownFieldsLast = regexp.MustCompile(`,\n\s*"x-kubernetes-preserve-unknown-fields": true(\n\s*\})`)
)

// dropPreserveUnknownFields removes x-kubernetes-preserve-unknown-fields from an
// indented OpenAPI document without reordering its keys.
func dropPreserveUnknownFields(pretty string) string {
	// app-sdk publishes "additionalProperties: {}" the same way as "true", so the
	// alert rule expression model, which has always been the former, is put back.
	pretty = emptyAdditionalProperties.ReplaceAllString(pretty, `${1}"additionalProperties": {}`)
	// Hand-written schemas (Unstructured, datasource jsonData, queries valueListDefinition and properties) have always declared
	// the extension themselves.
	pretty = unstructuredSchema.ReplaceAllString(pretty, "${1}@@keep@@")
	pretty = preserveUnknownFieldsMiddle.ReplaceAllString(pretty, "")
	pretty = preserveUnknownFieldsLast.ReplaceAllString(pretty, "$1")
	return strings.ReplaceAll(pretty, "@@keep@@", `"x-kubernetes-preserve-unknown-fields"`)
}
