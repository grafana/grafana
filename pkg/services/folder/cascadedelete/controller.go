package cascadedelete

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// DefaultWorkers is how many folders are reconciled concurrently.
const DefaultWorkers = 4

// ResyncPeriod is how often the event source re-delivers every folder. It is only a backstop for
// events the controller missed; progress is driven by requeues, not by it.
const ResyncPeriod = 10 * time.Minute

// DefaultRateLimiter backs off a folder whose pass failed or only found children the index still
// lists after they were deleted. Progress never goes through it, so a cascade that is making
// progress is never slowed down.
func DefaultRateLimiter() workqueue.TypedRateLimiter[string] {
	return workqueue.NewTypedItemExponentialFailureRateLimiter[string](5*time.Millisecond, 1000*time.Second)
}

// Controller drives Reconcile from folder events. A folder is requeued right after a pass that
// issued deletes, and a folder whose cascade is released wakes its parent, so a parent waiting on
// its subfolders does no work until one of them finishes. Workers block on the queue, and only
// errors are retried after a delay.
//
// Event sources deliver only a folder's namespace and name, so the handler enqueues every folder
// event and the worker reads the folder before reconciling it.
//
// Only the release of a subfolder's cascade wakes its parent. A subfolder held by another finalizer
// after that disappears later with no event naming its parent, so that parent is picked up again
// only by the event source's periodic resync.
//
// The folder initial list is not a source of work. When pending recovery is enabled,
// a separate startup and periodic scan supplies interrupted deletions.
type Controller struct {
	folders        FolderGetter
	reconciler     *Reconciler
	queue          workqueue.TypedRateLimitingInterface[string]
	pending        PendingStore
	pendingMetrics *pendingMetrics
	// actAsRequester deletes a folder's contents as the user who asked for the delete, when it records one.
	actAsRequester bool
	// pendingDown is set while the last recovery scan failed.
	// captureResumeAt (unix nanos) is the end of a capture backoff.
	pendingDown     atomic.Bool
	captureResumeAt atomic.Int64

	mu sync.Mutex
	// seen lets a resync that repeats a folder's last version be dropped without reading it.
	seen map[string]string
	// waiting is the terminating folders a resync must retry: nothing names them when a subfolder goes.
	waiting map[string]struct{}
	// woken is the folders a wake left to their pending retry. If that retry's pass ends without
	// scheduling another, the folder is queued again: it may have read the folder before the change.
	woken map[string]struct{}
}

// WithSubfolderWake reconciles a subfolder as soon as a pass leaves it terminating, instead of
// waiting for the event source to report it. It sets the reconciler's OnSubfolderTerminating.
func WithSubfolderWake() ControllerOption {
	return func(c *Controller) {
		c.reconciler.OnSubfolderTerminating = func(namespace, name string) {
			c.queue.Add(namespace + "/" + name)
		}
	}
}

// Wake reconciles a folder now instead of when the event source reports it. A folder with a retry
// pending is left to that retry, so repeated wakes cannot cut a failing folder's backoff short.
func (c *Controller) Wake(namespace, name string) {
	key := namespace + "/" + name
	// Held across the check so a pass cannot forget the folder between it and recording the wake.
	c.mu.Lock()
	if c.queue.NumRequeues(key) > 0 {
		c.woken[key] = struct{}{}
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	c.queue.Add(key)
}

// NewController builds a controller. A nil limiter uses DefaultRateLimiter. The queue starts its
// own goroutine at once, so a controller must be Run, and Run only once: it shuts the queue down
// when its context ends.
func NewController(folders FolderGetter, r *Reconciler, limiter workqueue.TypedRateLimiter[string], opts ...ControllerOption) *Controller {
	if limiter == nil {
		limiter = DefaultRateLimiter()
	}
	c := &Controller{
		folders:    folders,
		reconciler: r,
		seen:       map[string]string{},
		waiting:    map[string]struct{}{},
		woken:      map[string]struct{}{},
		queue: workqueue.NewTypedRateLimitingQueueWithConfig(limiter, workqueue.TypedRateLimitingQueueConfig[string]{
			Name: "folder_cascade_delete",
		}),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// NewDefaultController assembles the controller every entry point runs, so they cannot drift. It
// deletes subfolders, dashboards and, where enabled, global variables, then runs the supplied
// handlers in order.
func NewDefaultController(dyn dynamic.Interface, searcher resourcepb.ResourceIndexClient, extra ...KindHandler) *Controller {
	return NewDefaultControllerWithOptions(dyn, searcher, nil, extra...)
}

func NewDefaultControllerWithOptions(dyn dynamic.Interface, searcher resourcepb.ResourceIndexClient, opts []ControllerOption, extra ...KindHandler) *Controller {
	clients := NewDynamicClients(dyn)
	children := NewSearchChildLister(searcher)
	handlers := make([]KindHandler, 0, 3+len(extra))
	handlers = append(handlers,
		KindHandler{Kind: ChildFolder, Lister: children, Deleter: clients},
		KindHandler{Kind: ChildDashboard, Lister: children, Deleter: clients},
		NewVariableHandler(children, clients, GlobalVariablesEnabled),
	)
	r := &Reconciler{Handlers: append(handlers, extra...), Folders: clients}
	return NewController(clients, r, nil, opts...)
}

// Handler enqueues the folder behind each event, except a resync repeating a folder's last version
// when it is not waiting. An event without a resource version is always enqueued.
//
// The initial list is only recorded, so starting costs no read per folder. That list names folders
// but not which are terminating, so a cascade interrupted by a restart is not resumed until the
// folder changes again, and resyncs drop it because its version is unchanged.
//
// Pending recovery supplies this work without reading unrelated folders.
func (c *Controller) Handler() cache.ResourceEventHandler {
	return handler{c}
}

type handler struct{ c *Controller }

func (h handler) OnAdd(obj any, isInInitialList bool) {
	if isInInitialList {
		h.c.record(obj)
		return
	}
	h.c.enqueue(obj, false)
}

// OnUpdate ignores the old object: the NATS informer passes the same one for live changes and
// resyncs, so only the controller's own record can tell them apart.
func (h handler) OnUpdate(_, obj any) { h.c.enqueue(obj, false) }

func (h handler) OnDelete(obj any) { h.c.enqueue(obj, true) }

// record remembers a folder's version without enqueueing it.
func (c *Controller) record(obj any) {
	key, ok := eventKey(obj)
	if !ok {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.remember(key, resourceVersion(obj))
}

// remember stores the folder's version and returns the one it replaced. A folder with no version is
// forgotten, so a stale one cannot match a later event. The caller holds c.mu.
func (c *Controller) remember(key, rv string) (prev string, known bool) {
	prev, known = c.seen[key]
	if rv == "" {
		delete(c.seen, key)
	} else {
		c.seen[key] = rv
	}
	return prev, known
}

func eventKey(obj any) (string, bool) {
	key, err := cache.DeletionHandlingMetaNamespaceKeyFunc(obj)
	if err != nil {
		logging.DefaultLogger.Warn("Folder cascade delete: cannot key event object", "error", err)
		return "", false
	}
	return key, true
}

func resourceVersion(obj any) string {
	if tombstone, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = tombstone.Obj
	}
	if acc, err := meta.Accessor(obj); err == nil {
		return acc.GetResourceVersion()
	}
	return ""
}

func (c *Controller) enqueue(obj any, deleted bool) {
	key, ok := eventKey(obj)
	if !ok {
		return
	}
	if c.trackEvent(key, obj, deleted) {
		return
	}
	c.queue.Add(key)
}

// trackEvent records the event and reports whether it only repeats the folder's last version.
func (c *Controller) trackEvent(key string, obj any, deleted bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if deleted {
		delete(c.seen, key)
		delete(c.waiting, key)
		return false
	}
	rv := resourceVersion(obj)
	prev, known := c.remember(key, rv)
	if rv == "" {
		return false
	}
	_, waiting := c.waiting[key]
	return known && prev == rv && !waiting
}

func (c *Controller) setWaiting(key string, waiting bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if waiting {
		c.waiting[key] = struct{}{}
		return
	}
	delete(c.waiting, key)
}

// ShutDown stops the queue. Run does it when its context ends; a caller that fails before reaching
// Run needs it so the queue's goroutines do not outlive the controller.
func (c *Controller) ShutDown() {
	c.queue.ShutDown()
}

// Run processes the queue with the given number of workers until ctx is done.
func (c *Controller) Run(ctx context.Context, workers int) {
	var wg sync.WaitGroup
	if c.pending != nil {
		wg.Go(func() { c.runPendingScan(ctx) })
	}
	for range max(workers, 1) {
		wg.Go(func() {
			defer utilruntime.HandleCrash()
			for c.processNext(ctx) {
			}
		})
	}
	<-ctx.Done()
	c.ShutDown()
	wg.Wait()
}

func (c *Controller) processNext(ctx context.Context) bool {
	key, shutdown := c.queue.Get()
	if shutdown {
		return false
	}
	defer c.queue.Done(key)
	// ShutDown still hands out the keys left in the queue; with the context gone they could only fail.
	if ctx.Err() != nil {
		return false
	}

	logger := logging.FromContext(ctx).With("key", key)
	if strings.HasPrefix(key, pendingQueuePrefix) {
		if err := c.reconcilePending(ctx, key); err != nil {
			logger.Warn("Folder pending deletion reconciliation failed", "error", err)
			c.queue.AddRateLimited(key)
		} else {
			c.queue.Forget(key)
		}
		return true
	}
	namespace, name, err := cache.SplitMetaNamespaceKey(key)
	if err != nil {
		logger.Warn("Folder cascade delete: invalid key", "error", err)
		c.queue.Forget(key)
		return true
	}

	// ParseNamespace never fails: a namespace it does not recognize comes back with no org.
	ns, _ := authlib.ParseNamespace(namespace)
	if ns.OrgID < 1 {
		// Forgotten for good, so the folder stays terminating: an error, with the folder named, so it can be found.
		logger.Error("Folder cascade delete: skipping folder, its namespace has no org to run as", "namespace", namespace, "folder", name)
		c.queue.Forget(key)
		return true
	}
	// Search is scoped to the requester, and the remote storage client refuses a call with no identity
	// at all, so a folder is reconciled as the service for its own namespace.
	ctx = identity.WithServiceIdentityContext(ctx, ns.OrgID)

	f, err := c.folders.Get(ctx, namespace, name)
	if apierrors.IsNotFound(err) {
		c.setWaiting(key, false)
		c.forget(key)
		return true
	}
	if err != nil {
		logger.Warn("Folder cascade delete: get folder", "error", err)
		c.retry(key)
		return true
	}

	if err := c.capturePending(ctx, f); err != nil {
		logger.Warn("Folder pending deletion timestamp capture failed", "error", err)
	}
	c.setWaiting(key, cascadePending(f))
	if c.actAsRequester {
		if subject, ok := RequesterFrom(f); ok {
			ctx = WithRequesterSubject(ctx, subject)
		}
	}
	res, err := c.reconciler.Reconcile(ctx, f)
	switch {
	case errors.Is(err, ErrChildrenStillListed):
		logger.Debug("Folder cascade delete: waiting for search to drop deleted children")
		c.retry(key)
	case err != nil:
		logger.Warn("Folder cascade delete pass failed", "error", err)
		c.retry(key)
	case res.Requeue:
		c.forget(key)
		c.queue.Add(key)
	case res.Released:
		c.setWaiting(key, false)
		c.forget(key)
		if parent := f.Annotations[utils.AnnoKeyFolder]; parent != "" {
			c.queue.Add(namespace + "/" + parent)
		}
	default:
		c.forget(key)
	}
	return true
}

// forget ends a folder's retries, and queues it again if a wake was left to them.
func (c *Controller) forget(key string) {
	c.mu.Lock()
	c.queue.Forget(key)
	_, woken := c.woken[key]
	delete(c.woken, key)
	c.mu.Unlock()
	if woken {
		c.queue.Add(key)
	}
}

// retry schedules a folder's next attempt, which also serves any wake left to it.
func (c *Controller) retry(key string) {
	c.mu.Lock()
	delete(c.woken, key)
	c.mu.Unlock()
	c.queue.AddRateLimited(key)
}
