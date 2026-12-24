package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin/plugintest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"

	"github.com/grafana/grafana/apps/preferences/pkg/apis/manifestdata"
	v1 "github.com/grafana/grafana/apps/preferences/pkg/apis/preferences/v1"
)

func review(t *testing.T, config *Config, version string, op pluginproto.AdmissionReviewRequest_Operation, spec v1.PreferencesSpec) *pluginproto.AdmissionReviewResponse {
	t.Helper()
	raw, err := json.Marshal(&v1.Preferences{
		TypeMeta:   metav1.TypeMeta{APIVersion: v1.APIGroup + "/" + version, Kind: "Preferences"},
		ObjectMeta: metav1.ObjectMeta{Name: "user-1", Namespace: "default"},
		Spec:       spec,
	})
	require.NoError(t, err)
	rsp, err := plugintest.Admit(t.Context(), admission{config: config}, op, raw, nil)
	require.NoError(t, err)
	return rsp
}

func TestAdmission(t *testing.T) {
	config := &Config{IsValidTheme: func(id string) bool { return slices.Contains([]string{"dark", "light", "system"}, id) }}
	validate := func(spec v1.PreferencesSpec) *pluginproto.AdmissionReviewResponse {
		return review(t, config, v1.APIVersion, pluginproto.AdmissionReviewRequest_OPERATION_CREATE, spec)
	}
	fields := func(t *testing.T, rsp *pluginproto.AdmissionReviewResponse) (names []string, types []metav1.CauseType) {
		t.Helper()
		require.False(t, rsp.GetAllowed())
		require.Equal(t, int32(http.StatusUnprocessableEntity), rsp.GetError().GetCode())
		require.Equal(t, string(metav1.StatusReasonInvalid), rsp.GetError().GetReason())
		for _, cause := range rsp.GetError().GetDetails().GetCauses() {
			names = append(names, cause.GetField())
			types = append(types, metav1.CauseType(cause.GetReason()))
		}
		return names, types
	}

	for _, spec := range []v1.PreferencesSpec{
		{},
		{Theme: new("")},
		{Theme: new("dark")},
		{Timezone: new("utc")},
		{Timezone: new("browser")},
		{Timezone: new("")},
		{Timezone: new("America/New_York")},
		{Theme: new("system"), Timezone: new("Europe/London")},
	} {
		rsp := validate(spec)
		require.True(t, rsp.GetAllowed(), "%+v: %v", spec, rsp.GetError().GetMessage())
		require.Empty(t, rsp.GetObjectBytes(), "validation does not mutate")
	}

	t.Run("invalid theme", func(t *testing.T) {
		names, types := fields(t, validate(v1.PreferencesSpec{Theme: new("not-a-real-theme")}))
		require.Equal(t, []string{"spec.theme"}, names)
		require.Equal(t, []metav1.CauseType{metav1.CauseTypeFieldValueInvalid}, types)
	})

	t.Run("invalid timezone", func(t *testing.T) {
		names, _ := fields(t, validate(v1.PreferencesSpec{Timezone: new("Mars/Olympus_Mons")}))
		require.Equal(t, []string{"spec.timezone"}, names)
	})

	t.Run("homeURL is rejected, even when empty", func(t *testing.T) {
		for _, url := range []string{"https://example.com", ""} {
			names, types := fields(t, validate(v1.PreferencesSpec{HomeURL: &url}))
			require.Equal(t, []string{"spec.homeURL"}, names)
			require.Equal(t, []metav1.CauseType{metav1.CauseTypeForbidden}, types)
		}
	})

	t.Run("every invalid field is reported, in order", func(t *testing.T) {
		names, _ := fields(t, validate(v1.PreferencesSpec{HomeURL: new("x"), Timezone: new("Not/A_Zone"), Theme: new("bogus")}))
		require.Equal(t, []string{"spec.homeURL", "spec.timezone", "spec.theme"}, names)
	})

	t.Run("v1alpha1 is validated the same way", func(t *testing.T) {
		names, _ := fields(t, review(t, config, "v1alpha1", pluginproto.AdmissionReviewRequest_OPERATION_UPDATE, v1.PreferencesSpec{Theme: new("bogus")}))
		require.Equal(t, []string{"spec.theme"}, names)
	})

	t.Run("a delete is not validated", func(t *testing.T) {
		rsp := review(t, config, v1.APIVersion, pluginproto.AdmissionReviewRequest_OPERATION_DELETE, v1.PreferencesSpec{Theme: new("bogus")})
		require.True(t, rsp.GetAllowed())
	})

	t.Run("without a theme check any theme is accepted", func(t *testing.T) {
		rsp := review(t, &Config{}, v1.APIVersion, pluginproto.AdmissionReviewRequest_OPERATION_CREATE, v1.PreferencesSpec{Theme: new("bogus")})
		require.True(t, rsp.GetAllowed())
	})

	t.Run("another kind of object is a bad request", func(t *testing.T) {
		rsp, err := admission{config: config}.AdmissionReview(t.Context(), pluginproto.AdmissionReviewRequest_builder{
			Operation: pluginproto.AdmissionReviewRequest_OPERATION_CREATE.Enum(),
			Kind:      pluginproto.GroupVersionKind_builder{Group: new("other.grafana.app"), Kind: new("Other")}.Build(),
		}.Build())
		require.NoError(t, err)
		require.False(t, rsp.GetAllowed())
		require.Equal(t, int32(http.StatusBadRequest), rsp.GetError().GetCode())
	})
}

type fakeLister struct {
	items []v1.Preferences
	err   error
	ns    string
}

func (f *fakeLister) ListAll(_ context.Context, namespace string, _ resource.ListOptions) (*v1.PreferencesList, error) {
	f.ns = namespace
	return &v1.PreferencesList{Items: f.items}, f.err
}

func callMerged(t *testing.T, route *mergedRoute, version string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/apis/preferences.grafana.app/"+version+"/namespaces/default/preferences/merged", nil)
	w := httptest.NewRecorder()
	route.handler().ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

func TestMergedRoute(t *testing.T) {
	config := &Config{Defaults: v1.PreferencesSpec{Theme: new("settings.ini"), Language: new("settings.ini")}}

	t.Run("merges what the caller owns over the defaults", func(t *testing.T) {
		lister := &fakeLister{items: []v1.Preferences{
			{ObjectMeta: metav1.ObjectMeta{Name: "user-1"}, Spec: v1.PreferencesSpec{Theme: new("dark")}},
			{ObjectMeta: metav1.ObjectMeta{Name: "namespace"}, Spec: v1.PreferencesSpec{Theme: new("light"), Language: new("fr")}},
		}}
		code, body := callMerged(t, &mergedRoute{config: config, lister: lister}, "v1")
		require.Equal(t, http.StatusOK, code)
		require.Equal(t, "default", lister.ns)

		var got v1.Preferences
		require.NoError(t, json.Unmarshal(body, &got))
		require.Equal(t, v1.GroupVersion.String(), got.APIVersion)
		require.Equal(t, "dark", *got.Spec.Theme)
		require.Equal(t, "fr", *got.Spec.Language)
		require.Equal(t, "user-1,namespace", got.Annotations[v1.APIGroup+"/source"])
	})

	t.Run("nothing owned is the defaults", func(t *testing.T) {
		code, body := callMerged(t, &mergedRoute{config: config, lister: &fakeLister{}}, "v1")
		require.Equal(t, http.StatusOK, code)
		var got v1.Preferences
		require.NoError(t, json.Unmarshal(body, &got))
		require.Equal(t, config.Defaults, got.Spec)
	})

	t.Run("a list error keeps its status", func(t *testing.T) {
		lister := &fakeLister{err: apierrors.NewForbidden(schema.GroupResource{Group: v1.APIGroup, Resource: "preferences"}, "", nil)}
		code, _ := callMerged(t, &mergedRoute{config: config, lister: lister}, "v1")
		require.Equal(t, http.StatusForbidden, code)
	})

	t.Run("without an API connection the route is unavailable", func(t *testing.T) {
		code, _ := callMerged(t, &mergedRoute{config: config}, "v1")
		require.Equal(t, http.StatusServiceUnavailable, code)
	})
}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// The app must serve every route the manifest declares.
func TestRoutesMatchManifest(t *testing.T) {
	handler := (&mergedRoute{config: &Config{}}).handler()
	group := manifestdata.Group()
	for _, version := range group.Versions {
		if version.Rewrite != "" {
			continue // the host serves it from the version it names
		}
		declared, problems := routes.Parse(group, version.Name, routes.Options{})
		require.Empty(t, problems)
		require.NotEmpty(t, declared)
		for _, route := range declared {
			path := "/apis/" + v1.APIGroup + "/" + version.Name + "/" + pathParam.ReplaceAllString(route.Pattern, "x")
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
	handlers, err := New(nil, nil)
	require.NoError(t, err)
	require.NotNil(t, handlers.Admission)
	require.NotNil(t, handlers.CallRoute)
}
