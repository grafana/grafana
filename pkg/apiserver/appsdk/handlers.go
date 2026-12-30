package appsdk

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/admission"
	clientrest "k8s.io/client-go/rest"

	"github.com/grafana/grafana-app-sdk/app"
)

// ErrNoAppSDKApp is returned by App for an installer made with
// NewAppInstallerFromHandlers: its app is a set of handlers, not an app-sdk
// App, and has no background work to run.
var ErrNoAppSDKApp = errors.New("the app is installed from handlers and has no app-sdk App")

// AppHandlers are the calls the installer makes into an app that it installs
// from handlers (NewAppInstallerFromHandlers) instead of an app-sdk App.
// Objects are JSON, in the version their GroupVersionKind names.
type AppHandlers interface {
	// Admit runs the app's admission control for a request. It returns the
	// object to store in place of req.Object, or nil to store it as it is. An
	// error denies the request: an error with an API status is returned with that
	// status, any other as Forbidden.
	//
	// The installer calls Admit in both the mutating and the validating phase
	// that the manifest declares for the kind. In the validating phase it ignores
	// the returned object.
	Admit(ctx context.Context, req *AdmissionRequest) ([]byte, error)

	// Convert converts obj to target, and returns it as JSON.
	Convert(ctx context.Context, obj []byte, target schema.GroupVersionKind) ([]byte, error)

	// CallCustomRoute serves a custom route of the manifest. It returns
	// app.ErrCustomRouteNotFound for a route the app does not serve.
	CallCustomRoute(ctx context.Context, w app.CustomRouteResponseWriter, req *app.CustomRouteRequest) error
}

// AdmissionRequest is an admission request for an AppHandlers.
type AdmissionRequest struct {
	Operation admission.Operation
	Kind      schema.GroupVersionKind
	Namespace string
	// Object is the object in the request, or nil for a delete.
	Object []byte
	// OldObject is the stored object, for an update or a delete.
	OldObject []byte
}

// NewAppInstallerFromHandlers creates an AppInstaller for an app that is a set
// of handlers instead of an app-sdk App, such as an app written with
// grafana-plugin-sdk-go/v3. manifest describes the app's versions, kinds,
// admission and routes; kinds are the app's kinds in every version the
// manifest lists. newHandlers is called once, by InitializeApp, with the
// configuration to call Grafana's API with.
//
// Routes are served without Go types for their responses and request bodies:
// their OpenAPI comes from the manifest alone.
func NewAppInstallerFromHandlers(manifest app.ManifestData, kinds []Kind, newHandlers func(clientrest.Config) (AppHandlers, error)) (*defaultInstaller, error) {
	if newHandlers == nil {
		return nil, errors.New("newHandlers is required")
	}
	byGVK := make(map[schema.GroupVersionKind]Kind, len(kinds))
	for _, k := range kinds {
		if k.ZeroValue == nil || k.ZeroListValue == nil {
			return nil, fmt.Errorf("kind %s has no zero value", k.GroupVersionKind())
		}
		byGVK[k.GroupVersionKind()] = k
	}
	return &defaultInstaller{
		appConfig: app.Config{ManifestData: manifest},
		kindFor: func(kind, version string) (Kind, bool) {
			k, ok := byGVK[schema.GroupVersionKind{Group: manifest.Group, Version: version, Kind: kind}]
			return k, ok
		},
		routeTypes:  noRouteTypes{},
		newHandlers: newHandlers,
	}, nil
}

// noRouteTypes resolves no Go types for custom routes.
type noRouteTypes struct{}

func (noRouteTypes) CustomRouteReturnGoType(string, string, string, string) (goType any, exists bool) {
	return nil, false
}

func (noRouteTypes) CustomRouteQueryGoType(string, string, string, string) (goType runtime.Object, exists bool) {
	return nil, false
}

func (noRouteTypes) CustomRouteRequestBodyGoType(string, string, string, string) (goType any, exists bool) {
	return nil, false
}

// handlersAdmitter runs admission through an AppHandlers. It sends the
// objects in the version of the request, and gives the installer the mutated
// object back as the Go type the scheme decoded the request into.
type handlersAdmitter struct {
	handlers AppHandlers
	scheme   *runtime.Scheme
	codecs   serializer.CodecFactory
}

func (h *handlersAdmitter) mutate(ctx context.Context, a admission.Attributes) (runtime.Object, error) {
	req, err := h.request(a)
	if err != nil {
		return nil, admission.NewForbidden(a, err)
	}
	raw, err := h.handlers.Admit(ctx, req)
	if err != nil {
		return nil, admissionError(a, err)
	}
	if len(raw) == 0 || a.GetObject() == nil {
		return nil, nil
	}
	obj, err := h.decodeAs(raw, a.GetKind(), a.GetObject())
	if err != nil {
		return nil, admission.NewForbidden(a, fmt.Errorf("reading the mutated object: %w", err))
	}
	return obj, nil
}

func (h *handlersAdmitter) validate(ctx context.Context, a admission.Attributes) error {
	req, err := h.request(a)
	if err != nil {
		return admission.NewForbidden(a, err)
	}
	if _, err := h.handlers.Admit(ctx, req); err != nil {
		return admissionError(a, err)
	}
	return nil
}

func (h *handlersAdmitter) request(a admission.Attributes) (*AdmissionRequest, error) {
	switch a.GetOperation() {
	case admission.Create, admission.Update, admission.Delete, admission.Connect:
	default:
		return nil, fmt.Errorf("unknown admission operation: %v", a.GetOperation())
	}
	req := &AdmissionRequest{Operation: a.GetOperation(), Kind: a.GetKind(), Namespace: a.GetNamespace()}
	gv := a.GetKind().GroupVersion()
	var err error
	if obj := a.GetObject(); obj != nil {
		if req.Object, err = h.encode(obj, gv); err != nil {
			return nil, fmt.Errorf("encoding the object: %w", err)
		}
	}
	if old := a.GetOldObject(); old != nil {
		if req.OldObject, err = h.encode(old, gv); err != nil {
			return nil, fmt.Errorf("encoding the old object: %w", err)
		}
	}
	return req, nil
}

// encode encodes obj as JSON in gv, converting it if its Go type is another
// version's: the objects in admission are of the internal version.
func (h *handlersAdmitter) encode(obj runtime.Object, gv schema.GroupVersion) ([]byte, error) {
	return runtime.Encode(h.codecs.LegacyCodec(gv), obj)
}

// decodeAs decodes raw, an object of gvk, into a new object of like's Go
// type, converting it if like is of another version.
func (h *handlersAdmitter) decodeAs(raw []byte, gvk schema.GroupVersionKind, like runtime.Object) (runtime.Object, error) {
	decoded, err := h.scheme.New(gvk)
	if err != nil {
		return nil, err
	}
	if _, _, err := h.codecs.UniversalDeserializer().Decode(raw, &gvk, decoded); err != nil {
		return nil, err
	}
	if reflect.TypeOf(decoded) == reflect.TypeOf(like) {
		return decoded, nil
	}
	out, ok := reflect.TypeAssert[runtime.Object](reflect.New(reflect.TypeOf(like).Elem()))
	if !ok {
		return nil, fmt.Errorf("object (%T) is not a runtime.Object", like)
	}
	if err := h.scheme.Convert(decoded, out, nil); err != nil {
		return nil, err
	}
	return out, nil
}
