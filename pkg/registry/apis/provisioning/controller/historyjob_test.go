package controller

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana-app-sdk/app"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned/fake"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

func TestProvideHistoryJobCleanup_DeletesOnlyExpiredJobs(t *testing.T) {
	historicJob := func(name string, age time.Duration) *provisioning.HistoricJob {
		return &provisioning.HistoricJob{ObjectMeta: metav1.ObjectMeta{
			Namespace:         "ns",
			Name:              name,
			CreationTimestamp: metav1.NewTime(time.Now().Add(-age)),
		}}
	}

	for _, tc := range []struct {
		name        string
		natsEnabled bool
		sdkEnabled  bool
	}{
		{name: "NATS off uses apiserver informer", natsEnabled: false},
		{name: "NATS on uses Grafana periodic lister", natsEnabled: true},
		{name: "NATS off with flag uses simple.App", sdkEnabled: true},
		{name: "NATS on with flag uses simple.App", natsEnabled: true, sdkEnabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.sdkEnabled {
				featuremgmt.WithEnabledFlags(t, featuremgmt.FlagAppPlatformSdkNatsInformers)
			} else {
				featuremgmt.WithDisabledFlags(t, featuremgmt.FlagAppPlatformSdkNatsInformers)
			}
			synctest.Test(t, func(t *testing.T) {
				const expiration = time.Hour
				client := fake.NewClientset(
					historicJob("expired", 2*expiration),
					historicJob("fresh", expiration/2),
				)

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				cleanup, err := ProvideHistoryJobCleanup(ctx, tc.natsEnabled, client, expiration)
				require.NoError(t, err)
				if tc.sdkEnabled {
					require.IsType(t, &app.MultiRunner{}, cleanup)
				} else {
					require.IsType(t, historyJobDeltaRunner{}, cleanup)
				}

				done := make(chan error, 1)
				go func() { done <- cleanup.Run(ctx) }()

				synctest.Wait()

				jobs := client.ProvisioningV0alpha1().HistoricJobs("ns")
				_, err = jobs.Get(t.Context(), "expired", metav1.GetOptions{})
				assert.True(t, apierrors.IsNotFound(err), "expected expired job to be deleted, got %v", err)
				_, err = jobs.Get(t.Context(), "fresh", metav1.GetOptions{})
				assert.NoError(t, err, "expected fresh job to be kept")

				if tc.sdkEnabled {
					time.Sleep(2 * expiration)
					synctest.Wait()
					_, err = jobs.Get(t.Context(), "fresh", metav1.GetOptions{})
					assert.True(t, apierrors.IsNotFound(err), "expected job to be deleted on a later LIST, got %v", err)
				}
				cancel()
				require.NoError(t, <-done)
			})
		})
	}
}
