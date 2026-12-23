package migrate

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

type markerTestClient struct {
	dynamic.ResourceInterface
	mu       sync.Mutex
	getFn    func(call int) (*unstructured.Unstructured, error)
	updateFn func(call int, obj *unstructured.Unstructured) (*unstructured.Unstructured, error)
	gets     int
	updates  []*unstructured.Unstructured
}

func (c *markerTestClient) Get(_ context.Context, _ string, _ metav1.GetOptions, _ ...string) (*unstructured.Unstructured, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gets++
	return c.getFn(c.gets)
}

func (c *markerTestClient) Update(_ context.Context, obj *unstructured.Unstructured, _ metav1.UpdateOptions, _ ...string) (*unstructured.Unstructured, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.updates = append(c.updates, obj.DeepCopy())
	if c.updateFn == nil {
		return obj, nil
	}
	return c.updateFn(len(c.updates), obj)
}

func TestTakeoverMarker_MarkForTakeover(t *testing.T) {
	repo := &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns", UID: "repo-uid"},
	}
	mark := resources.TakeoverMark(resources.RepoRef{Name: "test-repo", UID: "repo-uid"})
	ids := []resources.ResourceIdentifier{{Name: "dash-1", Group: "dashboard.grafana.app", Kind: "Dashboard"}}

	dashboard := func(annotations map[string]string) *unstructured.Unstructured {
		obj := &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "dashboard.grafana.app/v1",
			"kind":       "Dashboard",
			"metadata":   map[string]interface{}{"name": "dash-1", "namespace": "test-ns", "resourceVersion": "5"},
		}}
		obj.SetAnnotations(annotations)
		return obj
	}

	newMarker := func(t *testing.T, client dynamic.ResourceInterface) TakeoverMarker {
		clients := &mockClients{}
		clients.On("ForKind", mock.Anything, schema.GroupVersionKind{Group: "dashboard.grafana.app", Kind: "Dashboard"}).
			Return(client, schema.GroupVersionResource{}, nil)
		factory := resources.NewMockClientFactory(t)
		factory.On("Clients", mock.Anything, "test-ns").Return(clients, nil)
		return NewTakeoverMarker(factory)
	}

	t.Run("marks an unmanaged resource and keeps its resourceVersion", func(t *testing.T) {
		client := &markerTestClient{getFn: func(int) (*unstructured.Unstructured, error) {
			return dashboard(map[string]string{"keep": "me"}), nil
		}}

		require.NoError(t, newMarker(t, client).MarkForTakeover(t.Context(), repo, ids))

		require.Len(t, client.updates, 1)
		require.Equal(t, mark, client.updates[0].GetAnnotations()[utils.AnnoKeyTakeoverBy])
		require.Equal(t, "me", client.updates[0].GetAnnotations()["keep"])
		require.Equal(t, "5", client.updates[0].GetResourceVersion(), "the update must carry the resourceVersion that was read")
	})

	t.Run("skips a resource that a manager owns", func(t *testing.T) {
		client := &markerTestClient{getFn: func(int) (*unstructured.Unstructured, error) {
			return dashboard(map[string]string{
				utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
				utils.AnnoKeyManagerIdentity: "tf-1",
			}), nil
		}}

		require.NoError(t, newMarker(t, client).MarkForTakeover(t.Context(), repo, ids))
		require.Empty(t, client.updates)
	})

	t.Run("skips a resource that already has the mark", func(t *testing.T) {
		client := &markerTestClient{getFn: func(int) (*unstructured.Unstructured, error) {
			return dashboard(map[string]string{utils.AnnoKeyTakeoverBy: mark}), nil
		}}

		require.NoError(t, newMarker(t, client).MarkForTakeover(t.Context(), repo, ids))
		require.Empty(t, client.updates)
	})

	t.Run("skips a resource that no longer exists", func(t *testing.T) {
		client := &markerTestClient{getFn: func(int) (*unstructured.Unstructured, error) {
			return nil, apierrors.NewNotFound(schema.GroupResource{Group: "dashboard.grafana.app", Resource: "dashboards"}, "dash-1")
		}}

		require.NoError(t, newMarker(t, client).MarkForTakeover(t.Context(), repo, ids))
		require.Empty(t, client.updates)
	})

	t.Run("reads the resource again after a conflict", func(t *testing.T) {
		client := &markerTestClient{
			getFn: func(int) (*unstructured.Unstructured, error) { return dashboard(nil), nil },
			updateFn: func(call int, obj *unstructured.Unstructured) (*unstructured.Unstructured, error) {
				if call == 1 {
					return nil, apierrors.NewConflict(schema.GroupResource{Group: "dashboard.grafana.app", Resource: "dashboards"}, "dash-1", errors.New("changed"))
				}
				return obj, nil
			},
		}

		require.NoError(t, newMarker(t, client).MarkForTakeover(t.Context(), repo, ids))
		require.Equal(t, 2, client.gets)
		require.Len(t, client.updates, 2)
	})

	t.Run("fails when the server does not keep the mark", func(t *testing.T) {
		client := &markerTestClient{
			getFn: func(int) (*unstructured.Unstructured, error) { return dashboard(nil), nil },
			updateFn: func(_ int, _ *unstructured.Unstructured) (*unstructured.Unstructured, error) {
				return dashboard(nil), nil
			},
		}

		err := newMarker(t, client).MarkForTakeover(t.Context(), repo, ids)
		require.ErrorIs(t, err, errMarkNotKept)
		require.ErrorContains(t, err, "mark dashboard.grafana.app/Dashboard dash-1 for takeover")
	})

	t.Run("writes nothing when a later kind has no client", func(t *testing.T) {
		client := &markerTestClient{getFn: func(int) (*unstructured.Unstructured, error) { return dashboard(nil), nil }}
		clients := &mockClients{}
		clients.On("ForKind", mock.Anything, schema.GroupVersionKind{Group: "dashboard.grafana.app", Kind: "Dashboard"}).
			Return(client, schema.GroupVersionResource{}, nil)
		clients.On("ForKind", mock.Anything, schema.GroupVersionKind{Group: "other.grafana.app", Kind: "Other"}).
			Return(nil, schema.GroupVersionResource{}, errors.New("unsupported kind"))
		factory := resources.NewMockClientFactory(t)
		factory.On("Clients", mock.Anything, "test-ns").Return(clients, nil)

		err := NewTakeoverMarker(factory).MarkForTakeover(t.Context(), repo, []resources.ResourceIdentifier{
			{Name: "dash-1", Group: "dashboard.grafana.app", Kind: "Dashboard"},
			{Name: "other-1", Group: "other.grafana.app", Kind: "Other"},
		})
		require.ErrorContains(t, err, "unsupported kind")
		require.Zero(t, client.gets, "no resource is touched before every client resolves")
	})

	t.Run("fails when there is no client for the kind", func(t *testing.T) {
		clients := &mockClients{}
		clients.On("ForKind", mock.Anything, mock.Anything).
			Return(nil, schema.GroupVersionResource{}, errors.New("unsupported kind"))
		factory := resources.NewMockClientFactory(t)
		factory.On("Clients", mock.Anything, "test-ns").Return(clients, nil)

		err := NewTakeoverMarker(factory).MarkForTakeover(t.Context(), repo, ids)
		require.ErrorContains(t, err, "unsupported kind")
	})
}
