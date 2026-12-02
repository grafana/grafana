package informer

import (
	"context"
	"errors"
	"iter"
	"time"

	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-app-sdk/resourcebus"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/cache"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/storage/unified/resourcewatch/natsbus"
)

// DeltaSource is the subset of cache.SharedIndexInformer a controller registers against, whichever informer is
// behind it: an apiserver-backed SharedIndexInformer and the app-sdk's sources satisfy the same interface, so the
// wiring picks one without the controller knowing which.
type DeltaSource interface {
	AddEventHandler(handler cache.ResourceEventHandler) (cache.ResourceEventHandlerRegistration, error)
	Run(stopCh <-chan struct{})
}

// NewPeriodicDeltaSource returns a DeltaSource backed by the app-sdk's re-list-only informer: it lists the resource
// on a jittered cadence and delivers every listed object as an add, keeping no cache. It suits idempotent,
// cadence-driven work which re-evaluates every object on each pass — age-based cleanup, for instance.
//
// The controllers keep their own generated types: the objects list carries them through unchanged, and the handlers
// receive them back. Nothing here requires the resource's kind to implement resource.Object.
func NewPeriodicDeltaSource(info ResourceInfo, zero resource.WrappedObjectType, resync time.Duration, page operator.PageFunc) (DeltaSource, error) {
	kind, err := sdkKind(info, resource.NewWrappedObject(zero))
	if err != nil {
		return nil, err
	}

	// Identity rather than the listed body: it carries the metadata a cadence-driven handler reads — the creation
	// timestamp an age-based cleanup ages off — and unlike a conversion it works whatever the list returns.
	lister, err := operator.NewPagedIdentityLister(kind, page, 0)
	if err != nil {
		return nil, err
	}
	informer, err := operator.NewIdentityPeriodicInformer(kind, lister, operator.PeriodicInformerOptions{
		ResyncInterval: resync,
	})
	if err != nil {
		return nil, err
	}
	return operator.NewDeltaSource(informer), nil
}

// ResourceInfo is the pair of names a kind is addressed by: its GroupVersionKind, which the app-sdk's schema wants,
// and its GroupVersionResource, which names the subject the bus publishes on. Both are taken rather than derived
// because the app-sdk's simple schema pluralises a kind by appending "s", which several of these kinds are not.
type ResourceInfo interface {
	GroupVersionKind() schema.GroupVersionKind
	GroupVersionResource() schema.GroupVersionResource
}

// sdkKind builds the app-sdk kind an informer is parameterised on. A WrappedObject carries a generated type, whose
// own marshaling must not be re-wrapped.
func sdkKind(info ResourceInfo, zero resource.Object) (resource.Kind, error) {
	return resource.NewKind(resource.KindConfig{
		GroupVersionKind:     info.GroupVersionKind(),
		GroupVersionResource: info.GroupVersionResource(),
		Scope:                resource.NamespacedScope,
		Zero:                 zero,
		ZeroList:             &resource.UntypedList{},
		Codec:                resource.NewPassthroughJSONCodec(),
	})
}

// SDKKind builds the app-sdk kind for a resource, for the SDK APIs which are parameterised on one but read only
// its identity — the read-freshness recorder, for instance.
func SDKKind(info ResourceInfo) resource.Kind {
	kind, _ := sdkKind(info, &resource.UntypedObject{})
	return kind
}

// BusSourceOptions configures a bus-backed delta source beyond its list and resync.
type BusSourceOptions struct {
	// Namespace scopes both the subscription and the re-list; empty covers every namespace. The two must agree, or
	// the informer diffs a list against events it was never sent.
	Namespace string
	// Group is the name of the group across which the bus shares delivery, so each event reaches one replica of this
	// consumer rather than all of them. Empty delivers every event to every replica.
	Group string
	// Keys makes the periodic re-list ask storage for identities rather than object bodies. A nil lister, or a
	// server which does not serve the projection, leaves the full-object list.
	Keys operator.ResourceKeyLister
	// Announcements records what each live notification announced, for the read-freshness instrumentation. A nil
	// tracker disables it.
	Announcements *operator.AnnouncementTracker
	// Delivery are the collectors every informer shape in the process reports its deliveries, re-list requests and
	// projection on. Nil disables them.
	Delivery *operator.InformerDeliveryMetrics
}

// BusSource is a bus-backed DeltaSource which also exposes what the informer last reconciled with storage.
type BusSource interface {
	DeltaSource
	// Snapshot reports the objects of every namespace the informer last reconciled with storage. It lags by up to
	// one re-list and holds only what this replica was delivered, so it suits a staleness-tolerant count and
	// nothing a reconcile's correctness depends on.
	Snapshot() []resource.Identifier
}

// NewBusDeltaSource returns a DeltaSource backed by the app-sdk's bus informer: it takes live deltas from the
// change notifications unified storage publishes and re-lists on a jittered cadence to catch what the live stream
// did not deliver here.
//
// Live events carry identity only: the controllers treat a notification as a signal and re-fetch the object in their
// reconcile. zero is the type they expect back — it is wrapped on the way in and unwrapped on the way out, so the
// resource's kind does not implement resource.Object.
func NewBusDeltaSource(subscriber nats.Subscriber, zero resource.WrappedObjectType, info ResourceInfo,
	resync time.Duration, page operator.PageFunc, opts BusSourceOptions) (BusSource, error) {
	bus := natsbus.New(subscriber, log.New("provisioning.informer.bus"))
	if bus == nil {
		return nil, errors.New("nats is not enabled")
	}

	kind, err := sdkKind(info, resource.NewWrappedObject(zero))
	if err != nil {
		return nil, err
	}

	lister, err := busLister(kind, opts, page)
	if err != nil {
		return nil, err
	}

	// A delivery policy is only meaningful inside a group, and the bus rejects one without a name.
	group := resourcebus.Group{Name: opts.Group}
	if group.Name != "" {
		group.Delivery = resourcebus.GroupDeliveryRoundRobin
	}

	informer, err := operator.NewBusInformerWithRecovery(kind, bus, lister,
		operator.BusInformerOptions{
			Namespace: opts.Namespace,
			Group:     group,
		},
		operator.BusRecoveryOptions{
			ResyncInterval: resync,
			// The informer is the controller's only feed, so holding the initial list until the subscription opens
			// would stall its work while NATS is unavailable — at startup, before the embedded server has a client
			// URL, for instance. In degraded mode only the live-event latency is lost until the subscription opens.
			AllowDegradedStart: true,
		})
	if err != nil {
		return nil, err
	}

	if opts.Announcements != nil {
		// Registered first, and the informer dispatches to its watchers in order, so the announcement is in place
		// before a controller's handler has enqueued the key.
		if err := informer.AddEventHandler(opts.Announcements.Watcher()); err != nil {
			return nil, err
		}
	}

	delta := operator.NewDeltaSource(informer)
	// One extra handler, so each event is counted once however many handlers the controllers register.
	if _, err := delta.AddEventHandler(operator.NewDeliveryMeter(kind.GroupVersionKind(), opts.Delivery)); err != nil {
		return nil, err
	}
	return busSource{InformerDeltaSource: delta, bus: informer}, nil
}

// busSource adds the snapshot read, which the delta source does not expose: the informer behind it holds it.
type busSource struct {
	*operator.InformerDeltaSource
	bus *operator.BusInformerWithRecovery
}

var _ BusSource = busSource{}

func (s busSource) Snapshot() []resource.Identifier { return s.bus.Snapshot() }

// busLister builds the re-list: identities where the server serves them, full objects otherwise. Which one served a
// re-list is reported on the app-sdk's projection counter, alongside its other delivery metrics.
func busLister(kind resource.Kind, opts BusSourceOptions, page operator.PageFunc) (operator.ResourceLister, error) {
	recorder := opts.Delivery.RelistRecorder(kind)
	// The controllers key off identity and re-fetch in their reconcile, and a dynamic client's unstructured items
	// cannot be converted into the kind anyway.
	paged, err := operator.NewPagedIdentityLister(kind, countedPages(recorder, page), 0)
	if err != nil {
		return nil, err
	}
	objects := projectedLister{inner: paged, recorder: recorder}
	if opts.Keys == nil {
		return objects, nil
	}
	return operator.NewIdentityLister(kind, projectedKeys{inner: opts.Keys, recorder: recorder}, objects)
}

// countedPages counts each page the full-object list reads, which is what the app-sdk's recorder counts as a
// request.
func countedPages(recorder operator.RelistRecorder, page operator.PageFunc) operator.PageFunc {
	return func(ctx context.Context, opts metav1.ListOptions) (runtime.Object, error) {
		recorder.Request()
		return page(ctx, opts)
	}
}

// projectedLister records that a re-list was served from object bodies. It wraps the fallback, so only a re-list
// the keys projection did not serve is counted here.
type projectedLister struct {
	inner    operator.ResourceLister
	recorder operator.RelistRecorder
}

func (l projectedLister) List(ctx context.Context) ([]resource.Object, string, error) {
	objs, rv, err := l.inner.List(ctx)
	if err == nil {
		l.recorder.Projection(operator.ProjectionObjects)
	}
	return objs, rv, err
}

// projectedKeys records that a re-list was served from identities, and counts the request. The projection is
// recorded once the snapshot has been read to its end, since a server which cannot serve it reports that through
// the iterator.
type projectedKeys struct {
	inner    operator.ResourceKeyLister
	recorder operator.RelistRecorder
}

func (k projectedKeys) ListKeys(ctx context.Context) (string, iter.Seq2[operator.ResourceKey, error]) {
	k.recorder.Request()
	rv, keys := k.inner.ListKeys(ctx)
	if keys == nil {
		return rv, nil
	}
	return rv, func(yield func(operator.ResourceKey, error) bool) {
		failed := false
		for key, err := range keys {
			failed = failed || err != nil
			if !yield(key, err) {
				return
			}
		}
		if !failed {
			k.recorder.Projection(operator.ProjectionIdentities)
		}
	}
}
