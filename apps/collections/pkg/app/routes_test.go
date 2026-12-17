package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin/plugintest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"

	"github.com/grafana/grafana/apps/collections/pkg/v3apis/collections/v1alpha1"
	"github.com/grafana/grafana/apps/collections/pkg/v3apis/manifestdata"
)

type fakeStars struct {
	updated     *v1alpha1.Stars
	updatedWith resource.UpdateOptions
	deleted     *resource.Identifier
	stored      *v1alpha1.Stars // returned by Get
	err         error
	errs        []error // returned by the first Updates, before err
	updates     int
}

func (f *fakeStars) Get(context.Context, resource.Identifier) (*v1alpha1.Stars, error) {
	if f.stored == nil {
		return nil, apierrors.NewNotFound(schema.GroupResource{Group: v1alpha1.APIGroup, Resource: "stars"}, "user-1")
	}
	return f.stored, nil
}

func (f *fakeStars) Update(_ context.Context, obj *v1alpha1.Stars, opts resource.UpdateOptions) (*v1alpha1.Stars, error) {
	f.updated, f.updatedWith = obj, opts
	f.updates++
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		return nil, err
	}
	return obj, f.err
}

func (f *fakeStars) Delete(_ context.Context, id resource.Identifier, _ resource.DeleteOptions) error {
	f.deleted = &id
	return f.err
}

func starsParent(t *testing.T, name string, items ...string) []byte {
	t.Helper()
	stars := &v1alpha1.Stars{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", ResourceVersion: "7"}}
	for _, id := range items {
		stars.Spec.Add("dashboard.grafana.app", "Dashboard", id)
	}
	raw, err := json.Marshal(stars)
	require.NoError(t, err)
	return raw
}

// call sends a request to the app's routes as the router does, with the parent
// the router read.
func call(t *testing.T, client starsClient, method, name, path string, parent []byte) (int, metav1.Status) {
	t.Helper()
	var opts []plugintest.RouteOption
	if parent != nil {
		opts = append(opts, plugintest.WithParent(parent))
	}
	req, err := plugintest.NewRouteRequest(method, "/apis/collections.grafana.app/v1alpha1/namespaces/default/stars/"+name+path, nil, opts...)
	require.NoError(t, err)
	rsp, err := plugintest.CallRoute(t.Context(), routes.NewRouteHandler((&starsRoutes{client: client}).handler()), req)
	require.NoError(t, err)
	var status metav1.Status
	if strings.HasPrefix(rsp.Header.Get("Content-Type"), "application/json") {
		require.NoError(t, json.Unmarshal(rsp.Body, &status))
	}
	return rsp.Code, status
}

const addPath = "/update/dashboard.grafana.app/Dashboard/abc"

func TestStarsUpdate(t *testing.T) {
	t.Run("the first star is a named update, which creates the object", func(t *testing.T) {
		client := &fakeStars{}
		code, _ := call(t, client, http.MethodPut, "user-1", addPath, nil)
		require.Equal(t, http.StatusOK, code)
		require.NotNil(t, client.updated)
		require.Equal(t, "0", client.updatedWith.ResourceVersion, "unconditional, so the client does not read first")
		require.Equal(t, "user-1", client.updated.Name)
		require.Equal(t, "default", client.updated.Namespace)
		require.Equal(t, []string{"abc"}, client.updated.Spec.Resource[0].Names)
	})

	t.Run("a later star updates the stored object", func(t *testing.T) {
		client := &fakeStars{}
		code, _ := call(t, client, http.MethodPut, "user-1", addPath, starsParent(t, "user-1", "xyz"))
		require.Equal(t, http.StatusOK, code)
		require.NotNil(t, client.updated)
		require.ElementsMatch(t, []string{"abc", "xyz"}, client.updated.Spec.Resource[0].Names)
	})

	t.Run("removing the last star deletes the object", func(t *testing.T) {
		client := &fakeStars{}
		code, _ := call(t, client, http.MethodDelete, "user-1", addPath, starsParent(t, "user-1", "abc"))
		require.Equal(t, http.StatusOK, code)
		require.Equal(t, &resource.Identifier{Namespace: "default", Name: "user-1"}, client.deleted)
	})

	t.Run("removing from nothing is a no-op", func(t *testing.T) {
		client := &fakeStars{}
		code, _ := call(t, client, http.MethodDelete, "user-1", addPath, nil)
		require.Equal(t, http.StatusOK, code)
		require.Nil(t, client.deleted)
		require.Nil(t, client.updated)
	})

	t.Run("only user stars are written", func(t *testing.T) {
		code, status := call(t, &fakeStars{}, http.MethodPut, "team-1", addPath, nil)
		require.Equal(t, http.StatusBadRequest, code)
		require.Equal(t, metav1.StatusFailure, status.Status)
	})

	t.Run("the item must have a group, kind and id", func(t *testing.T) {
		code, _ := call(t, &fakeStars{}, http.MethodPut, "user-1", "/update/dashboard.grafana.app/Dashboard", nil)
		require.Equal(t, http.StatusNotFound, code)
	})

	t.Run("storage errors keep their status", func(t *testing.T) {
		client := &fakeStars{err: apierrors.NewConflict(schema.GroupResource{Group: v1alpha1.APIGroup, Resource: "stars"}, "user-1", nil)}
		code, _ := call(t, client, http.MethodPut, "user-1", addPath, starsParent(t, "user-1", "xyz"))
		require.Equal(t, http.StatusConflict, code)
	})

	t.Run("a first star that loses a race is added to what the winner stored", func(t *testing.T) {
		conflict := apierrors.NewConflict(schema.GroupResource{Group: v1alpha1.APIGroup, Resource: "stars"}, "user-1", nil)
		client := &fakeStars{errs: []error{conflict}}
		client.stored = &v1alpha1.Stars{ObjectMeta: metav1.ObjectMeta{Name: "user-1", Namespace: "default", ResourceVersion: "3"}}
		client.stored.Spec.Add("dashboard.grafana.app", "Dashboard", "xyz")

		code, _ := call(t, client, http.MethodPut, "user-1", addPath, nil)
		require.Equal(t, http.StatusOK, code)
		require.Equal(t, 2, client.updates)
		require.Equal(t, "3", client.updatedWith.ResourceVersion, "the retry is against the stored version")
		require.ElementsMatch(t, []string{"abc", "xyz"}, client.updated.Spec.Resource[0].Names)
	})

	t.Run("a write that keeps conflicting gives up", func(t *testing.T) {
		client := &fakeStars{err: apierrors.NewConflict(schema.GroupResource{Group: v1alpha1.APIGroup, Resource: "stars"}, "user-1", nil)}
		code, _ := call(t, client, http.MethodPut, "user-1", addPath, starsParent(t, "user-1", "xyz"))
		require.Equal(t, http.StatusConflict, code)
		require.Equal(t, maxStarsAttempts, client.updates)
	})

	t.Run("without an API connection the route is unavailable", func(t *testing.T) {
		code, _ := call(t, nil, http.MethodPut, "user-1", addPath, nil)
		require.Equal(t, http.StatusServiceUnavailable, code)
	})
}

func TestAdmissionNormalizes(t *testing.T) {
	stars := &v1alpha1.Stars{
		TypeMeta:   metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Stars"},
		ObjectMeta: metav1.ObjectMeta{Name: "user-1", Namespace: "default"},
	}
	stars.Spec.Resource = []v1alpha1.StarsResource{
		{Group: "dashboard.grafana.app", Kind: "Dashboard", Names: []string{"b", "a", "b"}},
		{Group: "dashboard.grafana.app", Kind: "Folder"},
	}
	raw, err := json.Marshal(stars)
	require.NoError(t, err)

	res, err := plugintest.Admit(t.Context(), admission{}, pluginproto.AdmissionReviewRequest_OPERATION_CREATE, raw, nil)
	require.NoError(t, err)
	require.True(t, res.GetAllowed())
	got := &v1alpha1.Stars{}
	require.NoError(t, json.Unmarshal(res.GetObjectBytes(), got))
	require.Len(t, got.Spec.Resource, 1, "an entry without names is dropped")
	require.Equal(t, []string{"b", "a"}, got.Spec.Resource[0].Names, "duplicates are removed")
}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// The app must serve every route the manifest declares.
func TestRoutesMatchManifest(t *testing.T) {
	handler := (&starsRoutes{}).handler()
	for _, version := range manifestdata.LocalManifest().ManifestData.Versions {
		declared, problems := routes.Parse(version, routes.Options{})
		require.Empty(t, problems)
		require.NotEmpty(t, declared)
		for _, route := range declared {
			path := "/apis/" + v1alpha1.APIGroup + "/" + version.Name + "/" + pathParam.ReplaceAllString(route.Pattern, "x")
			operations := routes.Operations(&route.Operations)
			require.NotEmpty(t, operations, route.Declared)
			for method := range operations {
				req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				require.Equal(t, http.StatusServiceUnavailable, w.Code, "%s %s", method, route.Declared)
			}
		}
	}
}

func TestNew(t *testing.T) {
	handlers, err := New(nil)
	require.NoError(t, err)
	require.NotNil(t, handlers.Admission)
	require.NotNil(t, handlers.RouteHandler)
}
