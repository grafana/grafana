package appsdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apiserver/pkg/admission"
	clientrest "k8s.io/client-go/rest"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/conversion"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin"
	v3resource "github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
	"github.com/grafana/grafana/pkg/apimachinery/manifestcompat"
)

// NewV3AppInstaller returns an installer for an app written with
// grafana-plugin-sdk-go/v3, from its v3 generated manifest, its v3 kinds and
// its v3 handlers. The installer registers and stores the v3 Go types, and
// calls the handlers for admission, conversion and custom routes. The app
// needs no grafana-app-sdk generated types.
//
// kinds are the app's kinds in every version the manifest lists. Their
// resource names and scopes come from the manifest. newHandlers is called once,
// when the installer initializes the app, with a client that calls Grafana's
// API with the configuration the embedded API server gives the app; it is nil
// when that configuration has no host. A nil newHandlers serves the app from
// its manifest alone.
//
//nolint:revive
func NewV3AppInstaller(manifest sdkmanifest.GroupDefinition, kinds []v3resource.Kind, newHandlers func(api resourceclient.APIClient) (plugin.Handlers, error)) (*defaultInstaller, error) {
	md, err := V3ManifestData(manifest)
	if err != nil {
		return nil, err
	}
	installKinds, err := KindsFromV3(md, kinds)
	if err != nil {
		return nil, err
	}
	return NewAppInstallerFromHandlers(*md, installKinds, func(cfg clientrest.Config) (AppHandlers, error) {
		var handlers plugin.Handlers
		if newHandlers != nil {
			var api resourceclient.APIClient
			var err error
			if cfg.Host != "" {
				httpClient, err := clientrest.HTTPClientFor(&cfg)
				if err != nil {
					return nil, err
				}
				if api, err = resourceclient.NewHTTPAPIClient(cfg.Host, httpClient); err != nil {
					return nil, err
				}
			}
			handlers, err = newHandlers(api)
			if err != nil {
				return nil, err
			}
		}
		for _, kind := range manifest.Kinds {
			if len(kind.Hooks.Conversions) == 0 {
				continue
			}
			converter, err := conversion.New(manifest, handlers.Conversion)
			if err != nil {
				return nil, err
			}
			handlers.Conversion = converter
			break
		}
		return V3Handlers(handlers), nil
	})
}

// V3ManifestData converts one plugin SDK group to the app SDK manifest
// used by the installer.
func V3ManifestData(group sdkmanifest.GroupDefinition) (*app.ManifestData, error) {
	return manifestcompat.CoreAppManifest(group)
}

// KindsFromV3 describes grafana-plugin-sdk-go/v3 kinds for the installer. The
// resource name and scope of each kind come from its entry in manifest, so that
// they do not depend on the SDK kind's resource and scope fields. Subresources are
// the fields of the kind's Go type besides metadata and spec.
func KindsFromV3(manifest *app.ManifestData, kinds []v3resource.Kind) ([]Kind, error) {
	out := make([]Kind, 0, len(kinds))
	for _, k := range kinds {
		if k.Group != manifest.Group {
			return nil, fmt.Errorf("kind %s is not in the manifest's group %s", k.GroupVersionKind(), manifest.Group)
		}
		mk, ok := manifestVersionKind(manifest, k.Version, k.Kind)
		if !ok {
			return nil, fmt.Errorf("kind %s is not in the manifest", k.GroupVersionKind())
		}
		resourceName := mk.Resource
		if resourceName == "" {
			resourceName = strings.ToLower(mk.Plural)
		}
		if resourceName == "" {
			return nil, fmt.Errorf("kind %s has no resource name in the manifest", k.GroupVersionKind())
		}
		if k.NewObject == nil || k.NewList == nil {
			return nil, fmt.Errorf("kind %s requires NewObject and NewList", k.GroupVersionKind())
		}
		kind := Kind{
			Group:         k.Group,
			Version:       k.Version,
			Kind:          k.Kind,
			Plural:        resourceName,
			Namespaced:    !strings.EqualFold(mk.Scope, "Cluster"),
			Subresources:  StructSubresources(k.NewObject()),
			ZeroValue:     k.NewObject,
			ZeroListValue: func() runtime.Object { return k.NewList() },
		}
		for _, f := range k.SelectableFields {
			kind.SelectableFields = append(kind.SelectableFields, SelectableField{
				FieldSelector:  f.FieldSelector,
				FieldValueFunc: f.FieldValueFunc,
			})
		}
		out = append(out, kind)
	}
	return out, nil
}

func manifestVersionKind(manifest *app.ManifestData, version, kind string) (app.ManifestVersionKind, bool) {
	for _, v := range manifest.Versions {
		if v.Name != version {
			continue
		}
		for _, k := range v.Kinds {
			if k.Kind == kind {
				return k, true
			}
		}
	}
	return app.ManifestVersionKind{}, false
}

// V3Handlers returns grafana-plugin-sdk-go/v3 handlers as the installer calls
// them. It calls them directly, in the caller's context, which carries the
// caller's identity: the installer runs in the embedded API server, after its
// authentication and authorization.
func V3Handlers(h plugin.Handlers) AppHandlers {
	return v3Handlers{h: h}
}

// ErrNoPluginHandlers is returned by PluginHandlers for an app that is not
// written with grafana-plugin-sdk-go/v3.
var ErrNoPluginHandlers = errors.New("the app has no grafana-plugin-sdk-go/v3 handlers")

// PluginHandlersInstaller is an AppInstaller that can give the
// grafana-plugin-sdk-go/v3 handlers of its app, so that a host can serve them
// over the plugin protocol. The installers NewV3AppInstaller returns implement
// it. A type that wraps an installer by embedding AppInstaller does not.
type PluginHandlersInstaller interface {
	AppInstaller
	// PluginHandlers returns the handlers the app was installed with. It
	// returns ErrAppNotInitialized before InitializeApp, and ErrNoPluginHandlers
	// for an app that is not written with grafana-plugin-sdk-go/v3.
	PluginHandlers() (plugin.Handlers, error)
}

var _ PluginHandlersInstaller = (*defaultInstaller)(nil)

// PluginHandlers returns the handlers of an app installed with
// NewV3AppInstaller.
func (r *defaultInstaller) PluginHandlers() (plugin.Handlers, error) {
	r.appMux.Lock()
	defer r.appMux.Unlock()
	if r.newHandlers == nil {
		return plugin.Handlers{}, ErrNoPluginHandlers
	}
	if r.handlers == nil {
		return plugin.Handlers{}, ErrAppNotInitialized
	}
	h, ok := r.handlers.(v3Handlers)
	if !ok {
		return plugin.Handlers{}, ErrNoPluginHandlers
	}
	return h.h, nil
}

type v3Handlers struct {
	h plugin.Handlers
}

// Admit runs the app's admission handler. An app without one, and a connect
// request, which the v3 protocol does not carry, are allowed.
func (h v3Handlers) Admit(ctx context.Context, req *AdmissionRequest) ([]byte, error) {
	if h.h.Admission == nil {
		return nil, nil
	}
	op, ok := v3AdmissionOperation(req.Operation)
	if !ok {
		return nil, nil
	}
	res, err := h.h.Admission.AdmissionReview(ctx, pluginproto.AdmissionReviewRequest_builder{
		Kind:           v3GVK(req.Kind),
		Operation:      new(op),
		Namespace:      new(req.Namespace),
		ObjectBytes:    req.Object,
		OldObjectBytes: req.OldObject,
	}.Build())
	if err != nil {
		return nil, err
	}
	if !res.GetAllowed() {
		if res.GetError() == nil {
			return nil, apierrors.NewForbidden(schema.GroupResource{Group: req.Kind.Group, Resource: req.Kind.Kind}, "", errors.New("denied by the app"))
		}
		return nil, v3StatusError(res.GetError())
	}
	return res.GetObjectBytes(), nil
}

// Convert runs the app's conversion handler. Without one, an object can only
// be "converted" to its own version.
func (h v3Handlers) Convert(ctx context.Context, obj []byte, target schema.GroupVersionKind) ([]byte, error) {
	if h.h.Conversion == nil {
		var meta struct {
			APIVersion string `json:"apiVersion"`
		}
		if err := json.Unmarshal(obj, &meta); err == nil && meta.APIVersion == target.GroupVersion().String() {
			return obj, nil
		}
		return nil, apierrors.NewBadRequest(fmt.Sprintf("the app converts no objects to %s", target))
	}
	res, err := h.h.Conversion.ConvertObjects(ctx, pluginproto.ConvertObjectsRequest_builder{
		Target:  v3GVK(target),
		Objects: [][]byte{obj},
	}.Build())
	if err != nil {
		return nil, err
	}
	if res.GetError() != nil {
		return nil, v3StatusError(res.GetError())
	}
	if len(res.GetConverted()) != 1 {
		return nil, fmt.Errorf("converting to %s returned %d objects, not 1", target, len(res.GetConverted()))
	}
	return res.GetConverted()[0].GetRaw(), nil
}

// CallCustomRoute serves a route with the app's route handler, and writes its
// streamed response to w.
func (h v3Handlers) CallCustomRoute(ctx context.Context, w app.CustomRouteResponseWriter, req *app.CustomRouteRequest) error {
	if h.h.CallRoute == nil {
		return app.ErrCustomRouteNotFound
	}
	id := req.ResourceIdentifier
	call := pluginproto.CallRouteRequest_builder{
		Group: new(id.Group), Version: new(id.Version), Namespace: new(id.Namespace),
		Path: new(req.Path), Method: new(req.Method), Headers: v3StringLists(req.Headers),
	}
	if req.URL != nil {
		call.Url = new(req.URL.RequestURI())
	}
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return apierrors.NewBadRequest(fmt.Sprintf("reading the request body: %v", err))
		}
		call.Body = body
	}
	if id.Name != "" {
		parent := pluginproto.ResourceObject_builder{
			Group: new(id.Group), Version: new(id.Version), Kind: new(id.Kind), Namespace: new(id.Namespace), Name: new(id.Name),
		}
		if req.Parent != nil {
			parent.Raw = req.Parent.Raw
		}
		call.Resource = parent.Build()
	}
	stream := &v3RouteWriter{ctx: ctx, w: w}
	if err := h.h.CallRoute.CallRoute(call.Build(), stream); err != nil {
		return err
	}
	if !stream.started {
		w.WriteHeader(http.StatusOK)
	}
	return nil
}

// v3RouteWriter writes a route's streamed response to an HTTP response.
type v3RouteWriter struct {
	grpc.ServerStream
	ctx     context.Context
	w       http.ResponseWriter
	started bool
}

func (s *v3RouteWriter) Context() context.Context { return s.ctx }

func (s *v3RouteWriter) SetHeader(metadata.MD) error  { return nil }
func (s *v3RouteWriter) SendHeader(metadata.MD) error { return nil }
func (s *v3RouteWriter) SetTrailer(metadata.MD)       {}

func (s *v3RouteWriter) Send(res *pluginproto.CallRouteResponse) error {
	if !s.started {
		s.started = true
		for name, values := range res.GetHeaders() {
			for _, value := range values.GetValues() {
				s.w.Header().Add(name, value)
			}
		}
		code := int(res.GetCode())
		if code == 0 {
			code = http.StatusOK
		}
		s.w.WriteHeader(code)
	}
	if len(res.GetBody()) > 0 {
		if _, err := s.w.Write(res.GetBody()); err != nil {
			return err
		}
	}
	if f, ok := s.w.(http.Flusher); ok {
		f.Flush()
	}
	return nil
}

func v3StringLists(h http.Header) map[string]*pluginproto.StringList {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]*pluginproto.StringList, len(h))
	for name, values := range h {
		out[name] = pluginproto.StringList_builder{Values: values}.Build()
	}
	return out
}

func v3GVK(gvk schema.GroupVersionKind) *pluginproto.GroupVersionKind {
	return pluginproto.GroupVersionKind_builder{Group: new(gvk.Group), Version: new(gvk.Version), Kind: new(gvk.Kind)}.Build()
}

func v3AdmissionOperation(op admission.Operation) (pluginproto.AdmissionReviewRequest_Operation, bool) {
	switch op {
	case admission.Create:
		return pluginproto.AdmissionReviewRequest_OPERATION_CREATE, true
	case admission.Update:
		return pluginproto.AdmissionReviewRequest_OPERATION_UPDATE, true
	case admission.Delete:
		return pluginproto.AdmissionReviewRequest_OPERATION_DELETE, true
	default:
		return pluginproto.AdmissionReviewRequest_OPERATION_UNSPECIFIED, false
	}
}

// v3StatusError is the API error a v3 status result describes.
func v3StatusError(r *pluginproto.StatusResult) error {
	status := metav1.Status{
		Status:  r.GetStatus(),
		Message: r.GetMessage(),
		Reason:  metav1.StatusReason(r.GetReason()),
		Code:    r.GetCode(),
	}
	if status.Status == "" {
		status.Status = metav1.StatusFailure
	}
	if status.Code == 0 {
		status.Code = http.StatusInternalServerError
	}
	if d := r.GetDetails(); d != nil {
		status.Details = &metav1.StatusDetails{
			Name: d.GetName(), Group: d.GetGroup(), Kind: d.GetKind(), UID: types.UID(d.GetUid()),
			RetryAfterSeconds: d.GetRetryAfterSeconds(),
		}
		for _, c := range d.GetCauses() {
			status.Details.Causes = append(status.Details.Causes, metav1.StatusCause{
				Type: metav1.CauseType(c.GetReason()), Message: c.GetMessage(), Field: c.GetField(),
			})
		}
	}
	return &apierrors.StatusError{ErrStatus: status}
}
