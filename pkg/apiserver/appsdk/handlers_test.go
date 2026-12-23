package appsdk

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	clientrest "k8s.io/client-go/rest"

	"github.com/grafana/grafana-app-sdk/app"
)

// plainObject is an object with no spec or subresource accessors, as
// grafana-plugin-sdk-go/v3 generates them: the installer reads and writes its
// spec and status through the struct fields.
type plainObject struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              plainSpec   `json:"spec"`
	Status            plainStatus `json:"status"`
}

type plainSpec struct {
	Title string `json:"title"`
}

type plainStatus struct {
	State string `json:"state"`
}

func (o *plainObject) DeepCopyObject() runtime.Object {
	cpy := *o
	o.DeepCopyInto(&cpy.ObjectMeta)
	return &cpy
}

// plainObjectV0 is the Go type of another version, so that the scheme converts
// between the two.
type plainObjectV0 struct {
	plainObject
}

func (o *plainObjectV0) DeepCopyObject() runtime.Object {
	return &plainObjectV0{plainObject: *o.plainObject.DeepCopyObject().(*plainObject)}
}

type plainList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata"`
	Items           []plainObject `json:"items"`
}

func (o *plainList) DeepCopyObject() runtime.Object {
	cpy := *o
	cpy.Items = append([]plainObject(nil), o.Items...)
	return &cpy
}

func plainKind(version string) Kind {
	return Kind{
		Group: "plain.grafana.app", Version: version, Kind: "Plain", Plural: "plains", Namespaced: true,
		Subresources:  StructSubresources(&plainObject{}),
		ZeroValue:     func() runtime.Object { return &plainObject{} },
		ZeroListValue: func() runtime.Object { return &plainList{} },
		SelectableFields: []SelectableField{{
			FieldSelector: ".spec.title",
			FieldValueFunc: func(obj runtime.Object) (string, error) {
				return obj.(*plainObject).Spec.Title, nil
			},
		}},
	}
}

func newPlain(title, state string) *plainObject {
	return &plainObject{
		ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "default", Labels: map[string]string{"title": title}},
		Spec:       plainSpec{Title: title},
		Status:     plainStatus{State: state},
	}
}

func TestStructSubresources(t *testing.T) {
	assert.Equal(t, []string{"status"}, StructSubresources(&plainObject{}))
	assert.Nil(t, StructSubresources(nil))
}

func TestStrategiesWithStructFields(t *testing.T) {
	scheme := newScheme()
	kind := plainKind("v1")

	t.Run("update keeps the status", func(t *testing.T) {
		old, obj := newPlain("old", "ready"), newPlain("new", "changed")
		newStrategy(scheme, kind).PrepareForUpdate(t.Context(), obj, old)
		assert.Equal(t, "new", obj.Spec.Title)
		assert.Equal(t, "ready", obj.Status.State)
	})

	t.Run("status update keeps the spec and metadata", func(t *testing.T) {
		old, obj := newPlain("old", "ready"), newPlain("new", "changed")
		newStatusStrategy(scheme, kind.GroupVersionKind().GroupVersion(), true).PrepareForUpdate(t.Context(), obj, old)
		assert.Equal(t, "old", obj.Spec.Title)
		assert.Equal(t, map[string]string{"title": "old"}, obj.Labels)
		assert.Equal(t, "changed", obj.Status.State)
	})

	t.Run("selectable fields take the object", func(t *testing.T) {
		_, fields, err := getAttrsFunc(kind)(newPlain("mine", ""))
		require.NoError(t, err)
		assert.Equal(t, "mine", fields["spec.title"])
		assert.Equal(t, "p", fields["metadata.name"])
	})
}

// fakeHandlers converts by changing apiVersion, and records route calls.
type fakeHandlers struct {
	converted []schema.GroupVersionKind
	routes    []string
}

func (f *fakeHandlers) Admit(context.Context, *AdmissionRequest) ([]byte, error) { return nil, nil }

func (f *fakeHandlers) Convert(_ context.Context, obj []byte, target schema.GroupVersionKind) ([]byte, error) {
	f.converted = append(f.converted, target)
	fields := map[string]any{}
	if err := json.Unmarshal(obj, &fields); err != nil {
		return nil, err
	}
	fields["apiVersion"] = target.GroupVersion().String()
	return json.Marshal(fields)
}

func (f *fakeHandlers) CallCustomRoute(_ context.Context, w app.CustomRouteResponseWriter, req *app.CustomRouteRequest) error {
	f.routes = append(f.routes, req.Path)
	w.WriteHeader(204)
	return nil
}

func TestNewAppInstallerFromHandlers(t *testing.T) {
	md := app.ManifestData{
		Group:            "plain.grafana.app",
		PreferredVersion: "v1",
		Versions: []app.ManifestVersion{
			{Name: "v0alpha1", Kinds: []app.ManifestVersionKind{{Kind: "Plain", Plural: "Plains", Resource: "plains"}}},
			{Name: "v1", Kinds: []app.ManifestVersionKind{{Kind: "Plain", Plural: "Plains", Resource: "plains"}}},
		},
	}
	fake := &fakeHandlers{}
	v0 := plainKind("v0alpha1")
	v0.ZeroValue = func() runtime.Object { return &plainObjectV0{} }
	installer, err := NewAppInstallerFromHandlers(md, []Kind{v0, plainKind("v1")}, func(clientrest.Config) (AppHandlers, error) {
		return fake, nil
	})
	require.NoError(t, err)
	assert.Equal(t, &md, installer.ManifestData())
	_, err = installer.App()
	assert.ErrorIs(t, err, ErrNoAppSDKApp)

	scheme := newScheme()
	require.NoError(t, installer.AddToScheme(scheme))
	codecs := serializer.NewCodecFactory(scheme)
	in := []byte(`{"apiVersion":"plain.grafana.app/v0alpha1","kind":"Plain","metadata":{"name":"p"},"spec":{"title":"mine"}}`)

	t.Run("not initialized", func(t *testing.T) {
		_, err := runtime.Decode(codecs.UniversalDecoder(schema.GroupVersion{Group: md.Group, Version: "v1"}), in)
		require.ErrorContains(t, err, "app is not initialized")
		err = installer.callCustomRoute(t.Context(), httptest.NewRecorder(), &app.CustomRouteRequest{Path: "foo"})
		require.ErrorIs(t, err, ErrAppNotInitialized)
	})

	require.NoError(t, installer.InitializeApp(clientrest.Config{}))
	require.ErrorIs(t, installer.InitializeApp(clientrest.Config{}), ErrAppAlreadyInitialized)

	t.Run("converts with the handlers", func(t *testing.T) {
		obj, err := runtime.Decode(codecs.UniversalDecoder(schema.GroupVersion{Group: md.Group, Version: "v1"}), in)
		require.NoError(t, err)
		require.IsType(t, &plainObject{}, obj)
		assert.Equal(t, "mine", obj.(*plainObject).Spec.Title)
		assert.Equal(t, []schema.GroupVersionKind{{Group: md.Group, Version: "v1", Kind: "Plain"}}, fake.converted)
	})

	t.Run("serves routes with the handlers", func(t *testing.T) {
		w := httptest.NewRecorder()
		require.NoError(t, installer.callCustomRoute(t.Context(), w, &app.CustomRouteRequest{Path: "foo"}))
		assert.Equal(t, 204, w.Code)
		assert.Equal(t, []string{"foo"}, fake.routes)
	})
}
