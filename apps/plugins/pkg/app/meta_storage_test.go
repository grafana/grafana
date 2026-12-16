package app

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8srequest "k8s.io/apiserver/pkg/endpoints/request"

	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
	"github.com/grafana/grafana/apps/plugins/pkg/app/meta"
)

func TestMetaStorage_List_Parallel(t *testing.T) {
	var active atomic.Int32
	var concurrent atomic.Bool

	provider := meta.NewProviderManager(&slowProvider{
		delay: 20 * time.Millisecond,
		meta: pluginsv0alpha1.MetaSpec{
			PluginJson: pluginsv0alpha1.MetaJSONData{Id: "test"},
		},
		active:     &active,
		concurrent: &concurrent,
	})

	plugins := make([]pluginsv0alpha1.Plugin, 10)
	for i := range plugins {
		plugins[i] = pluginsv0alpha1.Plugin{
			ObjectMeta: metav1.ObjectMeta{Name: "plugin-" + string(rune('a'+i)), Namespace: "default"},
			Spec:       pluginsv0alpha1.PluginSpec{Id: "plugin-" + string(rune('a'+i)), Version: "1.0.0"},
		}
	}

	mockClient := &mockResourceClient{
		listFunc: func(_ context.Context, _ string, _ resource.ListOptions) (resource.ListObject, error) {
			return &pluginsv0alpha1.PluginList{Items: plugins}, nil
		},
	}

	storage := NewMetaStorage(&logging.NoOpLogger{}, provider, func(_ context.Context) (*pluginsv0alpha1.PluginClient, error) {
		return pluginsv0alpha1.NewPluginClient(mockClient), nil
	})

	result, err := storage.List(testContext("default"), nil)
	require.NoError(t, err)

	list := result.(*pluginsv0alpha1.MetaList)
	assert.Len(t, list.Items, 10)

	assert.True(t, concurrent.Load(), "Resolve calls should run concurrently")
}

func TestMetaStorage_List_PreservesOrder(t *testing.T) {
	provider := meta.NewProviderManager(&stubProvider{
		meta: pluginsv0alpha1.MetaSpec{
			PluginJson: pluginsv0alpha1.MetaJSONData{Id: "test"},
		},
	})

	plugins := make([]pluginsv0alpha1.Plugin, 20)
	for i := range plugins {
		name := "plugin-" + string(rune('a'+i))
		plugins[i] = pluginsv0alpha1.Plugin{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
			Spec:       pluginsv0alpha1.PluginSpec{Id: name, Version: "1.0.0"},
		}
	}

	mockClient := &mockResourceClient{
		listFunc: func(_ context.Context, _ string, _ resource.ListOptions) (resource.ListObject, error) {
			return &pluginsv0alpha1.PluginList{Items: plugins}, nil
		},
	}

	storage := NewMetaStorage(&logging.NoOpLogger{}, provider, func(_ context.Context) (*pluginsv0alpha1.PluginClient, error) {
		return pluginsv0alpha1.NewPluginClient(mockClient), nil
	})

	result, err := storage.List(testContext("default"), nil)
	require.NoError(t, err)

	list := result.(*pluginsv0alpha1.MetaList)
	require.Len(t, list.Items, 20)

	for i, item := range list.Items {
		expected := "plugin-" + string(rune('a'+i))
		assert.Equal(t, expected, item.Name, "item at index %d should preserve input order", i)
	}
}

func TestMetaStorage_List_ReportsFailedPlugins(t *testing.T) {
	provider := meta.NewProviderManager(&selectiveProvider{
		succeedIDs: map[string]bool{"good-plugin": true},
		errs: map[string]meta.Resolution{
			"down-plugin":   meta.Failed(meta.FailureUnavailable, "503", errors.New("GET https://upstream.internal/plugins failed")),
			"broken-plugin": meta.Failed(meta.FailureInvalid, "conversion", errors.New("bad manifest")),
		},
	})

	mockClient := &mockResourceClient{
		listFunc: func(_ context.Context, _ string, _ resource.ListOptions) (resource.ListObject, error) {
			return &pluginsv0alpha1.PluginList{
				Items: []pluginsv0alpha1.Plugin{
					{ObjectMeta: metav1.ObjectMeta{Name: "good-plugin", Namespace: "default"}, Spec: pluginsv0alpha1.PluginSpec{Id: "good-plugin", Version: "1.0.0"}},
					{ObjectMeta: metav1.ObjectMeta{Name: "missing-plugin", Namespace: "default"}, Spec: pluginsv0alpha1.PluginSpec{Id: "missing-plugin", Version: "1.0.0"}},
					{ObjectMeta: metav1.ObjectMeta{Name: "down-plugin", Namespace: "default"}, Spec: pluginsv0alpha1.PluginSpec{Id: "down-plugin", Version: "2.0.0"}},
					{ObjectMeta: metav1.ObjectMeta{Name: "broken-plugin", Namespace: "default"}, Spec: pluginsv0alpha1.PluginSpec{Id: "broken-plugin", Version: "1.0.0"}},
				},
			}, nil
		},
	}

	storage := NewMetaStorage(&logging.NoOpLogger{}, provider, func(_ context.Context) (*pluginsv0alpha1.PluginClient, error) {
		return pluginsv0alpha1.NewPluginClient(mockClient), nil
	})

	result, err := storage.List(testContext("default"), nil)
	require.NoError(t, err)

	list := result.(*pluginsv0alpha1.MetaList)
	require.Len(t, list.Items, 4)

	assert.Equal(t, "good-plugin", list.Items[0].Name)
	assert.Nil(t, list.Items[0].Status.Resolution)

	tests := []struct {
		index     int
		name      string
		reason    pluginsv0alpha1.MetaV0alpha1StatusResolutionReason
		retryable bool
	}{
		{1, "missing-plugin", pluginsv0alpha1.MetaV0alpha1StatusResolutionReasonNotFound, false},
		{2, "down-plugin", pluginsv0alpha1.MetaV0alpha1StatusResolutionReasonUnavailable, true},
		{3, "broken-plugin", pluginsv0alpha1.MetaV0alpha1StatusResolutionReasonInvalid, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			item := list.Items[tt.index]
			assert.Equal(t, tt.name, item.Name)
			// Clients that look metas up by spec.pluginJson.id must never match an unresolved plugin.
			assert.Empty(t, item.Spec.PluginJson.Id)
			assert.Empty(t, item.Spec.PluginJson.Type)
			assert.Empty(t, item.Spec.PluginJson.Info.Version)
			require.NotNil(t, item.Status.Resolution)
			assert.Equal(t, tt.reason, item.Status.Resolution.Reason)
			assert.Equal(t, tt.retryable, item.Status.Resolution.Retryable)
			assert.NotEmpty(t, item.Status.Resolution.Message)
			assert.NotContains(t, item.Status.Resolution.Message, "upstream.internal", "the provider error must not leak into the response")
		})
	}
}

func TestMetaStorage_List_FiltersAlphaPlugins(t *testing.T) {
	alphaState := pluginsv0alpha1.MetaJSONDataStateAlpha
	provider := meta.NewProviderManager(&byIDProvider{
		metaByID: map[string]pluginsv0alpha1.MetaSpec{
			"stable-plugin": {PluginJson: pluginsv0alpha1.MetaJSONData{Id: "stable-plugin"}},
			"alpha-plugin":  {PluginJson: pluginsv0alpha1.MetaJSONData{Id: "alpha-plugin", State: &alphaState}},
		},
	})

	mockClient := &mockResourceClient{
		listFunc: func(_ context.Context, _ string, _ resource.ListOptions) (resource.ListObject, error) {
			return &pluginsv0alpha1.PluginList{
				Items: []pluginsv0alpha1.Plugin{
					{ObjectMeta: metav1.ObjectMeta{Name: "stable-plugin", Namespace: "default"}, Spec: pluginsv0alpha1.PluginSpec{Id: "stable-plugin", Version: "1.0.0"}},
					{ObjectMeta: metav1.ObjectMeta{Name: "alpha-plugin", Namespace: "default"}, Spec: pluginsv0alpha1.PluginSpec{Id: "alpha-plugin", Version: "1.0.0"}},
				},
			}, nil
		},
	}

	storage := NewMetaStorage(&logging.NoOpLogger{}, provider, func(_ context.Context) (*pluginsv0alpha1.PluginClient, error) {
		return pluginsv0alpha1.NewPluginClient(mockClient), nil
	})

	result, err := storage.List(testContext("default"), nil)
	require.NoError(t, err)

	list := result.(*pluginsv0alpha1.MetaList)
	require.Len(t, list.Items, 1)
	assert.Equal(t, "stable-plugin", list.Items[0].Name)
}

func TestMetaStorage_Get_AlphaPlugin_ReturnsNotFound(t *testing.T) {
	alphaState := pluginsv0alpha1.MetaJSONDataStateAlpha
	provider := meta.NewProviderManager(&byIDProvider{
		metaByID: map[string]pluginsv0alpha1.MetaSpec{
			"alpha-plugin": {PluginJson: pluginsv0alpha1.MetaJSONData{Id: "alpha-plugin", State: &alphaState}},
		},
	})

	mockClient := &mockResourceClient{
		getFunc: func(_ context.Context, _ resource.Identifier) (resource.Object, error) {
			return &pluginsv0alpha1.Plugin{
				ObjectMeta: metav1.ObjectMeta{Name: "alpha-plugin", Namespace: "default"},
				Spec:       pluginsv0alpha1.PluginSpec{Id: "alpha-plugin", Version: "1.0.0"},
			}, nil
		},
	}

	storage := NewMetaStorage(&logging.NoOpLogger{}, provider, func(_ context.Context) (*pluginsv0alpha1.PluginClient, error) {
		return pluginsv0alpha1.NewPluginClient(mockClient), nil
	})

	_, err := storage.Get(testContext("default"), "alpha-plugin", nil)
	require.Error(t, err)
	assert.True(t, apierrors.IsNotFound(err))
}

func TestMetaStorage_Get_ResolutionFailures(t *testing.T) {
	tests := []struct {
		name       string
		res        meta.Resolution
		wantCode   int32
		wantReason metav1.StatusReason
		wantCause  metav1.CauseType
	}{
		{
			name:       "unavailable provider",
			res:        meta.Failed(meta.FailureUnavailable, "timeout", errors.New("timed out")),
			wantCode:   503,
			wantReason: metav1.StatusReasonServiceUnavailable,
			wantCause:  "Unavailable",
		},
		{
			// A grafana.com client timeout unwraps to DeadlineExceeded but the request itself is still live.
			name:       "provider timeout is not a request deadline",
			res:        meta.Failed(meta.FailureUnavailable, "timeout", fmt.Errorf("request to grafana.com failed: %w", context.DeadlineExceeded)),
			wantCode:   503,
			wantReason: metav1.StatusReasonServiceUnavailable,
			wantCause:  "Unavailable",
		},
		{
			name:       "invalid metadata",
			res:        meta.Failed(meta.FailureInvalid, "conversion", errors.New("bad manifest")),
			wantCode:   422,
			wantReason: metav1.StatusReasonInvalid,
			wantCause:  "Invalid",
		},
		{
			name:       "unclassified error is treated as unavailable",
			res:        meta.Failed(meta.FailureUnavailable, "", errors.New("boom")),
			wantCode:   503,
			wantReason: metav1.StatusReasonServiceUnavailable,
			wantCause:  "Unavailable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider := meta.NewProviderManager(&selectiveProvider{errs: map[string]meta.Resolution{"some-plugin": tt.res}})
			mockClient := &mockResourceClient{
				getFunc: func(_ context.Context, _ resource.Identifier) (resource.Object, error) {
					return &pluginsv0alpha1.Plugin{
						ObjectMeta: metav1.ObjectMeta{Name: "some-plugin", Namespace: "default"},
						Spec:       pluginsv0alpha1.PluginSpec{Id: "some-plugin", Version: "1.0.0"},
					}, nil
				},
			}
			storage := NewMetaStorage(&logging.NoOpLogger{}, provider, func(_ context.Context) (*pluginsv0alpha1.PluginClient, error) {
				return pluginsv0alpha1.NewPluginClient(mockClient), nil
			})

			_, err := storage.Get(testContext("default"), "some-plugin", nil)
			require.Error(t, err)

			var statusErr apierrors.APIStatus
			require.True(t, errors.As(err, &statusErr))
			status := statusErr.Status()
			assert.Equal(t, tt.wantCode, status.Code)
			assert.Equal(t, tt.wantReason, status.Reason)
			require.NotNil(t, status.Details)
			assert.Equal(t, "some-plugin", status.Details.Name)
			require.Len(t, status.Details.Causes, 1)
			assert.Equal(t, tt.wantCause, status.Details.Causes[0].Type)
		})
	}

	t.Run("not found stays a 404", func(t *testing.T) {
		provider := meta.NewProviderManager(&selectiveProvider{})
		mockClient := &mockResourceClient{
			getFunc: func(_ context.Context, _ resource.Identifier) (resource.Object, error) {
				return &pluginsv0alpha1.Plugin{
					ObjectMeta: metav1.ObjectMeta{Name: "some-plugin", Namespace: "default"},
					Spec:       pluginsv0alpha1.PluginSpec{Id: "some-plugin", Version: "1.0.0"},
				}, nil
			},
		}
		storage := NewMetaStorage(&logging.NoOpLogger{}, provider, func(_ context.Context) (*pluginsv0alpha1.PluginClient, error) {
			return pluginsv0alpha1.NewPluginClient(mockClient), nil
		})

		_, err := storage.Get(testContext("default"), "some-plugin", nil)
		assert.True(t, apierrors.IsNotFound(err))
	})
}

// byIDProvider returns MetaSpecs keyed by plugin ID.
type byIDProvider struct {
	metaByID map[string]pluginsv0alpha1.MetaSpec
}

func (b *byIDProvider) Name() string {
	return "byID"
}

func (b *byIDProvider) Resolve(_ context.Context, ref meta.PluginRef) meta.Resolution {
	m, ok := b.metaByID[ref.ID]
	if !ok {
		return meta.Absent("")
	}
	return meta.Found(m, time.Hour)
}

func TestMetaStorage_List_ClientCancelledIsNotReportedAsServerFault(t *testing.T) {
	provider := meta.NewProviderManager(&stubProvider{})

	mockClient := &mockResourceClient{
		listFunc: func(_ context.Context, _ string, _ resource.ListOptions) (resource.ListObject, error) {
			return nil, context.Canceled
		},
	}

	storage := NewMetaStorage(&logging.NoOpLogger{}, provider, func(_ context.Context) (*pluginsv0alpha1.PluginClient, error) {
		return pluginsv0alpha1.NewPluginClient(mockClient), nil
	})

	_, err := storage.List(testContext("default"), nil)
	require.Error(t, err)

	var statusErr *apierrors.StatusError
	require.True(t, errors.As(err, &statusErr), "expected a *apierrors.StatusError, got %T", err)
	assert.EqualValues(t, 499, statusErr.Status().Code, "a client cancellation must not be reported as a 500")
}

func TestMetaStorage_Get_ClientCancelledIsNotReportedAsServerFault(t *testing.T) {
	provider := meta.NewProviderManager(&stubProvider{})

	mockClient := &mockResourceClient{
		getFunc: func(_ context.Context, _ resource.Identifier) (resource.Object, error) {
			return nil, context.Canceled
		},
	}

	storage := NewMetaStorage(&logging.NoOpLogger{}, provider, func(_ context.Context) (*pluginsv0alpha1.PluginClient, error) {
		return pluginsv0alpha1.NewPluginClient(mockClient), nil
	})

	_, err := storage.Get(testContext("default"), "test-plugin", &metav1.GetOptions{})
	require.Error(t, err)

	var statusErr *apierrors.StatusError
	require.True(t, errors.As(err, &statusErr), "expected a *apierrors.StatusError, got %T", err)
	assert.EqualValues(t, 499, statusErr.Status().Code)
}

func TestWrapStorageError(t *testing.T) {
	gr := schema.GroupResource{Group: "plugins.grafana.app", Resource: "metas"}

	t.Run("context.Canceled maps to 499, not 500", func(t *testing.T) {
		err := wrapStorageError(fmt.Errorf("failed to list plugins: %w", context.Canceled), "get", gr, "test-plugin")

		var statusErr *apierrors.StatusError
		require.True(t, errors.As(err, &statusErr))
		assert.EqualValues(t, 499, statusErr.Status().Code)
		// apierrors.NewGenericServerResponse would silently discard the real
		// error text for an unrecognized code like 499 -- guard against
		// reintroducing that by asserting our message actually survives.
		assert.Contains(t, statusErr.Status().Message, "failed to list plugins")

		require.NotNil(t, statusErr.Status().Details)
		assert.Equal(t, gr.Group, statusErr.Status().Details.Group)
		assert.Equal(t, gr.Resource, statusErr.Status().Details.Kind)
		assert.Equal(t, "test-plugin", statusErr.Status().Details.Name)
	})

	t.Run("context.DeadlineExceeded maps to 504, not 500", func(t *testing.T) {
		err := wrapStorageError(context.DeadlineExceeded, "list", gr, "")

		var statusErr *apierrors.StatusError
		require.True(t, errors.As(err, &statusErr))
		assert.EqualValues(t, 504, statusErr.Status().Code)
	})

	t.Run("a wrapped context.Canceled is still detected", func(t *testing.T) {
		err := wrapStorageError(fmt.Errorf("failed to list plugins: %w", context.Canceled), "list", gr, "")

		var statusErr *apierrors.StatusError
		require.True(t, errors.As(err, &statusErr))
		assert.EqualValues(t, 499, statusErr.Status().Code)
	})

	t.Run("other errors still map to 500", func(t *testing.T) {
		err := wrapStorageError(errors.New("boom"), "get", gr, "test-plugin")

		var statusErr *apierrors.StatusError
		require.True(t, errors.As(err, &statusErr))
		assert.EqualValues(t, 500, statusErr.Status().Code)
	})
}

// stubProvider always returns the same MetaSpec.
type stubProvider struct {
	meta pluginsv0alpha1.MetaSpec
}

func (s *stubProvider) Name() string {
	return "stub"
}

func (s *stubProvider) Resolve(_ context.Context, _ meta.PluginRef) meta.Resolution {
	return meta.Found(s.meta, time.Hour)
}

// slowProvider simulates latency per Resolve call and tracks whether
// multiple goroutines were ever active at the same time.
type slowProvider struct {
	delay      time.Duration
	meta       pluginsv0alpha1.MetaSpec
	active     *atomic.Int32
	concurrent *atomic.Bool
}

func (s *slowProvider) Name() string {
	return "slow"
}

func (s *slowProvider) Resolve(_ context.Context, _ meta.PluginRef) meta.Resolution {
	if s.active.Add(1) > 1 {
		s.concurrent.Store(true)
	}
	time.Sleep(s.delay)
	s.active.Add(-1)
	return meta.Found(s.meta, time.Hour)
}

// selectiveProvider only succeeds for plugins in succeedIDs.
type selectiveProvider struct {
	succeedIDs map[string]bool
	// errs overrides the resolution for an ID; any other unknown ID is absent.
	errs map[string]meta.Resolution
}

func (s *selectiveProvider) Name() string {
	return "selective"
}

func (s *selectiveProvider) Resolve(_ context.Context, ref meta.PluginRef) meta.Resolution {
	if s.succeedIDs[ref.ID] {
		return meta.Found(pluginsv0alpha1.MetaSpec{PluginJson: pluginsv0alpha1.MetaJSONData{Id: ref.ID}}, time.Hour)
	}
	if res, ok := s.errs[ref.ID]; ok {
		return res
	}
	return meta.Absent("")
}

// mockResourceClient implements resource.Client with only List/Get wired up.
type mockResourceClient struct {
	resource.Client
	listFunc func(ctx context.Context, namespace string, opts resource.ListOptions) (resource.ListObject, error)
	getFunc  func(ctx context.Context, identifier resource.Identifier) (resource.Object, error)
}

func (m *mockResourceClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (resource.ListObject, error) {
	return m.listFunc(ctx, namespace, opts)
}

func (m *mockResourceClient) Get(ctx context.Context, identifier resource.Identifier) (resource.Object, error) {
	return m.getFunc(ctx, identifier)
}

func (m *mockResourceClient) ListInto(ctx context.Context, namespace string, opts resource.ListOptions, into resource.ListObject) error {
	list, err := m.listFunc(ctx, namespace, opts)
	if err != nil {
		return err
	}
	into.SetItems(list.GetItems())
	return nil
}

func testContext(namespace string) context.Context {
	return k8srequest.WithNamespace(context.Background(), namespace)
}
