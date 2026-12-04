package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/grafana/authlib/authn"
	authzlib "github.com/grafana/authlib/authz"
	authlibtypes "github.com/grafana/authlib/types"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/plugin/appadapter"
	appclientv3 "github.com/grafana/grafana-app-sdk/plugin/client/v3"
	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	custommanifest "github.com/grafana/grafana/apps/custom/pkg/apis/manifestdata"
	customapp "github.com/grafana/grafana/apps/custom/pkg/app"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/plugins"
	v3 "github.com/grafana/grafana/pkg/plugins/backendplugin/v3"
	"github.com/grafana/grafana/pkg/services/authz/rbac"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/util/errhttp"
)

// definitionsBackend serves custom.grafana.app itself, the CustomAPI,
// CustomKind, CustomPath and CustomComponents objects. The router hosts it rather than the embedded API server,
// so the definitions and the groups they declare are enabled together, by
// custom_apis_enabled, and read the same storage.
type definitionsBackend struct {
	*PluginBackend
}

// Load loads the definitions' handler behind definitionsAuthorizedHandler.
func (b *definitionsBackend) Load(ctx context.Context) (http.Handler, error) {
	handler, err := b.PluginBackend.Load(ctx)
	if err != nil {
		return nil, err
	}
	return &definitionsAuthorizedHandler{Handler: handler, access: b.deps.AccessClient}, nil
}

// definitionsAuthorizedHandler authorizes each request to custom.grafana.app
// by RBAC before its handler serves it, whether or not unified storage checks
// the group too, as it does in Grafana Cloud. The manifest's roles grant the actions
// (custom.grafana.app/customapis:<verb> and customkinds), and any role that
// includes them does too.
type definitionsAuthorizedHandler struct {
	http.Handler
	access authlibtypes.AccessClient
}

// Destroy releases the definitions' API server.
func (h *definitionsAuthorizedHandler) Destroy() {
	if d, ok := h.Handler.(destroyer); ok {
		d.Destroy()
	}
}

func (h *definitionsAuthorizedHandler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	allowed, reason, err := authorizeDefinitions(req, h.access)
	if err != nil {
		_ = errhttp.Write(req.Context(), apierrors.NewInternalError(fmt.Errorf("checking access: %w", err)), w)
		return
	}
	if !allowed {
		info, _ := request.RequestInfoFrom(req.Context())
		var gr schema.GroupResource
		var name string
		if info != nil {
			gr, name = schema.GroupResource{Group: info.APIGroup, Resource: info.Resource}, info.Name
		}
		_ = errhttp.Write(req.Context(), apierrors.NewForbidden(gr, name, errors.New(reason)), w)
		return
	}
	h.Handler.ServeHTTP(w, req)
}

// authorizeDefinitions decides a request to custom.grafana.app. Discovery and
// OpenAPI need no permission. Grafana's own service identity is allowed, an
// access policy needs the action in its token, and anyone else needs it from
// their roles.
func authorizeDefinitions(req *http.Request, access authlibtypes.AccessClient) (bool, string, error) {
	info, ok := request.RequestInfoFrom(req.Context())
	if !ok || info == nil || !info.IsResourceRequest {
		return true, "", nil
	}
	requester, err := identity.GetRequester(req.Context())
	if err != nil || requester == nil {
		return false, "a requester is required", nil
	}
	if identity.IsServiceIdentityAuth(requester) {
		return true, "", nil
	}
	if requester.IsIdentityType(authlibtypes.TypeAccessPolicy) {
		verb, ok := rbac.ActionVerb(info.Verb)
		if !ok {
			return false, fmt.Sprintf("verb %q cannot be granted to an access policy", info.Verb), nil
		}
		if authzlib.CheckServicePermissions(requester, info.APIGroup, info.Resource, verb).Allowed {
			return true, "", nil
		}
		return false, fmt.Sprintf("access policy does not grant %s/%s:%s", info.APIGroup, info.Resource, verb), nil
	}
	if access == nil {
		return false, "no access client", nil
	}
	res, err := access.Check(req.Context(), requester, authlibtypes.CheckRequest{
		Verb:        info.Verb,
		Group:       info.APIGroup,
		Resource:    info.Resource,
		Subresource: info.Subresource,
		Namespace:   info.Namespace,
		Name:        info.Name,
	}, "")
	if err != nil {
		return false, "", err
	}
	if !res.Allowed {
		return false, fmt.Sprintf("%s/%s:%s is not granted", info.APIGroup, info.Resource, info.Verb), nil
	}
	return true, "", nil
}

// definitionsManifest is custom.grafana.app's manifest, as the router serves it.
func definitionsManifest() (*app.ManifestData, error) {
	return routerManifest(custommanifest.LocalManifest().ManifestData)
}

// newDefinitionsBackend builds the custom.grafana.app backend. Its app runs
// in this process, called directly for admission, and reads the stored
// definitions it checks against from unified storage.
func newDefinitionsBackend(deps PluginDependencies) (*definitionsBackend, error) {
	manifest, err := definitionsManifest()
	if err != nil {
		return nil, err
	}
	a, err := customapp.New(app.Config{
		ManifestData:   *manifest,
		SpecificConfig: &customapp.Config{Store: storedDefinitions{client: deps.Unified}, Caller: definitionsCaller},
	})
	if err != nil {
		return nil, err
	}
	client := &directAppClient{admission: appadapter.NewAdmissionAdapter(a), conversion: appadapter.NewConversionAdapter(a)}
	// The app is called directly, with no network or plugin process in
	// between, so its calls carry no tokens.
	deps.TokenExchanger, deps.PluginAuth = nil, nil
	key, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	provider := func(context.Context, string) (plugins.Client, appclientv3.Client, error) {
		return nil, client, nil
	}
	// custom.grafana.app is a core group, built from Grafana's own app.
	b, err := buildPluginBackend(customAPIPluginID, manifest, provider, deps, key, true)
	if err != nil {
		return nil, err
	}
	b.source = sourceCustomAPIs
	return &definitionsBackend{PluginBackend: b}, nil
}

// definitionsCaller is who writes a definition, for the definitions app's rule
// that only a CustomAPI's plugin writes it and its kinds and routes. The app
// is called directly, so the request's context reaches it.
func definitionsCaller(ctx context.Context) customapp.Caller {
	requester, err := identity.GetRequester(ctx)
	if err != nil || requester == nil {
		return customapp.Caller{}
	}
	if identity.IsServiceIdentityAuth(requester) {
		return customapp.Caller{Grafana: true}
	}
	return customapp.Caller{Plugin: pluginServiceIdentity(requester)}
}

// pluginServiceIdentity is the ID of the plugin requester is, when the plugin
// calls as its own access policy: its token's service identity is
// plugin:<id> (v3.LocalServiceIdentity). A plugin acting on behalf of a user
// is that user, and is no plugin here.
func pluginServiceIdentity(requester identity.Requester) string {
	if !requester.IsIdentityType(authlibtypes.TypeAccessPolicy) {
		return ""
	}
	for _, s := range requester.GetExtra()[authn.ServiceIdentityKey] {
		if id, ok := strings.CutPrefix(s, v3.LocalServiceIdentity("")); ok && id != "" {
			return id
		}
	}
	return ""
}

// directAppClient calls an app in this process directly, as a plugin client
// would call it over gRPC. The definitions app has no routes.
type directAppClient struct {
	admission  *appadapter.AdmissionAdapter
	conversion *appadapter.ConversionAdapter
}

var _ appclientv3.Client = (*directAppClient)(nil)

func (c *directAppClient) AdmissionReview(ctx context.Context, in *pluginv3.AdmissionReviewRequest) (*pluginv3.AdmissionReviewResponse, error) {
	return c.admission.AdmissionReview(ctx, in)
}

func (c *directAppClient) ConvertObjects(ctx context.Context, in *pluginv3.ConvertObjectsRequest) (*pluginv3.ConvertObjectsResponse, error) {
	return c.conversion.ConvertObjects(ctx, in)
}

func (c *directAppClient) CallRoute(context.Context, *pluginv3.CallRouteRequest) (grpc.ServerStreamingClient[pluginv3.CallRouteResponse], error) {
	return nil, status.Error(codes.Unimplemented, "custom.grafana.app serves no routes")
}

// storedDefinitions is the definitions app's Store: it reads the stored
// definitions from unified storage, as the router's service identity in the
// request's namespace.
type storedDefinitions struct {
	client resourcepb.ResourceStoreClient
}

var _ customapp.Store = storedDefinitions{}

func (s storedDefinitions) GetCustomAPI(ctx context.Context, namespace, name string) (*customv0alpha1.CustomAPI, error) {
	if s.client == nil {
		return nil, fmt.Errorf("no unified storage client")
	}
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	key := &resourcepb.ResourceKey{
		Namespace: namespace,
		Group:     customv0alpha1.APIGroup,
		Resource:  customv0alpha1.CustomAPIKind().Plural(),
		Name:      name,
	}
	res, err := s.client.Read(ctx, &resourcepb.ReadRequest{Key: key})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, apierrors.NewNotFound(schema.GroupResource{Group: key.Group, Resource: key.Resource}, name)
		}
		return nil, fmt.Errorf("reading custom API %s in %s: %w", name, namespace, err)
	}
	var obj customv0alpha1.CustomAPI
	if err := json.Unmarshal(res.Value, &obj); err != nil {
		return nil, fmt.Errorf("decoding custom API %s in %s: %w", name, namespace, err)
	}
	return &obj, nil
}

func (s storedDefinitions) ListCustomKinds(ctx context.Context, namespace string) ([]customv0alpha1.CustomKind, error) {
	if s.client == nil {
		return nil, fmt.Errorf("no unified storage client")
	}
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	return listStored[customv0alpha1.CustomKind](ctx, s.client, namespace, customv0alpha1.CustomKindKind())
}

func (s storedDefinitions) ListCustomPaths(ctx context.Context, namespace string) ([]customv0alpha1.CustomPath, error) {
	if s.client == nil {
		return nil, fmt.Errorf("no unified storage client")
	}
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	return listStored[customv0alpha1.CustomPath](ctx, s.client, namespace, customv0alpha1.CustomPathKind())
}

func (s storedDefinitions) ListCustomComponents(ctx context.Context, namespace string) ([]customv0alpha1.CustomComponents, error) {
	if s.client == nil {
		return nil, fmt.Errorf("no unified storage client")
	}
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	return listStored[customv0alpha1.CustomComponents](ctx, s.client, namespace, customv0alpha1.CustomComponentsKind())
}
