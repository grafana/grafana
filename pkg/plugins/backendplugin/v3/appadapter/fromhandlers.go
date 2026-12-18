package appadapter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/health"
	"github.com/grafana/grafana-app-sdk/resource"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
)

// NewApp serves handlers written with grafana-plugin-sdk-go/v3 as an app-sdk
// App, for the embedded API server, which installs apps as app-sdk Apps. It is
// the other direction of Handlers: an app is written once, with v3 handlers,
// and both the router and the embedded API server serve it.
//
// kinds are the app-sdk kinds of the app's objects, in every version: Mutate
// returns the mutated object as the kind's Go type, which the embedded API
// server stores. The App has no background work.
func NewApp(handlers plugin.Handlers, kinds []resource.Kind) app.App {
	return &handlersApp{handlers: handlers, kinds: kinds}
}

type handlersApp struct {
	handlers plugin.Handlers
	kinds    []resource.Kind
}

var _ app.App = (*handlersApp)(nil)

func (a *handlersApp) ManagedKinds() []resource.Kind { return a.kinds }

func (a *handlersApp) Runner() app.Runnable { return noRunner{} }

func (a *handlersApp) PrometheusCollectors() []prometheus.Collector { return nil }

func (a *handlersApp) HealthChecks() []health.Check { return nil }

// Mutate runs the app's admission and returns the object it stores.
func (a *handlersApp) Mutate(ctx context.Context, req *app.AdmissionRequest) (*app.MutatingResponse, error) {
	kind, res, err := a.admit(ctx, req)
	if err != nil {
		return nil, err
	}
	if len(res.GetObjectBytes()) == 0 {
		return &app.MutatingResponse{UpdatedObject: req.Object}, nil
	}
	obj, err := decodeObject(kind, res.GetObjectBytes())
	if err != nil {
		return nil, fmt.Errorf("reading the mutated %s: %w", req.Kind, err)
	}
	return &app.MutatingResponse{UpdatedObject: obj}, nil
}

// Validate runs the app's admission and returns why it denies the request.
// v3 admission mutates and validates in one call, so the embedded API server
// calls it for both.
func (a *handlersApp) Validate(ctx context.Context, req *app.AdmissionRequest) error {
	_, _, err := a.admit(ctx, req)
	return err
}

func (a *handlersApp) admit(ctx context.Context, req *app.AdmissionRequest) (resource.Kind, *pluginproto.AdmissionReviewResponse, error) {
	if a.handlers.Admission == nil {
		return resource.Kind{}, nil, app.ErrNotImplemented
	}
	kind, ok := a.kind(req.Group, req.Version, req.Kind)
	if !ok {
		return resource.Kind{}, nil, fmt.Errorf("the app does not manage %s/%s %s", req.Group, req.Version, req.Kind)
	}
	review := pluginproto.AdmissionReviewRequest_builder{
		Kind:      pluginproto.GroupVersionKind_builder{Group: new(req.Group), Version: new(req.Version), Kind: new(req.Kind)}.Build(),
		Operation: new(admissionOperation(req.Action)),
	}
	for _, o := range []struct {
		obj resource.Object
		set *[]byte
	}{{req.Object, &review.ObjectBytes}, {req.OldObject, &review.OldObjectBytes}} {
		if o.obj == nil {
			continue
		}
		raw, err := encodeObject(kind, o.obj)
		if err != nil {
			return kind, nil, err
		}
		*o.set = raw
		if review.Namespace == nil {
			review.Namespace = new(o.obj.GetNamespace())
		}
	}
	res, err := a.handlers.Admission.AdmissionReview(ctx, review.Build())
	if err != nil {
		return kind, nil, err
	}
	if !res.GetAllowed() {
		if res.GetError() == nil {
			return kind, nil, apierrors.NewForbidden(kind.GroupVersionResource().GroupResource(), "", errors.New("denied by the app"))
		}
		return kind, nil, fromStatusResult(res.GetError())
	}
	return kind, res, nil
}

func (a *handlersApp) kind(group, version, kind string) (resource.Kind, bool) {
	for _, k := range a.kinds {
		if k.Group() == group && k.Version() == version && k.Kind() == kind {
			return k, true
		}
	}
	return resource.Kind{}, false
}

// Convert converts an object with the app's conversion handler.
func (a *handlersApp) Convert(ctx context.Context, req app.ConversionRequest) (*app.RawObject, error) {
	if a.handlers.Conversion == nil {
		return nil, app.ErrNotImplemented
	}
	target := req.TargetGVK
	res, err := a.handlers.Conversion.ConvertObjects(ctx, pluginproto.ConvertObjectsRequest_builder{
		Target:  pluginproto.GroupVersionKind_builder{Group: new(target.Group), Version: new(target.Version), Kind: new(target.Kind)}.Build(),
		Objects: [][]byte{req.Raw.Raw},
	}.Build())
	if err != nil {
		return nil, err
	}
	if res.GetError() != nil {
		return nil, fromStatusResult(res.GetError())
	}
	if len(res.GetConverted()) != 1 {
		return nil, fmt.Errorf("converting to %s returned %d objects, not 1", target, len(res.GetConverted()))
	}
	return &app.RawObject{Raw: res.GetConverted()[0].GetRaw(), Encoding: resource.KindEncodingJSON}, nil
}

// CallCustomRoute serves a route with the app's route handler.
func (a *handlersApp) CallCustomRoute(ctx context.Context, w app.CustomRouteResponseWriter, req *app.CustomRouteRequest) error {
	if a.handlers.RouteHandler == nil {
		return app.ErrCustomRouteNotFound
	}
	id := req.ResourceIdentifier
	call := pluginproto.CallRouteRequest_builder{
		Group: new(id.Group), Version: new(id.Version), Namespace: new(id.Namespace),
		Path: new(req.Path), Method: new(req.Method), Headers: toStringLists(req.Headers),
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
	stream := &routeWriter{ctx: ctx, w: w}
	if err := a.handlers.RouteHandler.CallRoute(call.Build(), stream); err != nil {
		return err
	}
	if !stream.started {
		w.WriteHeader(http.StatusOK)
	}
	return nil
}

// routeWriter writes a route's streamed response to an HTTP response.
type routeWriter struct {
	grpc.ServerStream
	ctx     context.Context
	w       http.ResponseWriter
	started bool
}

func (s *routeWriter) Context() context.Context { return s.ctx }

func (s *routeWriter) SetHeader(metadata.MD) error  { return nil }
func (s *routeWriter) SendHeader(metadata.MD) error { return nil }
func (s *routeWriter) SetTrailer(metadata.MD)       {}

func (s *routeWriter) Send(res *pluginproto.CallRouteResponse) error {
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

func toStringLists(h http.Header) map[string]*pluginproto.StringList {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]*pluginproto.StringList, len(h))
	for name, values := range h {
		out[name] = pluginproto.StringList_builder{Values: values}.Build()
	}
	return out
}

func admissionOperation(action resource.AdmissionAction) pluginproto.AdmissionReviewRequest_Operation {
	switch action {
	case resource.AdmissionActionCreate:
		return pluginproto.AdmissionReviewRequest_OPERATION_CREATE
	case resource.AdmissionActionUpdate:
		return pluginproto.AdmissionReviewRequest_OPERATION_UPDATE
	case resource.AdmissionActionDelete:
		return pluginproto.AdmissionReviewRequest_OPERATION_DELETE
	default:
		return pluginproto.AdmissionReviewRequest_OPERATION_UNSPECIFIED
	}
}

// fromStatusResult is the API error a v3 status result describes, the reverse
// of toStatusResult.
func fromStatusResult(r *pluginproto.StatusResult) error {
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

type noRunner struct{}

func (noRunner) Run(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

// APIClientFor returns a client for Grafana's API that calls it with
// kubeConfig, the configuration the embedded API server gives an app. The
// router gives the same handlers a client that acts as the caller instead.
func APIClientFor(kubeConfig rest.Config) (resourceclient.APIClient, error) {
	httpClient, err := rest.HTTPClientFor(&kubeConfig)
	if err != nil {
		return nil, err
	}
	return resourceclient.NewHTTPAPIClient(kubeConfig.Host, httpClient)
}
