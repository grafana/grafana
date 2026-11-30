package operators

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientrest "k8s.io/client-go/rest"

	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	provisioningoperators "github.com/grafana/grafana/pkg/operators/provisioning"
	provisioningapis "github.com/grafana/grafana/pkg/registry/apis/provisioning"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/setting"
)

func TestProvideConnectionControllerService(t *testing.T) {
	t.Run("is disabled without the provisioning API", func(t *testing.T) {
		svc := ProvideConnectionControllerService(setting.NewCfg(), nil, nil, prometheus.NewRegistry(), tracing.NewNoopTracerService(), nil, provisioningapis.ProvideInformerMetrics(prometheus.NewRegistry()))
		require.True(t, svc.IsDisabled())
		require.Equal(t, provisioningapis.ConnectionControllerServiceName, svc.ServiceName())
	})

	t.Run("is disabled with the controllers", func(t *testing.T) {
		svc := ProvideConnectionControllerService(&setting.Cfg{DisableControllers: true}, &provisioningapis.APIBuilder{}, nil, prometheus.NewRegistry(), tracing.NewNoopTracerService(), nil, provisioningapis.ProvideInformerMetrics(prometheus.NewRegistry()))
		require.True(t, svc.IsDisabled())
	})
}

func TestProvisioningControllerSettings(t *testing.T) {
	cfg := setting.NewCfg()
	require.Equal(t, setting.ProvisioningControllerResyncIntervalDefault, provisioningControllerSettings(cfg).Resync)

	cfg.ProvisioningControllerResyncInterval = 5 * time.Minute
	require.Equal(t, 5*time.Minute, provisioningControllerSettings(cfg).Resync)
}

func TestConnectionControllerService_Run(t *testing.T) {
	t.Run("runs the standalone connection operator on the loopback config", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			api := &fakeProvisioningAPI{listed: make(chan string, 1)}
			loopbackReady := make(chan struct{})
			svc := newTestConnectionControllerService(t, func(ctx context.Context) (*clientrest.Config, error) {
				select {
				case <-loopbackReady:
					return &clientrest.Config{Host: "https://loopback", Transport: api}, nil
				case <-ctx.Done():
					return nil, context.Cause(ctx)
				}
			})

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()
			require.Empty(t, api.listed, "operator started before the provisioning API was served")

			close(loopbackReady)
			synctest.Wait()
			require.Equal(t, "loopback", <-api.listed, "the controller must read connections through the loopback config")

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.Equal(t, services.Terminated, svc.State())
		})
	})

	t.Run("stops cleanly before the provisioning API is served", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			svc := newTestConnectionControllerService(t, func(ctx context.Context) (*clientrest.Config, error) {
				<-ctx.Done()
				return nil, context.Cause(ctx)
			})

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.Equal(t, services.Terminated, svc.State())
		})
	})
}

func newTestConnectionControllerService(t *testing.T, awaitStart func(context.Context) (*clientrest.Config, error)) *ConnectionControllerService {
	t.Helper()
	reg := prometheus.NewRegistry()
	return newConnectionControllerService(setting.NewCfg(), reg, awaitStart, []provisioningoperators.Option{
		provisioningoperators.WithConnectionFactory(connection.NewMockFactory(t)),
		provisioningoperators.WithKeysLister(func(gvr schema.GroupVersionResource) keysapi.Lister {
			return keysapi.NewHTTPLister(nil, gvr)
		}),
		provisioningoperators.WithInformerMetrics(informer.NewControllerMetrics(reg)),
	}, inprocess.Options{Tracer: tracing.NewNoopTracerService()})
}

// fakeProvisioningAPI records the host of the first request, serves an empty
// connection list and holds watches open until the request is cancelled.
type fakeProvisioningAPI struct {
	listed chan string
}

func (f *fakeProvisioningAPI) RoundTrip(req *http.Request) (*http.Response, error) {
	select {
	case f.listed <- req.URL.Host:
	default:
	}
	if req.URL.Query().Get("watch") == "true" {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	body := `{"apiVersion":"provisioning.grafana.app/v0alpha1","kind":"ConnectionList","metadata":{"resourceVersion":"1"},"items":[]}`
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}
