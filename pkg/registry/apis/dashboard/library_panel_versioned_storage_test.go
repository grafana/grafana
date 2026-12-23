package dashboard

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
	metainternalversion "k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
)

func TestLibraryPanelBetaWatchEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		upstream := watch.NewFake()
		store := &libraryPanelBetaWatchStorage{watcher: &watchableLibraryPanelStorage{watcher: upstream}}
		stream, err := store.Watch(t.Context(), &metainternalversion.ListOptions{})
		require.NoError(t, err)
		defer stream.Stop()

		panel := &dashv0.LibraryPanel{}
		panel.Spec.Title, panel.Spec.Type = "Library", "text"
		upstream.Modify(panel)
		event := <-stream.ResultChan()
		require.Equal(t, watch.Modified, event.Type)
		require.IsType(t, &dashv1beta1.LibraryPanel{}, event.Object)
		got := event.Object.(*dashv1beta1.LibraryPanel)
		require.Equal(t, "Library", got.Spec.Title)
		require.Equal(t, "text", got.Spec.Panel["type"])

		upstream.Action(watch.Bookmark, &dashv0.LibraryPanel{ObjectMeta: metav1.ObjectMeta{ResourceVersion: "42"}})
		event = <-stream.ResultChan()
		require.Equal(t, watch.Bookmark, event.Type)
		require.Equal(t, "42", event.Object.(*dashv1beta1.LibraryPanel).ResourceVersion)

		upstream.Add(&metav1.PartialObjectMetadata{})
		event = <-stream.ResultChan()
		require.Equal(t, watch.Error, event.Type)
		require.Equal(t, metav1.StatusReasonInternalError, event.Object.(*metav1.Status).Reason)

		status := &metav1.Status{Reason: metav1.StatusReasonExpired}
		upstream.Error(status)
		require.Equal(t, watch.Event{Type: watch.Error, Object: status}, <-stream.ResultChan())
		upstream.Stop()
		_, open := <-stream.ResultChan()
		require.False(t, open)
	})
}

func TestLibraryPanelBetaWatchDisconnect(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func(watch.Interface, context.CancelFunc)
	}{
		{"stop", func(w watch.Interface, _ context.CancelFunc) { w.Stop() }},
		{"cancel", func(_ watch.Interface, cancel context.CancelFunc) { cancel() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				upstream := watch.NewFake()
				store := &libraryPanelBetaWatchStorage{watcher: &watchableLibraryPanelStorage{watcher: upstream}}
				stream, err := store.Watch(ctx, &metainternalversion.ListOptions{})
				require.NoError(t, err)
				defer stream.Stop()

				// The HTTP handler can disconnect while the converted event is waiting for a reader.
				upstream.Add(&dashv0.LibraryPanel{})
				synctest.Wait()
				tc.stop(stream, cancel)
				synctest.Wait()

				_, open := <-stream.ResultChan()
				require.False(t, open, "the watch should close without a reader draining the pending event")
				require.True(t, upstream.IsStopped())
			})
		})
	}
}
