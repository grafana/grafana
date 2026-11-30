package inprocess_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/operators/inprocess"
	"github.com/grafana/grafana/pkg/operators/provisioning"
	"github.com/grafana/grafana/pkg/setting"
)

// The provisioning jobs operator only needs the provisioning apiserver, so the
// Grafana server can host it without any standalone [operator] or
// [grpc_client_authentication] settings.
func TestHostsTheProvisioningJobsOperator(t *testing.T) {
	type request struct{ path, auth string }
	requests := make(chan request, 16)
	apiserver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case requests <- request{path: r.URL.Path, auth: r.Header.Get("Authorization")}:
		default:
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"kind":"JobList","apiVersion":"provisioning.grafana.app/v0alpha1","metadata":{},"items":[]}`)
	}))
	t.Cleanup(apiserver.Close)

	ctx, cancel := context.WithCancel(t.Context())
	svc := inprocess.New(provisioning.JobsOperator, inprocess.Deps{
		Cfg: setting.NewCfg(),
		AwaitLoopback: func(context.Context) (*rest.Config, error) {
			return &rest.Config{Host: apiserver.URL, BearerToken: "loopback-token"}, nil
		},
	})
	runErr := make(chan error, 1)
	go func() { runErr <- svc.Run(ctx) }()

	select {
	case got := <-requests:
		require.Contains(t, got.path, "/apis/provisioning.grafana.app/")
		require.Equal(t, "Bearer loopback-token", got.auth)
	case err := <-runErr:
		t.Fatalf("operator stopped before reaching the apiserver: %v", err)
	}

	cancel()
	require.NoError(t, <-runErr)
}
