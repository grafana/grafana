package controller

import (
	"context"
	"fmt"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-app-sdk/simple"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	appcontroller "github.com/grafana/grafana/apps/provisioning/pkg/controller"
	versioned "github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

// ProvideHistoryJobCleanup builds the age-based cleanup runner shared by the
// provisioning API server and the standalone jobs operator. Expiration is
// both the age threshold and the interval between sweeps.
//
// Pass the same ctx to Run. The fallback uses this context for DELETE requests,
// so cancelling it during shutdown also cancels any in-flight deletes.
func ProvideHistoryJobCleanup(ctx context.Context, natsEnabled bool, client versioned.Interface, expiration time.Duration) (app.Runnable, error) {
	cleaner := appcontroller.NewHistoryJobController(client.ProvisioningV0alpha1(), expiration)
	if openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagAppPlatformSdkNatsInformers, false, openfeature.TransactionContext(ctx)) {
		return newHistoryJobApp(client, cleaner.Watcher(), expiration)
	}

	source := informer.NewHistoricJobDeltaSource(natsEnabled, client, expiration)
	if _, err := source.AddEventHandler(cleaner.EventHandler(ctx)); err != nil {
		return nil, fmt.Errorf("add history job controller event handler: %w", err)
	}
	return historyJobDeltaRunner{source: source}, nil
}

func newHistoryJobApp(client versioned.Interface, watcher operator.ResourceWatcher, expiration time.Duration) (app.Runnable, error) {
	info := provisioning.HistoricJobResourceInfo
	gvk := info.GroupVersionKind()
	kind := resource.Kind{Schema: resource.NewSimpleSchema(
		gvk.Group, gvk.Version, &resource.UntypedObject{}, &resource.UntypedList{},
		resource.WithKind(gvk.Kind), resource.WithPlural(info.GroupVersionResource().Resource),
	)}
	cleanup, err := simple.NewApp(simple.AppConfig{
		Name: "provisioning-history-job-cleanup",
		UnmanagedKinds: []simple.AppUnmanagedKind{{
			Kind:    kind,
			Watcher: watcher,
			ReconcileOptions: simple.UnmanagedKindReconcileOptions{
				WatchNeeds: operator.WatchOptions{Resync: &operator.WatchResyncOptions{
					Detail:   operator.WatchDetailIdentity,
					Interval: expiration,
				}},
			},
		}},
		InformerConfig: simple.AppInformerConfig{
			InformerSupplier: func(kind resource.Kind, _ resource.ClientGenerator, opts operator.InformerOptions) (operator.Informer, error) {
				// Use the existing provisioning client and a regular LIST for creation timestamps.
				jobs := client.ProvisioningV0alpha1().HistoricJobs(metav1.NamespaceAll)
				lister, err := operator.NewPagedIdentityLister(kind, func(ctx context.Context, opts metav1.ListOptions) (runtime.Object, error) {
					return jobs.List(ctx, opts)
				}, opts.ResyncOptions().ListPageSize)
				if err != nil {
					return nil, err
				}
				return operator.NewIdentityPeriodicInformer(kind, lister, operator.PeriodicInformerOptions{
					ResyncInterval: opts.ResyncOptions().Interval,
					EventTimeout:   opts.EventTimeout,
					ErrorHandler:   opts.ErrorHandler,
				})
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create history job cleanup app: %w", err)
	}
	return cleanup.Runner(), nil
}

type historyJobDeltaRunner struct {
	source informer.DeltaSource
}

func (r historyJobDeltaRunner) Run(ctx context.Context) error {
	r.source.Run(ctx.Done())
	return nil
}
