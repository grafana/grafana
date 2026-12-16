package provisioning

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	clientrest "k8s.io/client-go/rest"
	clienttesting "k8s.io/client-go/testing"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	clientset "github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned"
	fakeclientset "github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned/fake"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/bootstrap"
	"github.com/grafana/grafana/pkg/services/org/orgtest"
	"github.com/grafana/grafana/pkg/setting"
)

func TestBootstrapService_IsDisabled(t *testing.T) {
	tests := []struct {
		name                string
		builder             *APIBuilder
		controllersDisabled bool
		want                bool
	}{
		{name: "provisioning disabled", builder: nil, want: true},
		{name: "controllers disabled", builder: &APIBuilder{}, controllersDisabled: true, want: false},
		{name: "controllers enabled", builder: &APIBuilder{}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, err := ProvideBootstrapService(&setting.Cfg{DisableControllers: tt.controllersDisabled}, tt.builder, orgtest.NewOrgServiceFake())
			require.NoError(t, err)
			require.Equal(t, tt.want, svc.IsDisabled())
			// The background service manager looks up this name in its
			// dependency map; any other name would start it after Core.
			require.Equal(t, BootstrapServiceName, svc.ServiceName())
		})
	}
}

func TestProvideBootstrapService_Config(t *testing.T) {
	t.Run("reads bootstrap_path when provisioning is enabled", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.ProvisioningBootstrapPath = "/etc/grafana/bootstrap"
		cfg.ProvisioningAllowedTargets = []string{string(bootstrap.SyncTarget)}

		svc, err := ProvideBootstrapService(cfg, &APIBuilder{}, orgtest.NewOrgServiceFake())
		require.NoError(t, err)
		require.Equal(t, "/etc/grafana/bootstrap", svc.registrar.Path)
		require.Equal(t, "default", svc.registrar.DefaultNamespace)
		require.True(t, svc.registrar.Reconcilable())
	})

	t.Run("reconciles with no path so previously registered repositories are removed", func(t *testing.T) {
		svc, err := ProvideBootstrapService(setting.NewCfg(), &APIBuilder{}, orgtest.NewOrgServiceFake())
		require.NoError(t, err)
		require.Empty(t, svc.registrar.Path)
		require.True(t, svc.registrar.Reconcilable())
	})

	t.Run("ignores the configuration when provisioning is disabled", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.ProvisioningBootstrapPath = "relative/path"

		svc, err := ProvideBootstrapService(cfg, nil, orgtest.NewOrgServiceFake())
		require.NoError(t, err)
		require.False(t, svc.registrar.Reconcilable())
	})

	t.Run("rejects an invalid bootstrap_path", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.ProvisioningBootstrapPath = "relative/path"

		_, err := ProvideBootstrapService(cfg, &APIBuilder{}, orgtest.NewOrgServiceFake())
		require.Error(t, err)
	})
}

// newTestBootstrapService reconciles registrar against client, recording the rest config the
// clientset was built for.
func newTestBootstrapService(registrar bootstrap.Registrar, client *fakeclientset.Clientset) (*BootstrapService, *APIBuilder, <-chan *clientrest.Config) {
	builder := &APIBuilder{loopbackReady: make(chan struct{})}
	svc, _ := ProvideBootstrapService(nil, nil, orgtest.NewOrgServiceFake())
	svc.builder = builder
	svc.registrar = registrar
	// Long enough that no tick fires during a test: the periodic pass is covered in the
	// bootstrap package, and a tick here would race the assertions.
	svc.interval = time.Hour
	got := make(chan *clientrest.Config, 1)
	svc.clientset = func(restConfig *clientrest.Config) (clientset.Interface, error) {
		got <- restConfig
		return client, nil
	}
	return svc, builder, got
}

// testRegistrar registers the bootstrap repository in the default namespace alone.
func testRegistrar(path string) bootstrap.Registrar {
	return bootstrap.Registrar{
		Path:             path,
		DefaultNamespace: "default",
		Orgs:             func(context.Context) ([]string, error) { return []string{"default"}, nil },
	}
}

func createdRepositories(client *fakeclientset.Clientset) []string {
	var out []string
	for _, action := range client.Actions() {
		if create, ok := action.(clienttesting.CreateAction); ok && action.GetVerb() == "create" {
			out = append(out, create.GetObject().(*provisioning.Repository).Name)
		}
	}
	return out
}

func newBootstrapClient() *fakeclientset.Clientset {
	//nolint:staticcheck // NewClientset requires schema registration not available for this type.
	return fakeclientset.NewSimpleClientset()
}

func TestBootstrapService_Run(t *testing.T) {
	t.Run("reconciles on the loopback config, then signals done and keeps running", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			client := newBootstrapClient()
			svc, builder, got := newTestBootstrapService(testRegistrar("/bootstrap"), client)
			var svcRef = svc
			client.PrependReactor("get", "repositories", func(clienttesting.Action) (bool, runtime.Object, error) {
				assert.False(t, isClosed(svcRef.Done()), "done signalled before the bootstrap repository was reconciled")
				return false, nil, nil
			})
			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()

			synctest.Wait()
			require.Empty(t, got, "reconciled before the provisioning API was served")
			require.False(t, isClosed(svc.Done()))

			loopback := &clientrest.Config{Host: "https://loopback"}
			builder.publishLoopbackConfig(loopback)
			synctest.Wait()
			requireLoopbackConfig(t, loopback, <-got)
			require.Equal(t, []string{bootstrap.Name}, createdRepositories(client))
			require.True(t, isClosed(svc.Done()))
			require.Equal(t, services.Running, svc.State(), "must stay running so the modules depending on it can start")

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.Equal(t, services.Terminated, svc.State())
		})
	})

	t.Run("signals done and keeps running when reconcile fails", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			client := newBootstrapClient()
			client.PrependReactor("get", "repositories", func(clienttesting.Action) (bool, runtime.Object, error) {
				return true, nil, apierrors.NewInternalError(errors.New("boom"))
			})
			svc, builder, _ := newTestBootstrapService(testRegistrar("/bootstrap"), client)
			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()

			builder.publishLoopbackConfig(&clientrest.Config{})
			synctest.Wait()
			require.True(t, isClosed(svc.Done()), "a failed reconcile must not leave the repository controller waiting forever")
			require.Equal(t, services.Running, svc.State(), "a failed reconcile must not fail the service")

			svc.StopAsync()
			require.NoError(t, <-runErr)
		})
	})

	t.Run("signals done when there is nothing to reconcile", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			svc, builder, got := newTestBootstrapService(bootstrap.Registrar{}, newBootstrapClient())
			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()

			builder.publishLoopbackConfig(&clientrest.Config{})
			synctest.Wait()
			require.True(t, isClosed(svc.Done()))
			require.Empty(t, got, "nothing to reconcile without an org lister")

			svc.StopAsync()
			require.NoError(t, <-runErr)
		})
	})

	t.Run("signals done when stopped before the provisioning API is served", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			svc, _, got := newTestBootstrapService(testRegistrar(""), newBootstrapClient())
			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.Equal(t, services.Terminated, svc.State())
			require.True(t, isClosed(svc.Done()))
			require.Empty(t, got)
		})
	})

	t.Run("reads the bootstrap repository through the loopback config", func(t *testing.T) {
		requested := make(chan string, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case requested <- r.Method + " " + r.URL.Path:
			default:
			}
			http.NotFound(w, r)
		}))
		t.Cleanup(server.Close)

		builder := &APIBuilder{loopbackReady: make(chan struct{})}
		builder.publishLoopbackConfig(&clientrest.Config{Host: server.URL})
		svc, err := ProvideBootstrapService(setting.NewCfg(), builder, orgtest.NewOrgServiceFake())
		require.NoError(t, err)
		runErr := make(chan error, 1)
		go func() { runErr <- svc.Run(t.Context()) }()
		t.Cleanup(svc.StopAsync)

		receive(t, svc.Done(), runErr)
		require.Equal(t, "GET /apis/provisioning.grafana.app/v0alpha1/namespaces/default/repositories/bootstrap", receive(t, requested, runErr))

		svc.StopAsync()
		require.NoError(t, waitForRun(t, runErr))
	})
}

func TestAPIBuilder_GetReadyzChecks(t *testing.T) {
	t.Run("has no check without a bootstrap service", func(t *testing.T) {
		require.Empty(t, (&APIBuilder{}).GetReadyzChecks())
	})

	t.Run("is not ready until the bootstrap repository is reconciled", func(t *testing.T) {
		builder := &APIBuilder{}
		svc, err := ProvideBootstrapService(setting.NewCfg(), builder, orgtest.NewOrgServiceFake())
		require.NoError(t, err)

		checks := builder.GetReadyzChecks()
		require.Len(t, checks, 1)
		require.Equal(t, BootstrapServiceName, checks[0].Name())
		require.Error(t, checks[0].Check(nil))

		close(svc.done)
		require.NoError(t, checks[0].Check(nil))
	})
}
