package appadapter

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"
)

type admissionFunc func(context.Context, *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error)

func (f admissionFunc) AdmissionReview(ctx context.Context, req *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	return f(ctx, req)
}

type conversionFunc func(context.Context, *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error)

func (f conversionFunc) ConvertObjects(ctx context.Context, req *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
	return f(ctx, req)
}

func testObject(spec string) *resource.TypedSpecObject[string] {
	return &resource.TypedSpecObject[string]{
		TypeMeta:   metav1.TypeMeta{APIVersion: "test.grafana.app/v1alpha1", Kind: "Foo"},
		ObjectMeta: metav1.ObjectMeta{Name: "foo", Namespace: "default"},
		Spec:       spec,
	}
}

func TestNewAppAdmission(t *testing.T) {
	// The handler upper-cases the spec, and denies an empty one with the field at fault.
	admission := admissionFunc(func(_ context.Context, req *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
		require.Equal(t, "default", req.GetNamespace())
		require.Equal(t, pluginproto.AdmissionReviewRequest_OPERATION_CREATE, req.GetOperation())
		var obj resource.TypedSpecObject[string]
		require.NoError(t, json.Unmarshal(req.GetObjectBytes(), &obj))
		if obj.Spec == "" {
			return pluginproto.AdmissionReviewResponse_builder{Error: pluginproto.StatusResult_builder{
				Status: new("Failure"), Code: new(int32(http.StatusUnprocessableEntity)), Reason: new("Invalid"), Message: new("spec is required"),
				Details: pluginproto.StatusDetails_builder{Causes: []*pluginproto.StatusCause{
					pluginproto.StatusCause_builder{Reason: new("FieldValueRequired"), Field: new("spec")}.Build(),
				}}.Build(),
			}.Build()}.Build(), nil
		}
		obj.Spec = strings.ToUpper(obj.Spec)
		raw, err := json.Marshal(obj)
		require.NoError(t, err)
		return pluginproto.AdmissionReviewResponse_builder{Allowed: new(true), ObjectBytes: raw}.Build(), nil
	})
	a := NewApp(plugin.Handlers{Admission: admission}, []resource.Kind{testKind()})
	req := func(spec string) *app.AdmissionRequest {
		return &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Group: "test.grafana.app", Version: "v1alpha1", Kind: "Foo", Object: testObject(spec)}
	}

	res, err := a.Mutate(t.Context(), req("ok"))
	require.NoError(t, err)
	mutated, ok := res.UpdatedObject.(*resource.TypedSpecObject[string])
	require.True(t, ok, "the embedded API server needs the kind's Go type, not %T", res.UpdatedObject)
	require.Equal(t, "OK", mutated.Spec)
	require.NoError(t, a.Validate(t.Context(), req("ok")))

	err = a.Validate(t.Context(), req(""))
	require.True(t, apierrors.IsInvalid(err), "got %v", err)
	status := err.(apierrors.APIStatus).Status()
	require.Equal(t, int32(http.StatusUnprocessableEntity), status.Code)
	require.Equal(t, "spec", status.Details.Causes[0].Field)

	_, err = NewApp(plugin.Handlers{}, nil).Mutate(t.Context(), req("ok"))
	require.ErrorIs(t, err, app.ErrNotImplemented, "an app without admission leaves the object alone")
}

func TestNewAppConversion(t *testing.T) {
	conversion := conversionFunc(func(_ context.Context, req *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
		require.Equal(t, "v1", req.GetTarget().GetVersion())
		out := strings.Replace(string(req.GetObjects()[0]), "v1alpha1", "v1", 1)
		return pluginproto.ConvertObjectsResponse_builder{Converted: []*pluginproto.ConvertObjectsResponse_Object{
			pluginproto.ConvertObjectsResponse_Object_builder{Raw: []byte(out)}.Build(),
		}}.Build(), nil
	})
	a := NewApp(plugin.Handlers{Conversion: conversion}, nil)
	res, err := a.Convert(t.Context(), app.ConversionRequest{
		SourceGVK: schema.GroupVersionKind{Group: "test.grafana.app", Version: "v1alpha1", Kind: "Foo"},
		TargetGVK: schema.GroupVersionKind{Group: "test.grafana.app", Version: "v1", Kind: "Foo"},
		Raw:       app.RawObject{Raw: []byte(`{"apiVersion":"test.grafana.app/v1alpha1"}`)},
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"apiVersion":"test.grafana.app/v1"}`, string(res.Raw))
}

func TestNewAppCustomRoute(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /apis/test.grafana.app/v1alpha1/namespaces/{namespace}/foos/{name}/echo", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		parent := routes.RequestFromContext(r.Context()).GetResource()
		w.Header().Set("X-Parent", parent.GetNamespace()+"/"+parent.GetName())
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(body)
	})
	a := NewApp(plugin.Handlers{RouteHandler: routes.NewRouteHandler(mux)}, nil)
	u, err := url.Parse("/apis/test.grafana.app/v1alpha1/namespaces/default/foos/foo/echo")
	require.NoError(t, err)
	w := httptest.NewRecorder()
	require.NoError(t, a.CallCustomRoute(t.Context(), w, &app.CustomRouteRequest{
		ResourceIdentifier: resource.FullIdentifier{Group: "test.grafana.app", Version: "v1alpha1", Kind: "Foo", Namespace: "default", Name: "foo"},
		Path:               "echo", URL: u, Method: http.MethodPost, Body: io.NopCloser(strings.NewReader("hello")),
	}))
	require.Equal(t, http.StatusCreated, w.Code)
	require.Equal(t, "default/foo", w.Header().Get("X-Parent"))
	require.Equal(t, "hello", w.Body.String())

	require.ErrorIs(t, NewApp(plugin.Handlers{}, nil).CallCustomRoute(t.Context(), w, &app.CustomRouteRequest{}), app.ErrCustomRouteNotFound)
}

func TestNewAppRunnerWaits(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.NoError(t, NewApp(plugin.Handlers{}, nil).Runner().Run(ctx))
}
