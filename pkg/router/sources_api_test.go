package router_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/pkg/router"
)

// Use only the exported API, as a source in another repository must.
func TestSourcesLoaderPublicLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fetcher := &externalSource{results: make(chan sourceResult)}
		source := router.NewPolledSource("external", fetcher, time.Minute)
		loader := router.NewSourcesLoader(router.SourcesLoaderOptions{Sources: []*router.PolledSource{source}})
		service, ok := loader.(services.Service)
		require.True(t, ok)
		dirty, err := loader.Notify(t.Context())
		require.NoError(t, err)
		_, err = loader.Load(t.Context())
		require.Error(t, err, "an unpolled source must not publish an empty snapshot")

		require.NoError(t, services.StartAndAwaitRunning(t.Context(), service))
		defer func() {
			require.NoError(t, services.StopAndAwaitTerminated(context.WithoutCancel(t.Context()), service))
		}()

		fetcher.results <- sourceResult{err: errors.New("source unavailable")}
		synctest.Wait()
		require.Len(t, dirty, 1, "the first attempt wakes reconciliation even when it fails")
		<-dirty
		_, err = loader.Load(t.Context())
		require.Error(t, err, "a failed initial poll does not end the startup grace period")

		first := externalBackend{key: "first"}
		fetcher.results <- sourceResult{backends: []router.Backend{first}}
		synctest.Wait()
		require.Len(t, dirty, 1)
		<-dirty
		backends, err := loader.Load(t.Context())
		require.NoError(t, err)
		require.Equal(t, []router.Backend{first}, backends)

		fetcher.results <- sourceResult{backends: []router.Backend{first}}
		synctest.Wait()
		require.Empty(t, dirty, "unchanged polls must not wake reconciliation")

		fetcher.results <- sourceResult{err: errors.New("source unavailable")}
		synctest.Wait()
		backends, err = loader.Load(t.Context())
		require.NoError(t, err)
		require.Equal(t, []router.Backend{first}, backends, "failed polls keep the last good routes")
		require.Empty(t, dirty, "a later failure does not change the routes")

		fetcher.results <- sourceResult{backends: []router.Backend{first}}
		synctest.Wait()
		require.Len(t, dirty, 1, "recovery wakes reconciliation even if the routes did not change")

		second := externalBackend{key: "second"}
		fetcher.results <- sourceResult{backends: []router.Backend{second}}
		synctest.Wait()
		require.Len(t, dirty, 1, "changes coalesce while reconciliation is pending")
		<-dirty
		backends, err = loader.Load(t.Context())
		require.NoError(t, err)
		require.Equal(t, []router.Backend{second}, backends, "a wake reads the latest complete snapshot")

		// Leave the next fetch waiting for a result: shutdown must cancel it.
		synctest.Sleep(time.Minute)
		synctest.Wait()
		require.NoError(t, services.StopAndAwaitTerminated(t.Context(), service))
		require.True(t, fetcher.canceled)
	})
}

type sourceResult struct {
	backends []router.Backend
	err      error
}

type externalSource struct {
	results  chan sourceResult
	canceled bool
}

func (s *externalSource) Fetch(ctx context.Context) ([]router.Backend, int, error) {
	select {
	case result := <-s.results:
		return result.backends, 0, result.err
	case <-ctx.Done():
		s.canceled = true
		return nil, 0, ctx.Err()
	}
}

type externalBackend struct{ key string }

func (b externalBackend) Key() string { return b.key }
func (externalBackend) Group() metav1.APIGroup {
	return metav1.APIGroup{Name: "external.ext.grafana.app"}
}
func (externalBackend) Source() string { return "external" }
func (externalBackend) Load(context.Context) (http.Handler, error) {
	return http.NotFoundHandler(), nil
}
