package cascadedelete

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
)

func TestPanelOwnerRoute(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Query().Get("folder") != "target" || r.URL.Query().Get("uid") != "incarnation" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/apis/dashboard.grafana.app/v0alpha1/namespaces/stacks-6603/folderpanelcleanups":
			w.WriteHeader(http.StatusNoContent)
		case "/apis/dashboard.grafana.app/v0alpha1/namespaces/stacks-6724/folderpanelcleanups":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	owner, err := rest.UnversionedRESTClientFor(dynamic.ConfigFor(&rest.Config{Host: server.URL}))
	require.NoError(t, err)
	c := &Controller{reconciler: &Reconciler{}}
	WithPanelOwner(owner)(c)
	f := &folders.Folder{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "stacks-6603", UID: "incarnation"}}
	require.NoError(t, c.reconciler.cleanupPanels(t.Context(), f))
	require.EqualValues(t, 1, calls.Load())
	f.Namespace = "stacks-6724"
	require.ErrorContains(t, c.reconciler.cleanupPanels(t.Context(), f), "unexpected status 200")
	require.EqualValues(t, 2, calls.Load())
}
