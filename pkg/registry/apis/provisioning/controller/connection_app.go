package controller

import (
	"context"
	"fmt"
	"strconv"
	"sync/atomic"

	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-app-sdk/simple"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	usinformer "github.com/grafana/grafana/pkg/storage/unified/informer"
)

// RunConnectionApp runs the connection watcher and starts workers once the
// informer's initial LIST has reached the controller queue.
func RunConnectionApp(ctx context.Context, deps ConnectionControllerDeps, config simple.AppConfig, workers int, ready func()) error {
	getter, announcements := informer.NewConnectionBusGetter(deps.Client.ProvisioningV0alpha1(), deps.FreshnessMetrics)
	controller := buildConnectionController(getter, deps)
	defer controller.queue.ShutDown()

	var selected operator.Informer
	supplier := config.InformerConfig.InformerSupplier
	config.InformerConfig.InformerSupplier = func(kind resource.Kind, clients resource.ClientGenerator, opts operator.InformerOptions) (operator.Informer, error) {
		inf, err := supplier(kind, clients, opts)
		if err == nil {
			selected = inf
		}
		return inf, err
	}

	var initialListDone atomic.Bool
	info := provisioning.ConnectionResourceInfo
	config.Name = "provisioning-connection"
	config.UnmanagedKinds = []simple.AppUnmanagedKind{{
		Kind: resource.Kind{
			Schema: resource.NewSimpleSchema(info.GroupVersionKind().Group, info.GroupVersionKind().Version,
				resource.NewWrappedObject(&provisioning.Connection{}), &resource.UntypedList{},
				resource.WithKind(info.GroupVersionKind().Kind), resource.WithPlural(info.GroupVersionResource().Resource)),
			Codecs: map[resource.KindEncoding]resource.Codec{
				resource.KindEncodingJSON: resource.NewPassthroughJSONCodec(),
			},
		},
		Watcher: connectionBusWatcher(controller, announcements, &initialListDone),
		ReconcileOptions: simple.UnmanagedKindReconcileOptions{
			WatchNeeds: operator.WatchOptions{
				Live: &operator.WatchLiveOptions{
					Detail: operator.WatchDetailIdentity, Distribution: operator.WatchDistributionShared,
				},
				Resync: &operator.WatchResyncOptions{
					Detail: operator.WatchDetailIdentity, Interval: deps.ResyncInterval,
				},
			},
		},
	}}
	app, err := simple.NewApp(config)
	if err != nil {
		return fmt.Errorf("create connection controller app: %w", err)
	}
	app.AddRunnable(connectionAppWorkers{
		waitForSync: selected.WaitForSync,
		run: func(ctx context.Context) {
			initialListDone.Store(true)
			controller.Run(ctx, workers, ready, func() {})
		},
	})
	return app.Runner().Run(ctx)
}

func connectionBusWatcher(controller *ConnectionController, announcements usinformer.Announcements, initialListDone *atomic.Bool) *operator.SimpleWatcher {
	upsert := func(ctx context.Context, object resource.Object) error {
		trigger := usinformer.TriggerLive
		if operator.DeliveryFromContext(ctx) == operator.DeliveryRelist {
			trigger = usinformer.TriggerRelist
			if !initialListDone.Load() {
				trigger = usinformer.TriggerInitial
			}
		} else if rv, err := strconv.ParseInt(operator.AnnouncedVersionFromContext(ctx), 10, 64); err == nil {
			announcements.Announce(object.GetNamespace(), object.GetName(), rv)
		}
		controller.enqueue(object, trigger)
		return nil
	}
	return &operator.SimpleWatcher{
		AddFunc: upsert,
		UpdateFunc: func(ctx context.Context, _, object resource.Object) error {
			return upsert(ctx, object)
		},
		DeleteFunc: func(ctx context.Context, object resource.Object) error {
			rv, _ := strconv.ParseInt(operator.AnnouncedVersionFromContext(ctx), 10, 64)
			announcements.Forget(object.GetNamespace(), object.GetName(), rv)
			return nil
		},
	}
}

type connectionAppWorkers struct {
	waitForSync func(context.Context) error
	run         func(context.Context)
}

func (w connectionAppWorkers) Run(ctx context.Context) error {
	if err := w.waitForSync(ctx); err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		return fmt.Errorf("connection controller informer sync: %w", err)
	}
	w.run(ctx)
	return nil
}
