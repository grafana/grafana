package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	fakerest "k8s.io/client-go/rest/fake"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana-app-sdk/simple"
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
				config := simple.AppConfig{
					KubeConfig: rest.Config{
						Host:    "https://provisioning",
						APIPath: "/apis",
						Transport: fakerest.CreateHTTPClient(func(req *http.Request) (*http.Response, error) {
							assert.Equal(t, http.MethodGet, req.Method)
							assert.Equal(t, "/apis/provisioning.grafana.app/v0alpha1/historicjobs", req.URL.Path)
							assert.Equal(t, "500", req.URL.Query().Get("limit"))
							list, err := client.ProvisioningV0alpha1().HistoricJobs(metav1.NamespaceAll).List(req.Context(), metav1.ListOptions{})
							if err != nil {
								return nil, err
							}
							data, err := json.Marshal(list)
							if err != nil {
								return nil, err
							}
							return &http.Response{
								StatusCode: http.StatusOK,
								Header:     http.Header{"Content-Type": []string{"application/json"}},
								Body:       io.NopCloser(bytes.NewReader(data)),
							}, nil
						}).Transport,
					},
					InformerConfig: simple.AppInformerConfig{InformerSupplier: operator.NewSelectingInformerSupplier(nil,
						operator.NewPeriodicList(operator.PeriodicListOptions{}),
					)},
				}
				cleanup, err := ProvideHistoryJobCleanup(ctx, tc.natsEnabled, client, expiration, config)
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
