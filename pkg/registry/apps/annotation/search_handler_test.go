package annotation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	authtypes "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	annotationV0 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v0alpha1"
	annotationv1beta1 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8srequest "k8s.io/apiserver/pkg/endpoints/request"
)

func TestSearchHandler(t *testing.T) {
	ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), metav1.NamespaceDefault)

	seedAnnotations := []*annotationv1beta1.Annotation{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "a-1", Namespace: metav1.NamespaceDefault},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "test", Time: 1000, Tags: []string{"tag1"}, Scopes: []string{"scope1"}},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "a-2", Namespace: metav1.NamespaceDefault},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "test", Time: 1000, Tags: []string{"tag2"}, Scopes: []string{"scope2"}},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "a-3", Namespace: metav1.NamespaceDefault},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "test", Time: 1000, Tags: []string{"tag3"}, Scopes: []string{"scope3"}},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "a-4", Namespace: metav1.NamespaceDefault},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "test", Time: 1000, Tags: []string{"tag1", "tag2"}, Scopes: []string{"scope1", "scope2"}},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "a-5", Namespace: metav1.NamespaceDefault},
			Spec:       annotationv1beta1.AnnotationSpec{Text: "test", Time: 1000, Tags: []string{}, Scopes: []string{}},
		},
	}

	accessClient := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}
	dashClient := newFakeFolderResolver(nil)

	tests := []struct {
		name          string
		queryParams   url.Values
		deleteFirst   []string
		expectedNames []string
	}{
		{
			name: "Filter by single tag",
			queryParams: url.Values{
				"tag": []string{"tag1"},
			},
			expectedNames: []string{"a-1", "a-4"},
		},
		{
			name: "Filter by multiple tags with matchAny=true (OR)",
			queryParams: url.Values{
				"tag":          []string{"tag1", "tag2"},
				"tagsMatchAny": []string{"true"},
			},
			expectedNames: []string{"a-1", "a-2", "a-4"},
		},
		{
			name: "Filter by multiple tags without matchAny (AND - default)",
			queryParams: url.Values{
				"tag": []string{"tag1", "tag2"},
			},
			expectedNames: []string{"a-4"},
		},
		{
			name: "Filter by three tags with matchAny=true",
			queryParams: url.Values{
				"tag":          []string{"tag1", "tag2", "tag3"},
				"tagsMatchAny": []string{"true"},
			},
			expectedNames: []string{"a-1", "a-2", "a-3", "a-4"},
		},
		{
			name: "Filter by single scope",
			queryParams: url.Values{
				"scope": []string{"scope1"},
			},
			expectedNames: []string{"a-1", "a-4"},
		},
		{
			name: "Filter by multiple scopes with matchAny=true (OR)",
			queryParams: url.Values{
				"scope":          []string{"scope1", "scope2"},
				"scopesMatchAny": []string{"true"},
			},
			expectedNames: []string{"a-1", "a-2", "a-4"},
		},
		{
			name: "Filter by multiple scopes without matchAny (OR - default)",
			queryParams: url.Values{
				"scope": []string{"scope1", "scope2"},
			},
			expectedNames: []string{"a-1", "a-2", "a-4"},
		},
		{
			name: "Filter by multiple scopes with matchAny=false (AND)",
			queryParams: url.Values{
				"scope":          []string{"scope1", "scope2"},
				"scopesMatchAny": []string{"false"},
			},
			expectedNames: []string{"a-4"},
		},
		{
			name: "Filter by both tags and scopes",
			queryParams: url.Values{
				"tag":   []string{"tag1"},
				"scope": []string{"scope1"},
			},
			expectedNames: []string{"a-1", "a-4"},
		},
		{
			name: "Filter by tags (OR) and scopes (OR by default)",
			queryParams: url.Values{
				"tag":          []string{"tag1", "tag2"},
				"tagsMatchAny": []string{"true"},
				"scope":        []string{"scope1", "scope2"},
			},
			expectedNames: []string{"a-1", "a-2", "a-4"},
		},
		{
			name: "Filter by tags (AND by default) and scopes (AND)",
			queryParams: url.Values{
				"tag":            []string{"tag1", "tag2"},
				"scope":          []string{"scope1", "scope2"},
				"scopesMatchAny": []string{"false"},
			},
			expectedNames: []string{"a-4"},
		},
		{
			name: "Invalid tagsMatchAny value (should be ignored, defaults to false)",
			queryParams: url.Values{
				"tag":          []string{"tag1"},
				"tagsMatchAny": []string{"not-valid"},
			},
			expectedNames: []string{"a-1", "a-4"},
		},
		{
			name: "Invalid scopesMatchAny value (should be ignored, defaults to true)",
			queryParams: url.Values{
				"scope":          []string{"scope1"},
				"scopesMatchAny": []string{"not-valid"},
			},
			expectedNames: []string{"a-1", "a-4"},
		},
		{
			name:          "Soft-deleted annotations are excluded by default",
			queryParams:   url.Values{"tag": []string{"tag1"}},
			deleteFirst:   []string{"a-1"},
			expectedNames: []string{"a-4"},
		},
		{
			name: "Soft-deleted annotations are included with deleted=include",
			queryParams: url.Values{
				"tag":     []string{"tag1"},
				"deleted": []string{"include"},
			},
			deleteFirst:   []string{"a-1"},
			expectedNames: []string{"a-1", "a-4"},
		},
		{
			name: "Only soft-deleted annotations are returned with deleted=only",
			queryParams: url.Values{
				"tag":     []string{"tag1"},
				"deleted": []string{"only"},
			},
			deleteFirst:   []string{"a-1"},
			expectedNames: []string{"a-1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := NewMemoryStore()
			for _, anno := range seedAnnotations {
				_, err := store.Create(ctx, anno.DeepCopy())
				require.NoError(t, err)
			}
			for _, name := range tt.deleteFirst {
				require.NoError(t, store.Delete(ctx, metav1.NamespaceDefault, name))
			}
			handler := newSearchHandler(store, testTracer, accessClient, dashClient, ProvideMetrics(nil), log.NewNopLogger())

			u := &url.URL{
				Scheme:   "http",
				Host:     "localhost",
				Path:     "/apis/annotation.grafana.app/v0alpha1/namespaces/default/search",
				RawQuery: tt.queryParams.Encode(),
			}

			mockRequest := &app.CustomRouteRequest{
				ResourceIdentifier: resource.FullIdentifier{
					Namespace: metav1.NamespaceDefault,
				},
				URL:    u,
				Method: "GET",
			}

			writer := &mockResponseWriter{
				header: make(http.Header),
				body:   &bytes.Buffer{},
			}

			err := handler(ctx, writer, mockRequest)
			require.NoError(t, err)

			var result annotationv1beta1.AnnotationList
			err = json.Unmarshal(writer.body.Bytes(), &result)
			require.NoError(t, err)

			// verify that the expected annotations were returned
			if len(tt.expectedNames) > 0 {
				resultNames := make([]string, len(result.Items))
				for i, item := range result.Items {
					resultNames[i] = item.Name
				}
				assert.ElementsMatch(t, tt.expectedNames, resultNames, "Result names should match expected names")
			} else if tt.expectedNames != nil {
				assert.Empty(t, result.Items, "Expected no results")
			}
		})
	}
}

func TestSearchHandler_RespondsInRequestedVersion(t *testing.T) {
	ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), metav1.NamespaceDefault)
	store := NewMemoryStore()
	stored := &annotationv1beta1.Annotation{
		ObjectMeta: metav1.ObjectMeta{Name: "a-1", Namespace: metav1.NamespaceDefault},
		Spec:       annotationv1beta1.AnnotationSpec{Text: "test", Time: 1000},
	}
	stored.SetGroupVersionKind(annotationv1beta1.AnnotationKind().GroupVersionKind())
	_, err := store.Create(ctx, stored)
	require.NoError(t, err)

	allowAll := &fakeAccessClient{fn: func(authtypes.BatchCheckItem) bool { return true }}
	handler := newSearchHandler(store, testTracer, allowAll, newFakeFolderResolver(nil), ProvideMetrics(nil), log.NewNopLogger())
	writer := &mockResponseWriter{header: make(http.Header), body: &bytes.Buffer{}}
	require.NoError(t, handler(ctx, writer, &app.CustomRouteRequest{
		ResourceIdentifier: resource.FullIdentifier{Namespace: metav1.NamespaceDefault, Version: annotationV0.APIVersion},
		URL:                &url.URL{},
		Method:             http.MethodGet,
	}))

	var result annotationV0.AnnotationList
	require.NoError(t, json.Unmarshal(writer.body.Bytes(), &result))
	require.Len(t, result.Items, 1)
	assert.Equal(t, "a-1", result.Items[0].Name)
	assert.Empty(t, result.Items[0].APIVersion)
}

func TestSearchHandler_Errors(t *testing.T) {
	ctx := k8srequest.WithNamespace(identity.WithServiceIdentityContext(t.Context(), 1), metav1.NamespaceDefault)
	allowAll := &fakeAccessClient{fn: func(_ authtypes.BatchCheckItem) bool { return true }}
	search := func(t *testing.T, store Store, metrics *Metrics) (*mockResponseWriter, error) {
		t.Helper()
		handler := withAPIStatusErrorResponse(newSearchHandler(store, testTracer, allowAll, newFakeFolderResolver(nil), metrics, log.NewNopLogger()))
		writer := &mockResponseWriter{header: make(http.Header), body: &bytes.Buffer{}}
		err := handler(ctx, writer, &app.CustomRouteRequest{
			ResourceIdentifier: resource.FullIdentifier{Namespace: metav1.NamespaceDefault},
			URL:                &url.URL{},
		})
		return writer, err
	}

	t.Run("invalid continue token is a 400", func(t *testing.T) {
		writer, err := search(t, &errStore{err: errInvalidContinueToken}, ProvideMetrics(nil))

		require.NoError(t, err)
		assert.Equal(t, http.StatusBadRequest, writer.code)
		var status metav1.Status
		require.NoError(t, json.Unmarshal(writer.body.Bytes(), &status))
		assert.Equal(t, "invalid annotation input: invalid continue token", status.Message)
	})

	t.Run("store failure is a generic 500", func(t *testing.T) {
		writer, err := search(t, &errStore{err: errors.New("failed to query annotations: ERROR: connection reset")}, ProvideMetrics(nil))

		assert.True(t, isGenericInternal(err), "got %v", err)
		assert.Zero(t, writer.code)
	})

	t.Run("wrapped dependency 4xx is a generic 500 recorded as an error", func(t *testing.T) {
		reg := prometheus.NewRegistry()
		wrapped := fmt.Errorf("resolve folder: %w", apierrors.NewForbidden(annotationGR, "dash", errors.New("denied")))
		writer, err := search(t, &errStore{err: wrapped}, ProvideMetrics(reg))

		assert.True(t, isGenericInternal(err), "got %v", err)
		assert.Zero(t, writer.code)
		assert.Equal(t, uint64(1), histogramSampleCount(t, reg, "grafana_annotations_request_duration_seconds", map[string]string{
			"operation": "search",
			"status":    "error",
		}))
	})
}

// mockResponseWriter implements app.CustomRouteResponseWriter for testing
type mockResponseWriter struct {
	header http.Header
	body   *bytes.Buffer
	code   int
}

func (m *mockResponseWriter) Header() http.Header {
	return m.header
}

func (m *mockResponseWriter) Write(b []byte) (int, error) {
	return m.body.Write(b)
}

func (m *mockResponseWriter) WriteHeader(statusCode int) {
	m.code = statusCode
}
