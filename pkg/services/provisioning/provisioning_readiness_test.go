package provisioning

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana/pkg/infra/serverlock"
	dashboardstore "github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	prov_alerting "github.com/grafana/grafana/pkg/services/provisioning/alerting"
	"github.com/grafana/grafana/pkg/services/provisioning/dashboards"
	"github.com/grafana/grafana/pkg/services/provisioning/datasources"
	"github.com/grafana/grafana/pkg/services/provisioning/utils"
	"github.com/grafana/grafana/pkg/setting"
)

func TestDashboardProvisioningWaitForReady(t *testing.T) {
	for _, waitForReady := range []bool{false, true} {
		t.Run(fmt.Sprintf("wait_for_ready=%t", waitForReady), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ps, provisioner, startupCalls := setupReadinessProvisioning(t)
				ps.Cfg.ClassicProvisioningDashboardsWaitForReady = waitForReady
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				require.NoError(t, ps.StartAsync(ctx))
				synctest.Wait()

				require.Equal(t, services.Running, ps.State(), "HTTP startup must not wait for dashboard sync")
				require.Equal(t, []string{"datasources", "plugins", "alerting", "migration"}, *startupCalls)
				if waitForReady {
					require.Zero(t, provisioner.cleanupCalls)
					require.Empty(t, provisioner.Calls.Provision)
					require.Empty(t, provisioner.Calls.PollChanges)
				} else {
					require.Equal(t, 1, provisioner.cleanupCalls)
					require.Len(t, provisioner.Calls.Provision, 1)
					require.Len(t, provisioner.Calls.PollChanges, 1)
				}

				ps.serverReady.SetReady()
				synctest.Wait()
				require.Equal(t, 1, provisioner.cleanupCalls)
				require.Len(t, provisioner.Calls.Provision, 1)
				require.Len(t, provisioner.Calls.PollChanges, 1)

				cancel()
				require.NoError(t, ps.AwaitTerminated(context.Background()))
				require.ErrorIs(t, provisioner.Calls.PollChanges[0].(context.Context).Err(), context.Canceled)
			})
		})
	}
}

func TestDashboardProvisioningCancelBeforeReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ps, provisioner, _ := setupReadinessProvisioning(t)
		ctx, cancel := context.WithCancel(t.Context())
		require.NoError(t, ps.StartAsync(ctx))
		synctest.Wait()
		cancel()
		require.NoError(t, ps.AwaitTerminated(context.Background()))
		ps.serverReady.SetReady()
		synctest.Wait()
		require.Zero(t, provisioner.cleanupCalls)
		require.Empty(t, provisioner.Calls.Provision)
		require.Empty(t, provisioner.Calls.PollChanges)
	})
}

func TestDashboardProvisioningReloadWaitsForReady(t *testing.T) {
	for _, cancelBeforeReady := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel_before_ready=%t", cancelBeforeReady), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ps, provisioner, _ := setupReadinessProvisioning(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				result := make(chan error, 1)
				go func() { result <- ps.ProvisionDashboards(ctx) }()
				synctest.Wait()
				require.Zero(t, provisioner.cleanupCalls)
				require.Empty(t, provisioner.Calls.Provision)

				if cancelBeforeReady {
					cancel()
					require.ErrorIs(t, <-result, context.Canceled)
					require.Zero(t, provisioner.cleanupCalls)
					require.Empty(t, provisioner.Calls.Provision)
				} else {
					ps.serverReady.SetReady()
					require.NoError(t, <-result)
					require.Equal(t, 1, provisioner.cleanupCalls)
					require.Len(t, provisioner.Calls.Provision, 1)
				}
			})
		})
	}
}

func TestDashboardProvisioningCancelDeferredImport(t *testing.T) {
	for _, retry := range []bool{false, true} {
		t.Run(fmt.Sprintf("retry=%t", retry), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ps, provisioner, _ := setupReadinessProvisioning(t)
				ps.dashboardProvisionRetryBackoff = time.Hour
				attempted := make(chan struct{})
				provisioner.ProvisionFunc = func(ctx context.Context) error {
					close(attempted)
					if retry {
						return fmt.Errorf("%w: %w", dashboards.ErrGetOrCreateFolder, apierrors.NewServiceUnavailable("folder API unavailable"))
					}
					<-ctx.Done()
					return ctx.Err()
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				require.NoError(t, ps.StartAsync(ctx))
				ps.serverReady.SetReady()
				<-attempted
				synctest.Wait()
				cancel()
				require.NoError(t, ps.AwaitTerminated(context.Background()))
				require.Len(t, provisioner.Calls.Provision, 1)
				require.Empty(t, provisioner.Calls.PollChanges)
			})
		})
	}
}

func TestDashboardProvisioningErrorsAfterReady(t *testing.T) {
	fatalErr := errors.New("invalid dashboard")
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "folder outage", err: fmt.Errorf("%w: %w", dashboards.ErrGetOrCreateFolder, apierrors.NewServiceUnavailable("folder API unavailable"))},
		{name: "fatal error", err: fatalErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ps, provisioner, _ := setupReadinessProvisioning(t)
				ps.dashboardProvisionRetries = 1
				provisioner.ProvisionFunc = func(context.Context) error { return tc.err }
				polled := make(chan struct{})
				provisioner.PollChangesFunc = func(context.Context) { close(polled) }
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				require.NoError(t, ps.StartAsync(ctx))
				synctest.Wait()
				require.Empty(t, provisioner.Calls.Provision)
				ps.serverReady.SetReady()

				if errors.Is(tc.err, dashboards.ErrGetOrCreateFolder) {
					<-polled
					require.Len(t, provisioner.Calls.Provision, 2, "retain retries after readiness")
					cancel()
					require.NoError(t, ps.AwaitTerminated(context.Background()))
				} else {
					require.Error(t, ps.AwaitTerminated(context.Background()))
					require.ErrorIs(t, ps.FailureCase(), fatalErr)
					require.Empty(t, provisioner.Calls.PollChanges)
				}
			})
		})
	}
}

func TestDashboardProvisioningReloadDuringStartup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ps, provisioner, _ := setupReadinessProvisioning(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		require.NoError(t, ps.StartAsync(ctx))
		reloaded := make(chan error, 1)
		go func() { reloaded <- ps.ProvisionDashboards(ctx) }()
		synctest.Wait()
		require.Zero(t, provisioner.cleanupCalls)
		require.Empty(t, provisioner.Calls.Provision)
		require.Empty(t, provisioner.Calls.PollChanges)

		ps.serverReady.SetReady()
		require.NoError(t, <-reloaded)
		synctest.Wait()
		require.Len(t, provisioner.Calls.Provision, 2)
		require.NotEmpty(t, provisioner.Calls.PollChanges)

		go func() { reloaded <- ps.ProvisionDashboards(ctx) }()
		cancel()
		err := <-reloaded
		require.True(t, err == nil || errors.Is(err, context.Canceled))
		require.NoError(t, ps.AwaitTerminated(context.Background()))
		for _, pollingCtx := range provisioner.Calls.PollChanges {
			require.ErrorIs(t, pollingCtx.(context.Context).Err(), context.Canceled)
		}
	})
}

type readinessProvisioner struct {
	*dashboards.ProvisionerMock
	cleanupCalls int
}

func (p *readinessProvisioner) CleanUpOrphanedDashboards(context.Context) {
	p.cleanupCalls++
}

func setupReadinessProvisioning(t *testing.T) (*ProvisioningServiceImpl, *readinessProvisioner, *[]string) {
	t.Helper()
	provisioner := &readinessProvisioner{ProvisionerMock: dashboards.NewDashboardProvisionerMock()}
	var startupCalls []string
	ps, err := newProvisioningServiceImpl(
		func(context.Context, string, dashboardstore.DashboardProvisioningService, *setting.Cfg, org.Service, utils.DashboardStore, folder.Service, *serverlock.ServerLockService) (dashboards.DashboardProvisioner, error) {
			return provisioner, nil
		},
		func(context.Context, string, datasources.BaseDataSourceService, datasources.CorrelationsStore, org.Service) error {
			startupCalls = append(startupCalls, "datasources")
			return nil
		},
		func(context.Context, string, pluginstore.Store, pluginsettings.Service, org.Service) error {
			startupCalls = append(startupCalls, "plugins")
			return nil
		},
		func(context.Context) error {
			startupCalls = append(startupCalls, "migration")
			return nil
		},
	)
	require.NoError(t, err)
	ps.Cfg.ClassicProvisioningDashboardsWaitForReady = true
	ps.provisionAlerting = func(context.Context, prov_alerting.ProvisionerConfig) error {
		startupCalls = append(startupCalls, "alerting")
		return nil
	}
	provisioner.ProvisionFunc = func(context.Context) error {
		// Dashboard storage reads this metadata while importing dashboards.
		ps.GetDashboardProvisionerResolvedPath("test")
		ps.GetAllowUIUpdatesFromConfig("test")
		return nil
	}
	provisioner.PollChangesFunc = func(context.Context) {
		assert.NotEmpty(t, provisioner.Calls.Provision, "initial import must precede polling")
	}
	return ps, provisioner, &startupCalls
}
