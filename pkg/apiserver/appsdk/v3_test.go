package appsdk

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/authentication/user"
	genericregistry "k8s.io/apiserver/pkg/registry/generic/registry"
	genericapiserver "k8s.io/apiserver/pkg/server"
	clientrest "k8s.io/client-go/rest"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin"
	v3resource "github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
)

// The widget app is a v3 app in two versions, with Go types as
// grafana-plugin-sdk-go/v3 generates them: without subresource accessors.

const widgetGroup = "widget.grafana.app"

type widgetSpec struct {
	Title string `json:"title"`
}

type widgetStatus struct {
	State string `json:"state,omitempty"`
}

type widgetV1 struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              widgetSpec   `json:"spec"`
	Status            widgetStatus `json:"status"`
}

func (o *widgetV1) DeepCopyObject() runtime.Object {
	cpy := *o
	o.DeepCopyInto(&cpy.ObjectMeta)
	return &cpy
}

func (o *widgetV1) GetSpec() any { return o.Spec }

func (o *widgetV1) SetSpec(spec any) error {
	cast, ok := spec.(widgetSpec)
	if !ok {
		return errors.New("not a widget spec")
	}
	o.Spec = cast
	return nil
}

type widgetV0 struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              widgetSpec   `json:"spec"`
	Status            widgetStatus `json:"status"`
}

func (o *widgetV0) DeepCopyObject() runtime.Object {
	cpy := *o
	o.DeepCopyInto(&cpy.ObjectMeta)
	return &cpy
}

var widgetKinds = []v3resource.Kind{
	{
		Group: widgetGroup, Version: "v0alpha1", Kind: "Widget",
		NewObject: func() runtime.Object { return &widgetV0{} },
		NewList:   func() v3resource.ListObject { return &v3resource.TypedList[*widgetV0]{} },
	},
	{
		Group: widgetGroup, Version: "v1", Kind: "Widget",
		NewObject: func() runtime.Object { return &widgetV1{} },
		NewList:   func() v3resource.ListObject { return &v3resource.TypedList[*widgetV1]{} },
		SelectableFields: []v3resource.SelectableField{{
			FieldSelector:  ".spec.title",
			FieldValueFunc: func(obj runtime.Object) (string, error) { return obj.(*widgetV1).Spec.Title, nil },
		}},
	},
}

func widgetManifest() sdkmanifest.GroupDefinition {
	handler := &sdkmanifest.HookHandler{Engine: "plugin"}
	return sdkmanifest.GroupDefinition{
		Group: widgetGroup, PreferredVersion: "v1",
		Versions: []sdkmanifest.VersionDefinition{{Name: "v0alpha1", Served: true}, {Name: "v1", Served: true}},
		Kinds: map[string]sdkmanifest.KindDefinition{"Widget": {
			Plural: "Widgets", Resource: "widgets",
			Versions: map[string]sdkmanifest.VersionedKindDefinition{"v0alpha1": {}, "v1": {}},
			Hooks: sdkmanifest.KindHooks{
				Conversions: []sdkmanifest.ObjectConversion{{Engine: "plugin"}},
				Mutation:    &sdkmanifest.AdmissionHook{Default: handler, Operations: []sdkmanifest.AdmissionOperation{"CREATE"}},
				Validation:  []sdkmanifest.AdmissionHook{{Default: handler, Operations: []sdkmanifest.AdmissionOperation{"CREATE", "UPDATE"}}},
			},
		}},
	}
}

// widgetConversion converts widgets by changing apiVersion: the versions have
// the same schema.
type widgetConversion struct {
	pluginproto.UnimplementedConversionServiceServer
	targets []string
}

func (c *widgetConversion) ConvertObjects(_ context.Context, req *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
	c.targets = append(c.targets, req.GetTarget().GetVersion())
	converted := make([]*pluginproto.ConvertObjectsResponse_Object, 0, len(req.GetObjects()))
	for _, raw := range req.GetObjects() {
		fields := map[string]any{}
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
		fields["apiVersion"] = widgetGroup + "/" + req.GetTarget().GetVersion()
		b, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		converted = append(converted, pluginproto.ConvertObjectsResponse_Object_builder{Raw: b}.Build())
	}
	return pluginproto.ConvertObjectsResponse_builder{Converted: converted}.Build(), nil
}

// titleAdmission upper-cases the title on create, and denies a title of BAD
// with the title as the invalid field.
type titleAdmission struct {
	pluginproto.UnimplementedAdmissionServiceServer
	calls []*pluginproto.AdmissionReviewRequest
}

func (a *titleAdmission) AdmissionReview(_ context.Context, req *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	a.calls = append(a.calls, req)
	obj := map[string]any{}
	if err := json.Unmarshal(req.GetObjectBytes(), &obj); err != nil {
		return nil, err
	}
	spec, _ := obj["spec"].(map[string]any)
	title, _ := spec["title"].(string)
	if title == "BAD" {
		return pluginproto.AdmissionReviewResponse_builder{
			Allowed: new(false),
			Error: pluginproto.StatusResult_builder{
				Status: new("Failure"), Code: new(int32(http.StatusUnprocessableEntity)), Reason: new("Invalid"), Message: new("bad title"),
				Details: pluginproto.StatusDetails_builder{Causes: []*pluginproto.StatusCause{
					pluginproto.StatusCause_builder{Reason: new("FieldValueInvalid"), Field: new("spec.title"), Message: new("bad title")}.Build(),
				}}.Build(),
			}.Build(),
		}.Build(), nil
	}
	res := pluginproto.AdmissionReviewResponse_builder{Allowed: new(true)}
	if req.GetOperation() == pluginproto.AdmissionReviewRequest_OPERATION_CREATE {
		spec["title"] = strings.ToUpper(title)
		raw, err := json.Marshal(obj)
		if err != nil {
			return nil, err
		}
		res.ObjectBytes = raw
	}
	return res.Build(), nil
}

// widgetRoutes answers every route with 201 and the path it was called with.
type widgetRoutes struct {
	pluginproto.UnimplementedRouteServiceServer
}

func (widgetRoutes) CallRoute(req *pluginproto.CallRouteRequest, stream grpc.ServerStreamingServer[pluginproto.CallRouteResponse]) error {
	return stream.Send(pluginproto.CallRouteResponse_builder{
		Code:    new(int32(http.StatusCreated)),
		Headers: map[string]*pluginproto.StringList{"X-Widget": pluginproto.StringList_builder{Values: []string{req.GetResource().GetName()}}.Build()},
		Body:    []byte(req.GetPath()),
	}.Build())
}

type widgetApp struct {
	installer  *defaultInstaller
	scheme     *runtime.Scheme
	admission  *titleAdmission
	conversion *widgetConversion
}

func newWidgetApp(t *testing.T) widgetApp {
	t.Helper()
	w := widgetApp{admission: &titleAdmission{}, conversion: &widgetConversion{}}
	var gotAPI resourceclient.APIClient
	installer, err := NewV3AppInstaller(widgetManifest(), widgetKinds, func(api resourceclient.APIClient) (plugin.Handlers, error) {
		gotAPI = api
		return plugin.Handlers{Admission: w.admission, Conversion: w.conversion, CallRoute: widgetRoutes{}}, nil
	})
	require.NoError(t, err)
	w.installer = installer
	w.scheme = newScheme()
	require.NoError(t, installer.AddToScheme(w.scheme))
	require.NoError(t, installer.InitializeApp(clientrest.Config{}))
	assert.Nil(t, gotAPI, "no host, no API client")
	return w
}

func TestV3ManifestData(t *testing.T) {
	md, err := V3ManifestData(widgetManifest())
	require.NoError(t, err)
	assert.Equal(t, widgetGroup, md.Group)
	assert.Equal(t, "v1", md.PreferredVersion)
	require.Len(t, md.Versions, 2)
	k := md.Versions[1].Kinds[0]
	assert.Equal(t, "widgets", k.Resource)
	assert.True(t, k.Conversion)
	require.NotNil(t, k.Admission)
	assert.Equal(t, []app.AdmissionOperation{app.AdmissionOperationCreate}, k.Admission.Mutation.Operations)

	_, err = V3ManifestData(sdkmanifest.GroupDefinition{})
	assert.Error(t, err)
}

func TestKindsFromV3(t *testing.T) {
	md, err := V3ManifestData(widgetManifest())
	require.NoError(t, err)
	kinds, err := KindsFromV3(md, widgetKinds)
	require.NoError(t, err)
	require.Len(t, kinds, 2)
	v1 := kinds[1]
	assert.Equal(t, schema.GroupVersionKind{Group: widgetGroup, Version: "v1", Kind: "Widget"}, v1.GroupVersionKind())
	assert.Equal(t, "widgets", v1.Plural, "the resource name comes from the manifest")
	assert.True(t, v1.Namespaced)
	assert.Equal(t, []string{"status"}, v1.Subresources)
	assert.IsType(t, &widgetV1{}, v1.ZeroValue())
	assert.IsType(t, &v3resource.TypedList[*widgetV1]{}, v1.ZeroListValue())
	require.Len(t, v1.SelectableFields, 1)

	missingObject, missingList := widgetKinds[1], widgetKinds[1]
	missingObject.NewObject = nil
	missingList.NewList = nil
	for _, k := range []v3resource.Kind{missingObject, missingList} {
		_, err := KindsFromV3(md, []v3resource.Kind{k})
		require.ErrorContains(t, err, "requires NewObject and NewList")
	}

	md.Versions[1].Kinds[0].Scope = "Cluster"
	kinds, err = KindsFromV3(md, widgetKinds)
	require.NoError(t, err)
	assert.False(t, kinds[1].Namespaced)

	md.Versions = md.Versions[:1]
	_, err = KindsFromV3(md, widgetKinds)
	assert.ErrorContains(t, err, "is not in the manifest")
}

func TestNewV3AppInstaller(t *testing.T) {
	w := newWidgetApp(t)

	for gvk, want := range map[schema.GroupVersionKind]runtime.Object{
		{Group: widgetGroup, Version: "v1", Kind: "Widget"}:                       &widgetV1{},
		{Group: widgetGroup, Version: "v0alpha1", Kind: "Widget"}:                 &widgetV0{},
		{Group: widgetGroup, Version: runtime.APIVersionInternal, Kind: "Widget"}: &widgetV1{},
	} {
		obj, err := w.scheme.New(gvk)
		require.NoError(t, err, gvk)
		assert.IsType(t, want, obj, gvk)
	}

	assert.ErrorIs(t, w.installer.InitializeApp(clientrest.Config{}), ErrAppAlreadyInitialized)
	_, err := w.installer.App()
	assert.ErrorIs(t, err, ErrNoAppSDKApp)
	assert.Equal(t, widgetGroup, w.installer.ManifestData().Group)
}

func TestV3AppInstaller_NoHandlers(t *testing.T) {
	installer, err := NewV3AppInstaller(widgetManifest(), widgetKinds, nil)
	require.NoError(t, err)
	require.NoError(t, installer.AddToScheme(newScheme()))
	require.NoError(t, installer.InitializeApp(clientrest.Config{}))

	plugin, err := installer.AdmissionPlugin()(nil)
	require.NoError(t, err)
	obj := &widgetV1{Spec: widgetSpec{Title: "mine"}}
	a := admission.NewAttributesRecord(obj, nil, schema.GroupVersionKind{Group: widgetGroup, Version: "v1", Kind: "Widget"}, "default", "w",
		schema.GroupVersionResource{Group: widgetGroup, Version: "v1", Resource: "widgets"}, "", admission.Create, nil, false, &user.DefaultInfo{})
	require.NoError(t, plugin.(admission.MutationInterface).Admit(t.Context(), a, nil), "an app without admission allows every request")
	require.NoError(t, plugin.(admission.ValidationInterface).Validate(t.Context(), a, nil))
	assert.Equal(t, "mine", obj.Spec.Title)

	err = installer.callCustomRoute(t.Context(), httptest.NewRecorder(), &app.CustomRouteRequest{Path: "x"})
	assert.ErrorIs(t, err, app.ErrCustomRouteNotFound)
}

func TestV3AppInstaller_Conversion(t *testing.T) {
	w := newWidgetApp(t)
	codecs := serializer.NewCodecFactory(w.scheme)
	in := []byte(`{"apiVersion":"widget.grafana.app/v0alpha1","kind":"Widget","metadata":{"name":"w","namespace":"default"},"spec":{"title":"Mine"}}`)

	obj, err := runtime.Decode(codecs.UniversalDecoder(schema.GroupVersion{Group: widgetGroup, Version: "v1"}), in)
	require.NoError(t, err)
	converted, ok := obj.(*widgetV1)
	require.True(t, ok, "%T", obj)
	assert.Equal(t, "Mine", converted.Spec.Title)
	assert.Equal(t, "w", converted.Name)

	out, err := runtime.Encode(codecs.LegacyCodec(schema.GroupVersion{Group: widgetGroup, Version: "v0alpha1"}), converted)
	require.NoError(t, err)
	back := map[string]any{}
	require.NoError(t, json.Unmarshal(out, &back))
	assert.Equal(t, "widget.grafana.app/v0alpha1", back["apiVersion"])
	assert.Equal(t, []string{"v1", "v0alpha1"}, w.conversion.targets)
}

func TestV3AppInstaller_Admission(t *testing.T) {
	w := newWidgetApp(t)
	plugin, err := w.installer.AdmissionPlugin()(nil)
	require.NoError(t, err)
	mutating := plugin.(admission.MutationInterface)
	validating := plugin.(admission.ValidationInterface)

	attrs := func(obj, old runtime.Object, version string, op admission.Operation) admission.Attributes {
		gv := schema.GroupVersion{Group: widgetGroup, Version: version}
		return admission.NewAttributesRecord(obj, old, gv.WithKind("Widget"), "default", "w", gv.WithResource("widgets"), "", op, nil, false, &user.DefaultInfo{Name: "tester"})
	}
	widget := func(title string) *widgetV1 {
		return &widgetV1{ObjectMeta: metav1.ObjectMeta{Name: "w", Namespace: "default"}, Spec: widgetSpec{Title: title}}
	}

	t.Run("mutate and validate", func(t *testing.T) {
		obj := widget("mine")
		a := attrs(obj, nil, "v1", admission.Create)
		require.NoError(t, mutating.Admit(t.Context(), a, nil))
		assert.Equal(t, "MINE", obj.Spec.Title, "the mutated object is stored")
		require.NoError(t, validating.Validate(t.Context(), a, nil))

		last := w.admission.calls[len(w.admission.calls)-1]
		assert.Equal(t, "v1", last.GetKind().GetVersion())
		assert.Equal(t, "default", last.GetNamespace())
		assert.Contains(t, string(last.GetObjectBytes()), `"apiVersion":"widget.grafana.app/v1"`)
	})

	t.Run("a request in another version is sent in that version", func(t *testing.T) {
		// The object of a v0alpha1 request is of the internal version: v1's Go type.
		obj := widget("older")
		require.NoError(t, mutating.Admit(t.Context(), attrs(obj, nil, "v0alpha1", admission.Create), nil))
		assert.Equal(t, "OLDER", obj.Spec.Title, "converted back into the Go type the scheme decoded")
		last := w.admission.calls[len(w.admission.calls)-1]
		assert.Equal(t, "v0alpha1", last.GetKind().GetVersion())
		assert.Contains(t, string(last.GetObjectBytes()), `"apiVersion":"widget.grafana.app/v0alpha1"`)
	})

	t.Run("a denial keeps the app's status", func(t *testing.T) {
		before := len(w.admission.calls)
		err := validating.Validate(t.Context(), attrs(widget("BAD"), widget("ok"), "v1", admission.Update), nil)
		var status apierrors.APIStatus
		require.ErrorAs(t, err, &status)
		assert.Equal(t, int32(http.StatusUnprocessableEntity), status.Status().Code)
		require.NotNil(t, status.Status().Details)
		assert.Equal(t, "spec.title", status.Status().Details.Causes[0].Field)
		require.Len(t, w.admission.calls, before+1)
		assert.NotEmpty(t, w.admission.calls[before].GetOldObjectBytes())
	})

	t.Run("operations the manifest does not declare are not sent", func(t *testing.T) {
		before := len(w.admission.calls)
		require.NoError(t, mutating.Admit(t.Context(), attrs(widget("x"), widget("y"), "v1", admission.Update), nil))
		assert.Len(t, w.admission.calls, before)
	})
}

func TestV3AppInstaller_Status(t *testing.T) {
	w := newWidgetApp(t)
	var info *genericapiserver.APIGroupInfo
	server := &MockGenericAPIServer{InstallAPIGroupFunc: func(i *genericapiserver.APIGroupInfo) error {
		info = i
		return nil
	}}
	require.NoError(t, w.installer.InstallAPIs(server, &plainOptsGetter{}))
	storage := info.VersionedResourcesStorageMap["v1"]
	specStore, ok := storage["widgets"].(*genericregistry.Store)
	require.True(t, ok, "%T", storage["widgets"])
	statusStore, ok := storage["widgets/status"].(*StatusREST)
	require.True(t, ok, "%T", storage["widgets/status"])

	widget := func(title, state string) *widgetV1 {
		return &widgetV1{
			ObjectMeta: metav1.ObjectMeta{Name: "w", Namespace: "default", Labels: map[string]string{"title": title}},
			Spec:       widgetSpec{Title: title},
			Status:     widgetStatus{State: state},
		}
	}

	t.Run("a status update keeps the spec and metadata", func(t *testing.T) {
		old, updated := widget("old", "ready"), widget("new", "changed")
		statusStore.Store.UpdateStrategy.PrepareForUpdate(t.Context(), updated, old)
		assert.Equal(t, "old", updated.Spec.Title)
		assert.Equal(t, map[string]string{"title": "old"}, updated.Labels)
		assert.Equal(t, "changed", updated.Status.State)
	})

	t.Run("an update keeps the status", func(t *testing.T) {
		old, updated := widget("old", "ready"), widget("new", "changed")
		specStore.UpdateStrategy.PrepareForUpdate(t.Context(), updated, old)
		assert.Equal(t, "new", updated.Spec.Title)
		assert.Equal(t, "ready", updated.Status.State)
	})

	t.Run("lists select on the kind's fields", func(t *testing.T) {
		_, fields, err := specStore.PredicateFunc(nil, nil).GetAttrs(widget("mine", ""))
		require.NoError(t, err)
		assert.Equal(t, "mine", fields["spec.title"])
	})
}

func TestV3AppInstaller_Routes(t *testing.T) {
	w := newWidgetApp(t)
	rec := httptest.NewRecorder()
	err := w.installer.callCustomRoute(t.Context(), rec, &app.CustomRouteRequest{
		ResourceIdentifier: resource.FullIdentifier{Group: widgetGroup, Version: "v1", Kind: "Widget", Namespace: "default", Name: "w"},
		Path:               "items",
		Method:             http.MethodGet,
	})
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Equal(t, "w", rec.Header().Get("X-Widget"), "the parent object is sent")
	assert.Equal(t, "items", rec.Body.String())
}

func TestV3AppInstaller_PluginHandlers(t *testing.T) {
	routes := &widgetRoutes{}
	installer, err := NewV3AppInstaller(widgetManifest(), widgetKinds, func(resourceclient.APIClient) (plugin.Handlers, error) {
		return plugin.Handlers{CallRoute: routes}, nil
	})
	require.NoError(t, err)
	_, err = installer.PluginHandlers()
	assert.ErrorIs(t, err, ErrAppNotInitialized)

	require.NoError(t, installer.InitializeApp(clientrest.Config{}))
	handlers, err := installer.PluginHandlers()
	require.NoError(t, err)
	assert.Same(t, routes, handlers.CallRoute, "the handlers the app was installed with")

	other, err := NewAppInstallerFromHandlers(app.ManifestData{Group: "plain.grafana.app"}, nil, func(clientrest.Config) (AppHandlers, error) {
		return &fakeHandlers{}, nil
	})
	require.NoError(t, err)
	require.NoError(t, other.InitializeApp(clientrest.Config{}))
	_, err = other.PluginHandlers()
	assert.ErrorIs(t, err, ErrNoPluginHandlers, "handlers that are not grafana-plugin-sdk-go/v3")

	_, err = (&defaultInstaller{}).PluginHandlers()
	assert.ErrorIs(t, err, ErrNoPluginHandlers, "an app-sdk app")
}

func TestV3InstallerDeclarativeConversion(t *testing.T) {
	group := widgetManifest()
	kind := group.Kinds["Widget"]
	kind.Hooks = sdkmanifest.KindHooks{Conversions: []sdkmanifest.ObjectConversion{
		{Source: "v1", Target: "v0alpha1", Engine: "noop"},
		{Source: "v0alpha1", Target: "v1", Engine: "noop"},
	}}
	group.Kinds["Widget"] = kind
	installer, err := NewV3AppInstaller(group, widgetKinds, nil)
	require.NoError(t, err)
	require.NoError(t, installer.InitializeApp(clientrest.Config{}))
	handlers, err := installer.PluginHandlers()
	require.NoError(t, err)
	require.NotNil(t, handlers.Conversion)
	for _, version := range installer.ManifestData().Versions {
		require.True(t, version.Kinds[0].Conversion)
	}
	raw := []byte(`{"kind":"Widget","apiVersion":"widget.grafana.app/v1","spec":{"title":"Mine"}}`)
	current := raw
	for _, version := range []string{"v0alpha1", "v1"} {
		current, err = V3Handlers(handlers).Convert(t.Context(), current, schema.GroupVersionKind{Group: widgetGroup, Version: version, Kind: "Widget"})
		require.NoError(t, err)
		require.Contains(t, string(current), widgetGroup+"/"+version)
	}
	require.JSONEq(t, string(raw), string(current))
}
