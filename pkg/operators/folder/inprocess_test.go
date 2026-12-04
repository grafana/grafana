package folder_test

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	clientrest "k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/infra/tracing"
	foldercontroller "github.com/grafana/grafana/pkg/operators/folder"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	"github.com/grafana/grafana/pkg/operators/runner"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// fakeKeys lists no folders, or blocks until its context ends when block is set.
type fakeKeys struct {
	block    bool
	lists    atomic.Int32
	returned atomic.Bool
}

func (f *fakeKeys) ListKeys(ctx context.Context) (int64, iter.Seq2[keysapi.Key, error]) {
	f.lists.Add(1)
	if !f.block {
		return 1, func(func(keysapi.Key, error) bool) {}
	}
	<-ctx.Done()
	// A list that takes a moment to give up, so a service that does not wait for it returns first.
	time.Sleep(time.Second)
	f.returned.Store(true)
	return 0, func(yield func(keysapi.Key, error) bool) { yield(keysapi.Key{}, context.Cause(ctx)) }
}

// noRequests fails the test on any call to the loopback API, which an empty folder set never makes.
type noRequests struct{ t *testing.T }

func (n noRequests) RoundTrip(req *http.Request) (*http.Response, error) {
	n.t.Errorf("unexpected request: %s %s", req.Method, req.URL)
	return nil, errors.New("unexpected request")
}

type fakeSearch struct{ resourcepb.ResourceIndexClient }

func newInProcessService(t *testing.T, keys keysapi.Lister) *inprocess.Service {
	t.Helper()
	// The server's own database is injected, so the registered factory must never be asked for one.
	foldercontroller.WithFactory(t, func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
		t.Error("the registered legacy database factory must not run in-process")
		return nil, nil, errors.New("unexpected factory call")
	})
	op := foldercontroller.NewInProcess(foldercontroller.InProcessDeps{
		Search:   fakeSearch{},
		Keys:     keys,
		LegacyDB: legacysql.NewDatabaseProvider(nil),
	})
	awaitStart := func(context.Context) (*clientrest.Config, error) {
		return &clientrest.Config{Host: "https://loopback", Transport: noRequests{t}}, nil
	}
	return inprocess.New(op, setting.NewCfg(), prometheus.NewRegistry(), awaitStart, inprocess.Options{Tracer: tracing.NewNoopTracerService()})
}

func TestInProcessService_Run(t *testing.T) {
	t.Run("syncs without NATS and stops cleanly", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			keys := &fakeKeys{}
			svc := newInProcessService(t, keys)

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()
			require.Equal(t, int32(1), keys.lists.Load(), "the informer lists folder keys once to sync")

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.Equal(t, services.Terminated, svc.State())
		})
	})

	t.Run("stops before the first list completes and joins the informer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			keys := &fakeKeys{block: true}
			svc := newInProcessService(t, keys)

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()
			require.Equal(t, int32(1), keys.lists.Load(), "the first list is in flight")
			require.False(t, keys.returned.Load())

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.Equal(t, services.Terminated, svc.State())
			require.True(t, keys.returned.Load(), "the service must not return while the informer still uses the server's clients")
		})
	})
}
