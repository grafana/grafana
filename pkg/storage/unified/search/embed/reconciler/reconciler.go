// Package reconciler keeps the vector index in sync by sweeping writes since
// a durable checkpoint. Written keys only seed the initial checkpoint;
// payloads are read and processed one at a time from storage. Recovery of
// out-of-order writes relies on KV notifier settling and listing lookback;
// arbitrarily late writes below that window require a durable backend watermark.
package reconciler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/grafana/dskit/backoff"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/metrics/metricutil"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed/embedder"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed/foldertitle"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector"
)

var tracer = otel.Tracer("github.com/grafana/grafana/pkg/storage/unified/search/embed/reconciler")

// Backfiller drains historical resources into the vector index. The
// reconciler ensures a job exists per builder, then runs it once.
type Backfiller interface {
	Run(ctx context.Context) error
}

const DefaultInterval = time.Minute

// maxEventAttempts caps retries so a permanently broken dashboard
// can't wedge cursor advancement forever. This includes provider errors:
// providers can misclassify an invalid request as temporarily unavailable.
const maxEventAttempts = 5

// seedLookback puts the first checkpoint below the earliest observed write, so
// the sweep still lists older writes whose keys arrive later, as the KV notifier
// settles events for 3s.
const seedLookback = 3 * time.Second

// seedWatchRetryDelay is how long the seed watch waits before opening again
// after it failed or its stream ended.
const seedWatchRetryDelay = 5 * time.Second

// defaultLockRetryInterval is how long Run waits between attempts to
// acquire the reconciler advisory lock when another replica holds it.
// The loser is idle anyway, so longer intervals reduce churn against
// postgres without delaying real work.
const defaultLockRetryInterval = 10 * time.Second

// reconcileEvent flattens (group, resource, namespace, name) instead of
// holding a *resourcepb.ResourceKey. It carries one listed resource through
// extraction, embedding, and persistence; no payload survives the iteration.
type reconcileEvent struct {
	action    resourcepb.WatchEvent_Type
	group     string
	resource  string
	namespace string
	name      string
	value     []byte
	rv        int64
	attempts  int
}

func retryKey(group, resource, namespace, name string) string {
	return group + "/" + resource + "/" + namespace + "/" + name
}

type Options struct {
	Storage       resource.StorageBackend
	VectorBackend vector.VectorBackend
	BatchEmbedder *embedder.BatchEmbedder
	Builders      []embed.Builder
	// BuilderProvider takes precedence over Builders and is read only at runtime,
	// after the initial manifests have loaded.
	BuilderProvider   embed.BuilderProvider
	Backfiller        Backfiller
	Interval          time.Duration
	LockRetryInterval time.Duration
	// EmbeddingCountInterval paces the stored-embedding gauge. Each sample
	// is a full aggregate scan of the embeddings table, so it belongs far
	// above Interval. Zero disables the sampling entirely.
	EmbeddingCountInterval time.Duration
	// Metrics are always recorded. Nil means unregistered metrics, for
	// callers without a registry.
	Metrics *resource.VectorMetrics
}

// Reconciler keeps the vector index in sync with ongoing writes. The
// advisory lock is held for the pod's lifetime (acquired in Run), so
// only one replica sweeps at a time. Connection-bound pg
// session locks release naturally if the pod crashes.
type Reconciler struct {
	storage                resource.StorageBackend
	vectorBackend          vector.VectorBackend
	batchEmbedder          *embedder.BatchEmbedder
	builders               embed.BuilderSnapshot
	builderProvider        embed.BuilderProvider
	backfiller             Backfiller
	interval               time.Duration
	lockRetryInterval      time.Duration
	embeddingCountInterval time.Duration
	log                    log.Logger
	metrics                *resource.VectorMetrics

	// folderTitleResolver is uncached: event rate is low and fresh titles beat cache staleness.
	folderTitleResolver *foldertitle.Resolver

	// Writes and cluster backfill watermarks seed the initial checkpoint.
	seedMu sync.Mutex
	seedRV int64
	seeded bool
	// stopSeedWatch ends the seed watch once the checkpoint is persisted. Only
	// touched from Run's goroutine.
	stopSeedWatch context.CancelFunc

	// Only ever touched from the sweep, which runs on Run's goroutine.
	lastSweepSinceRv  int64
	lastSweepAt       time.Time
	lastSweepBuilders embed.BuilderSnapshot
	embedRetryAt      time.Time
	embedBackoff      *backoff.Backoff

	// Only failures retain bookkeeping; their payloads are re-read by the sweep.
	retries map[string]retryState

	ensuredCollections map[schema.GroupResource]vector.Collection
}

// New constructs the embedding reconciler. The shared checkpoint starts at
// the earliest observed write or initial cluster backfill watermark.
func New(opts Options) (*Reconciler, error) {
	builders := make(map[schema.GroupResource]struct{}, len(opts.Builders))
	if len(opts.Builders) == 0 && opts.BuilderProvider == nil {
		return nil, fmt.Errorf("reconciler: no builders")
	}
	for _, b := range opts.Builders {
		k := schema.GroupResource{Group: b.Group(), Resource: b.Resource()}
		if _, dup := builders[k]; dup {
			return nil, fmt.Errorf("reconciler: duplicate builder for %s", k)
		}
		builders[k] = struct{}{}
	}
	if opts.Interval <= 0 {
		opts.Interval = DefaultInterval
	}
	if opts.LockRetryInterval <= 0 {
		opts.LockRetryInterval = defaultLockRetryInterval
	}
	// Recording sites should not have to check for nil.
	if opts.Metrics == nil {
		opts.Metrics = resource.ProvideVectorMetrics(nil)
	}
	return &Reconciler{
		storage:                opts.Storage,
		vectorBackend:          opts.VectorBackend,
		batchEmbedder:          opts.BatchEmbedder,
		builders:               embed.NewBuilderSnapshot(opts.Builders),
		builderProvider:        opts.BuilderProvider,
		backfiller:             opts.Backfiller,
		interval:               opts.Interval,
		lockRetryInterval:      opts.LockRetryInterval,
		embeddingCountInterval: opts.EmbeddingCountInterval,
		log:                    log.New("embeddings_reconciler"),
		metrics:                opts.Metrics,
		retries:                make(map[string]retryState),
		ensuredCollections:     make(map[schema.GroupResource]vector.Collection),
		folderTitleResolver:    foldertitle.NewResolver(opts.Storage),
	}, nil
}

func (s *Reconciler) builderSnapshot() embed.BuilderSnapshot {
	if s.builderProvider != nil {
		return s.builderProvider.Snapshot()
	}
	return s.builders
}

// observeWrite tracks the earliest enrolled write for the initial checkpoint.
func (s *Reconciler) observeWrite(ev *resource.WrittenEvent) {
	if ev == nil || ev.Key == nil {
		return
	}
	if s.builderProvider != nil && !s.builderProvider.Has(ev.Key.Group, ev.Key.Resource) {
		return
	}
	builder, ok := s.builderSnapshot().Get(ev.Key.Group, ev.Key.Resource)
	if !ok || embed.IsClusterScoped(builder) != (ev.Key.Namespace == "") {
		return
	}
	s.observeSeedRV(ev.ResourceVersion)
}

func (s *Reconciler) observeSeedRV(rv int64) {
	rv = resource.ToSnowflakeRV(rv)
	if rv <= 0 {
		return
	}
	s.seedMu.Lock()
	defer s.seedMu.Unlock()
	if !s.seeded && (s.seedRV == 0 || rv < s.seedRV) {
		s.seedRV = rv
	}
}

func (s *Reconciler) Run(ctx context.Context) error {
	builders := s.builderSnapshot().Builders()
	resources := make([]string, 0, len(builders))
	for _, b := range builders {
		resources = append(resources, b.Group()+"/"+b.Resource())
	}
	s.log.Info("reconciler: starting",
		"model", s.batchEmbedder.Model(),
		"resources", resources,
		"interval", s.interval)

	release, err := s.acquireLockBlocking(ctx)
	if err != nil {
		return err
	}
	defer release()
	s.log.Info("reconciler: lock acquired; entering active state")

	// The backfiller drains jobs in the background on its own advisory lock.
	if s.backfiller != nil {
		backfillDone := make(chan struct{})
		defer func() { <-backfillDone }()
		go func() {
			defer close(backfillDone)
			if err := s.backfiller.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
				s.log.Error("reconciler: backfiller stopped", "err", err)
			}
		}()
	}

	// Gauge sampling runs only on the lock holder so the aggregate scan
	// happens once per cluster rather than once per replica.
	if s.embeddingCountInterval > 0 {
		go s.runEmbeddingCounts(ctx)
	}

	// Writes only seed the first checkpoint, so a fleet that already has one
	// needs no watch.
	if rv, err := s.vectorBackend.GetLatestRV(ctx); err != nil || rv == 0 {
		watchCtx, stop := context.WithCancel(ctx)
		s.stopSeedWatch = stop
		watchDone := make(chan struct{})
		defer func() {
			stop()
			<-watchDone
		}()
		go func() {
			defer close(watchDone)
			s.runSeedWatch(watchCtx)
		}()
	}

	t := time.NewTicker(s.interval)
	defer t.Stop()

	// First cycle runs immediately, so a freshly-started replica catches
	// up on whatever it missed while it was down without waiting an
	// interval.
	s.sweep(ctx)
	for {
		select {
		case <-ctx.Done():
			s.log.Info("reconciler: stopping", "reason", ctx.Err())
			return ctx.Err()
		case <-t.C:
			s.sweep(ctx)
		}
	}
}

// acquireLockBlocking retries TryAcquireReconcilerLock at lockRetryInterval
// until the lock is held or ctx is cancelled. The returned release is
// called from Run's defer so the lock survives for the pod's lifetime.
func (s *Reconciler) acquireLockBlocking(ctx context.Context) (func(), error) {
	for {
		release, acquired, err := s.vectorBackend.TryAcquireReconcilerLock(ctx)
		if err != nil {
			s.log.Warn("reconciler: acquire lock", "err", err)
		} else if acquired {
			return release, nil
		} else {
			s.log.Debug("reconciler: lock held elsewhere; will retry", "interval", s.lockRetryInterval)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(s.lockRetryInterval):
		}
	}
}

func (s *Reconciler) runEmbeddingCounts(ctx context.Context) {
	t := time.NewTicker(s.embeddingCountInterval)
	defer t.Stop()
	for {
		s.recordEmbeddingCounts(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// recordEmbeddingCounts refreshes the stored-embedding gauge. Reset drops
// label pairs that no longer exist — e.g. the superseded model after a
// rollout — instead of pinning them at their last observed value.
func (s *Reconciler) recordEmbeddingCounts(ctx context.Context) {
	counts, err := s.vectorBackend.CountStoredEmbeddings(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("reconciler: count stored embeddings", "err", err)
		}
		return
	}
	s.metrics.EmbeddingsStored.Reset()
	for _, c := range counts {
		s.metrics.EmbeddingsStored.WithLabelValues(c.Resource, c.Model, c.APIGroup, c.APIResource).Set(float64(c.Count))
	}
}

// runSeedWatch observes writes until ctx is cancelled, opening the watch again
// after it fails or its stream ends.
func (s *Reconciler) runSeedWatch(ctx context.Context) {
	for ctx.Err() == nil {
		s.watchSeedWrites(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(seedWatchRetryDelay):
		}
	}
}

func (s *Reconciler) watchSeedWrites(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	types := s.seedTypes()
	// A lost write is not missed: it is older than the seed, so the backfill
	// job created at its resource's first listed write covers it.
	events, err := s.storage.WatchWrittenKeys(ctx, types, func(string) {})
	if errors.Is(err, resource.ErrWrittenKeysUnsupported) {
		s.log.Info("reconciler: seeding from the watch stream, which is slower than watching written keys", "reason", err)
		events, err = s.storage.WatchWriteEvents(ctx)
	}
	if err != nil {
		s.log.Warn("reconciler: watch writes to seed the checkpoint", "err", err)
		return
	}
	s.log.Info("reconciler: watching writes to seed the checkpoint", "resources", types)
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			s.observeWrite(ev)
		}
	}
}

// seedTypes covers every type that may be enrolled, not just the enrolled
// ones: a write to a type enrolled while the watch is open must still seed, and
// reopening the watch would not replay it. observeWrite checks enrollment.
func (s *Reconciler) seedTypes() []schema.GroupResource {
	if s.builderProvider != nil {
		return s.builderProvider.Allowed()
	}
	builders := s.builders.Builders()
	types := make([]schema.GroupResource, 0, len(builders))
	for _, b := range builders {
		types = append(types, schema.GroupResource{Group: b.Group(), Resource: b.Resource()})
	}
	return types
}

// ensureResourceInitialized provisions a resource's partition leaf + backfill
// job. stoppingRV bounds the backfill of pre-existing rows for that resource.
func (s *Reconciler) ensureResourceInitialized(ctx context.Context, b embed.Builder, stoppingRV int64) (string, error) {
	gr := schema.GroupResource{Group: b.Group(), Resource: b.Resource()}
	scope := vector.ScopeTenant
	if embed.IsClusterScoped(b) {
		scope = vector.ScopeCluster
	}
	if collection := s.ensuredCollections[gr]; collection.Scope == scope {
		return collection.PartitionKey, nil
	}

	collection, err := s.vectorBackend.EnsureCollectionWithScope(ctx, gr.Group, gr.Resource, false, scope)
	if err != nil {
		return "", fmt.Errorf("ensure collection for %q: %w", gr, err)
	}

	if err := s.vectorBackend.CreateBackfillJob(ctx, s.batchEmbedder.Model(), collection.PartitionKey, stoppingRV, b.Version()); err != nil {
		return "", fmt.Errorf("create backfill job for %q: %w", gr, err)
	}
	s.ensuredCollections[gr] = collection
	return collection.PartitionKey, nil
}

// Sample the initial backfill bounds before seeding the shared checkpoint.
// No job may persist with one of these bounds until the checkpoint is durable.
func (s *Reconciler) clusterBackfillWatermarks(ctx context.Context, builders []embed.Builder) map[schema.GroupResource]int64 {
	watermarks := make(map[schema.GroupResource]int64)
	for _, builder := range builders {
		if !embed.IsClusterScoped(builder) {
			continue
		}
		gr := schema.GroupResource{Group: builder.Group(), Resource: builder.Resource()}
		if s.ensuredCollections[gr].Scope == vector.ScopeCluster {
			continue
		}
		rv, err := resource.FetchLatestRV(ctx, s.storage, gr.Group, gr.Resource)
		if err != nil || rv <= 0 {
			s.log.Error("reconciler: read cluster backfill watermark", "group", gr.Group, "resource", gr.Resource, "rv", rv, "err", err)
			continue
		}
		watermarks[gr] = rv
		s.observeSeedRV(rv)
	}
	return watermarks
}

// sweep embeds everything written since the checkpoint. It is the only
// writer of the checkpoint: a completed walk from the cursor is the only
// thing that shows nothing below the new value was missed.
func (s *Reconciler) sweep(ctx context.Context) {
	if time.Now().Before(s.embedRetryAt) {
		return
	}
	snapshot := s.builderSnapshot()
	builders := snapshot.Builders()
	if len(builders) == 0 {
		s.lastSweepBuilders = snapshot
		return
	}
	watermarks := s.clusterBackfillWatermarks(ctx, builders)

	sinceRv, err := s.ensureCheckpoint(ctx)
	if err != nil {
		s.log.Error("reconciler: initialize checkpoint", "err", err)
		return
	}
	if sinceRv == 0 {
		return
	}
	for k, state := range s.retries {
		state.seen = false
		s.retries[k] = state
	}
	defer s.recordRetryCount()

	startedAt := time.Now()

	// All collections share a cursor that can advance only to the lowest
	// revision all of their sweeps proved.
	target := int64(math.MaxInt64)
	hasFailures := false
	for _, b := range builders {
		if ctx.Err() != nil {
			return
		}
		// Only skip the lookback if this resource participated in the previous
		// completed sweep; a newly enrolled resource has not covered it yet.
		var calledAt *time.Time
		if s.lastSweepSinceRv == sinceRv && !s.lastSweepAt.IsZero() && s.lastSweepBuilders.Has(b.Group(), b.Resource()) {
			calledAt = new(s.lastSweepAt)
		}
		gr := schema.GroupResource{Group: b.Group(), Resource: b.Resource()}
		proven, complete, failed := s.reconcileCollection(ctx, b, sinceRv, calledAt, watermarks[gr])
		hasFailures = hasFailures || failed
		if !complete {
			return
		}
		if proven < target {
			target = proven
		}
	}
	// An unresolved lookback failure may sit below the checkpoint. Continue
	// listing that window until it succeeds or exhausts its retry allowance.
	if !hasFailures {
		s.lastSweepSinceRv = sinceRv
		s.lastSweepAt = startedAt
	} else {
		s.lastSweepAt = time.Time{}
	}
	s.lastSweepBuilders = snapshot
	if target > sinceRv {
		if err := s.vectorBackend.SetLatestRV(ctx, target); err != nil {
			s.log.Error("reconciler: sweep advance checkpoint",
				"err", err, "sinceRV", sinceRv, "target", target)
			return
		}
	}
	for k, state := range s.retries {
		if !state.seen && state.rv <= target {
			delete(s.retries, k)
		}
	}
	s.log.Debug("reconciler: sweep complete", "from", sinceRv, "to", target)
	s.embedBackoff = nil
}

func (s *Reconciler) reconcileCollection(ctx context.Context, builder embed.Builder, sinceRv int64, lastCalledAt *time.Time, backfillRV int64) (proven int64, complete, failed bool) {
	gr := schema.GroupResource{Group: builder.Group(), Resource: builder.Resource()}
	collection := s.ensuredCollections[gr]
	if !embed.IsClusterScoped(builder) {
		if collection.Scope == "" {
			var err error
			collection, _, err = s.vectorBackend.ResolveCollection(ctx, gr.Group, gr.Resource)
			if err != nil {
				s.log.Error("reconciler: resolve collection scope", "group", gr.Group, "resource", gr.Resource, "err", err)
				return sinceRv, true, true
			}
		}
		// A tenant sweep would skip cluster events and could checkpoint past them.
		if collection.Scope == vector.ScopeCluster {
			s.log.Warn("reconciler: tenant builder has a cluster collection", "group", gr.Group, "resource", gr.Resource)
			return sinceRv, true, true
		}
		return s.reconcileSince(ctx, builder, sinceRv, lastCalledAt)
	}
	partition := collection.PartitionKey
	if collection.Scope != vector.ScopeCluster {
		if backfillRV == 0 {
			return sinceRv, true, true
		}
		var err error
		partition, err = s.ensureResourceInitialized(ctx, builder, backfillRV)
		if err != nil {
			s.log.Error("reconciler: initialize cluster collection", "group", gr.Group, "resource", gr.Resource, "err", err)
			return sinceRv, true, true
		}
	}
	// An empty UID reserves the collection lock for revision handoff. A
	// backfill cannot open a new revision while this sweep can still write.
	err := s.vectorBackend.WithEntityLock(ctx, resource.ClusterNamespace, partition, "", func(ctx context.Context) error {
		version, err := s.vectorBackend.BackfillContentVersion(ctx, s.batchEmbedder.Model(), partition)
		if err != nil {
			return err
		}
		if version != builder.Version() {
			// Keep processing other collections without advancing past this
			// kind's unread writes or skipping its lookback on recovery.
			proven, complete, failed = sinceRv, true, true
			return nil
		}
		proven, complete, failed = s.reconcileSince(ctx, builder, sinceRv, lastCalledAt)
		return nil
	})
	if err != nil {
		s.log.Error("reconciler: sweep cluster collection", "group", builder.Group(), "resource", builder.Resource(), "err", err)
		return sinceRv, ctx.Err() == nil, true
	}
	return proven, complete, failed
}

// reconcileSince walks ListModifiedSince one resource at a time and returns the RV
// it proved complete; complete is false if the walk was interrupted.
//
// sinceRv stays pinned; the caller advances the cursor only after the
// walk finishes. Listing is RV-descending on the event store and
// key-ordered on the data store, so rows yielded later can carry lower
// RVs than rows already seen: advancing to the highest RV seen so far
// would claim rows the walk has not reached, and an interrupted walk
// would leave them un-embedded with the cursor already past them.
func (s *Reconciler) reconcileSince(ctx context.Context, builder embed.Builder, sinceRv int64, lastCalledAt *time.Time) (proven int64, complete, failed bool) {
	key := resource.NamespacedResource{
		Group:    builder.Group(),
		Resource: builder.Resource(),
		// Empty namespace → cross-namespace listing.
	}
	// Writes arriving during listing must not lift this checkpoint ceiling.
	latestRv, seq := s.storage.ListModifiedSince(ctx, key, sinceRv, lastCalledAt)
	lowestFailedRv := int64(math.MaxInt64)
	listed, failures := 0, 0
	for mr, err := range seq {
		if ctx.Err() != nil {
			return sinceRv, false, false
		}
		if err != nil {
			s.log.FromContext(ctx).Warn("reconciler: reconcileSince iterator error",
				"group", builder.Group(), "resource", builder.Resource(), "err", err)
			return sinceRv, false, false
		}
		if mr == nil || embed.IsClusterScoped(builder) != (mr.Key.Namespace == "") {
			continue
		}
		ev := &reconcileEvent{
			action:    mr.Action,
			group:     mr.Key.Group,
			resource:  mr.Key.Resource,
			namespace: mr.Key.Namespace,
			name:      mr.Key.Name,
			value:     mr.Value,
			rv:        resource.ToSnowflakeRV(mr.ResourceVersion),
		}
		listed++
		failed, abort := s.processListedEvent(ctx, builder, ev)
		if abort {
			return sinceRv, false, false
		}
		if failed {
			failures++
			lowestFailedRv = min(lowestFailedRv, ev.rv)
		}
	}
	target := pickLatestRV(sinceRv, resource.ToSnowflakeRV(latestRv), lowestFailedRv)
	s.log.FromContext(ctx).Info("reconciler: reconcileSince builder complete",
		"group", builder.Group(), "resource", builder.Resource(),
		"listed", listed, "failed", failures, "from", sinceRv, "to", target)
	return target, true, failures > 0
}

// ensureCheckpoint loads an existing checkpoint or seeds one from the earliest
// observed write. Zero means no write has arrived yet.
func (s *Reconciler) ensureCheckpoint(ctx context.Context) (int64, error) {
	rv, err := s.vectorBackend.GetLatestRV(ctx)
	if err != nil {
		return 0, fmt.Errorf("read checkpoint: %w", err)
	}
	// Checkpoints can still use the SQL encoding during backend migration.
	rv = resource.ToSnowflakeRV(rv)
	if rv == 0 {
		s.seedMu.Lock()
		seed := s.seedRV
		s.seedMu.Unlock()
		if seed == 0 {
			return 0, nil
		}
		rv = resource.SubtractDurationFromSnowflake(seed, seedLookback)
		// Persist before any provider call so the first write survives a restart.
		if err := s.vectorBackend.SetLatestRV(ctx, rv); err != nil {
			return 0, fmt.Errorf("seed checkpoint: %w", err)
		}
	}
	// Further writes are unnecessary once sweeps have a durable starting point.
	s.seedMu.Lock()
	s.seeded = true
	s.seedMu.Unlock()
	if s.stopSeedWatch != nil {
		s.stopSeedWatch()
	}
	return rv, nil
}

// processListedEvent retains only retry bookkeeping. A newer revision starts
// with a fresh allowance. Provider errors also consume the five attempts.
func (s *Reconciler) processListedEvent(ctx context.Context, builder embed.Builder, ev *reconcileEvent) (failed, abort bool) {
	if ctx.Err() != nil {
		return false, true
	}
	k := retryKey(ev.group, ev.resource, ev.namespace, ev.name)
	if state, ok := s.retries[k]; ok {
		if ev.rv <= state.rv {
			state.seen = true
			s.retries[k] = state
			if state.attempts >= maxEventAttempts {
				return false, false
			}
			ev.attempts = state.attempts
		} else {
			delete(s.retries, k)
		}
	}
	ev.attempts++
	partition, err := s.ensureResourceInitialized(ctx, builder, ev.rv)
	if err == nil {
		err = s.processEvent(ctx, builder, partition, ev)
	}
	if ctx.Err() != nil {
		return false, true
	}
	if err == nil {
		delete(s.retries, k)
		return false, false
	}
	var retryErr *embedder.RetryableError
	abort = errors.As(err, &retryErr)
	if abort {
		s.backoffEmbedding(ctx, ev, retryErr)
	}
	s.retries[k] = retryState{rv: ev.rv, attempts: ev.attempts, seen: true}
	logger := s.log.FromContext(ctx)
	loggedNamespace, loggedName := ev.namespace, ev.name
	if strings.ContainsRune(ev.namespace, 0) {
		loggedNamespace = "[invalid]"
	}
	if strings.ContainsRune(ev.name, 0) {
		loggedName = "[invalid]"
	}
	if ev.attempts >= maxEventAttempts {
		logger.Error("reconciler: dropping event past retry cap; cursor will advance past it",
			"namespace", loggedNamespace, "name", loggedName, "rv", ev.rv, "err", err)
		s.metrics.ReconcilerEventsDroppedTotal.WithLabelValues(ev.group, ev.resource, "retries_exhausted").Inc()
		return false, abort
	}
	logger.Warn("reconciler: process event", "namespace", loggedNamespace, "name", loggedName,
		"rv", ev.rv, "attempts", ev.attempts, "err", err)
	s.metrics.ReconcilerRetriesTotal.WithLabelValues(ev.group, ev.resource).Inc()
	return true, abort
}

// processEvent dispatches on the event action and runs the per-event
// pipeline. The status label tracked through the function powers the
// reconciler_process_duration histogram observed in the deferred closure.
//
// On a write, only panels whose content changed are re-embedded;
// unchanged panels stay and stale ones are deleted.
func (s *Reconciler) processEvent(ctx context.Context, builder embed.Builder, partition string, ev *reconcileEvent) (retErr error) {
	ctx, span := tracer.Start(ctx, "unified.reconciler.processEvent")
	defer span.End()
	span.SetAttributes(
		attribute.String("group", ev.group),
		attribute.String("resource", ev.resource),
		attribute.String("action", ev.action.String()),
		attribute.Int64("rv", ev.rv),
		attribute.Int("attempt", ev.attempts),
	)

	start := time.Now()
	statusLabel := "success"
	defer func() {
		if retErr != nil {
			span.RecordError(retErr)
			span.SetStatus(codes.Error, retErr.Error())
		}
		metricutil.ObserveWithExemplar(ctx,
			s.metrics.ReconcilerProcessDuration.WithLabelValues(ev.group, ev.resource, statusLabel),
			time.Since(start).Seconds(),
		)
	}()
	if err := embed.ValidateResourceKey(ev.group, ev.resource, ev.namespace, ev.name); err != nil {
		statusLabel = "extract_error"
		return fmt.Errorf("prepare extraction: %w", err)
	}

	storageNamespace := ev.namespace
	if embed.IsClusterScoped(builder) {
		storageNamespace = resource.ClusterNamespace
	}
	switch ev.action {
	case resourcepb.WatchEvent_DELETED:
		if _, _, err := s.vectorBackend.DeleteRows(ctx, storageNamespace, s.batchEmbedder.Model(), partition, vector.DeleteSelector{UIDs: []string{ev.name}}); err != nil {
			statusLabel = "delete_error"
			return err
		}
		return nil
	case resourcepb.WatchEvent_ADDED, resourcepb.WatchEvent_MODIFIED:
		// code execution continues below to extract → embed → upsert
	default:
		statusLabel = "unknown_action"
		return fmt.Errorf("unknown action %v", ev.action)
	}

	if embed.HasPendingDeleteLabel(ev.value) {
		statusLabel = "skipped_pending_delete"
		return nil
	}

	if len(ev.value) == 0 {
		return nil
	}
	key := &resourcepb.ResourceKey{
		Group:     builder.Group(),
		Resource:  builder.Resource(),
		Namespace: ev.namespace,
		Name:      ev.name,
	}

	folderUID := embed.FolderUIDFromValue(ev.value)
	if err := embed.ValidateFolderUID(folderUID); err != nil {
		statusLabel = "extract_error"
		return fmt.Errorf("prepare extraction: %w", err)
	}
	folderTitle, err := s.folderTitleResolver.Title(ctx, ev.namespace, folderUID)
	if err != nil {
		statusLabel = "folder_title_error"
		return fmt.Errorf("resolve folder title: %w", err)
	}

	items, err := builder.Extract(ctx, key, ev.value, folderTitle)
	if errors.Is(err, embed.ErrSkip) {
		// Preserved vectors must use the current folder for search authorization.
		if err := s.vectorBackend.UpdateFolder(ctx, storageNamespace, s.batchEmbedder.Model(), partition, ev.name, folderUID); err != nil {
			statusLabel = "update_folder_error"
			return fmt.Errorf("update skipped resource folder: %w", err)
		}
		statusLabel = "skipped_extract"
		return nil
	}
	if err != nil {
		statusLabel = "extract_error"
		return fmt.Errorf("extract: %w", err)
	}
	if maxItems := builder.MaxItemsPerResource(); maxItems > 0 && len(items) > maxItems {
		items = items[:maxItems]
	}
	items, err = embed.PrepareItems(items)
	if err != nil {
		statusLabel = "extract_error"
		return fmt.Errorf("prepare extraction: %w", err)
	}

	model := s.batchEmbedder.Model()

	// An empty extract means the dashboard has no embeddable content;
	// drop everything stored under this UID rather than leaving orphans.
	if len(items) == 0 {
		s.log.Info("skipping empty extract", "namespace", ev.namespace, "group", ev.group, "resource", ev.resource, "name", ev.name)
		if _, _, err := s.vectorBackend.DeleteRows(ctx, storageNamespace, model, partition, vector.DeleteSelector{UIDs: []string{ev.name}}); err != nil {
			statusLabel = "delete_error"
			return err
		}
		return nil
	}

	uid := items[0].UID

	stored, storedFolder, err := s.vectorBackend.GetSubresourceState(ctx, storageNamespace, model, partition, uid)
	if err != nil {
		statusLabel = "get_content_error"
		return fmt.Errorf("get stored content: %w", err)
	}

	folderMoved := storedFolder != items[0].Folder
	changes := diffSubresources(items, stored, folderMoved)
	extracted, embedded, deleted := len(changes.desired), len(changes.toEmbed), changes.deleted
	span.SetAttributes(
		attribute.Int("subresources.extracted", extracted),
		attribute.Int("subresources.embedded", embedded),
		attribute.Int("subresources.deleted", deleted),
	)
	recordCounts := func() {
		s.metrics.ReconcilerSubresourcesExtractedTotal.WithLabelValues(ev.group, ev.resource).Add(float64(extracted))
		s.metrics.ReconcilerSubresourcesEmbeddedTotal.WithLabelValues(ev.group, ev.resource).Add(float64(embedded))
		s.metrics.ReconcilerSubresourcesDeletedTotal.WithLabelValues(ev.group, ev.resource).Add(float64(deleted))
	}

	if embedded == 0 && len(changes.metadataOnly) == 0 && deleted == 0 {
		recordCounts()
		return nil
	}

	var changed []vector.Vector
	if embedded > 0 {
		changed, err = s.batchEmbedder.Embed(ctx, storageNamespace, partition, ev.rv, builder.Version(), changes.toEmbed)
		if err != nil {
			statusLabel = "embed_error"
			return fmt.Errorf("embed: %w", err)
		}
	}

	// UpsertReplaceSubresources commits the stale-delete and the new
	// inserts atomically — a failure mid-way leaves the dashboard in
	// its previous self-consistent state.
	if err := s.vectorBackend.UpsertReplaceSubresources(ctx, storageNamespace, model, partition, uid, changed, changes.metadataOnly, changes.desired); err != nil {
		statusLabel = "upsert_error"
		return fmt.Errorf("upsert: %w", err)
	}
	recordCounts()
	return nil
}

type subresourceChanges struct {
	desired      []string
	toEmbed      []embed.Item
	metadataOnly []vector.VectorMeta
	deleted      int
}

func diffSubresources(items []embed.Item, stored map[string]vector.SubresourceState, folderMoved bool) subresourceChanges {
	changes := subresourceChanges{desired: make([]string, 0, len(items))}
	present := make(map[string]struct{}, len(items))
	for _, item := range items {
		changes.desired = append(changes.desired, item.Subresource)
		prev, ok := stored[item.Subresource]
		if ok {
			present[item.Subresource] = struct{}{}
		}
		// Folder moves change the breadcrumb embedded in each panel.
		if folderMoved || !ok || prev.Content != item.Content {
			changes.toEmbed = append(changes.toEmbed, item)
		} else if prev.Title != vector.StoredTitle(item.Title) || !sameMetadata(prev.Metadata, item.Metadata) {
			changes.metadataOnly = append(changes.metadataOnly, vector.VectorMeta{
				Subresource: item.Subresource, Title: item.Title, Folder: item.Folder, Metadata: item.Metadata,
			})
		}
	}
	changes.deleted = len(stored) - len(present)
	return changes
}

func sameMetadata(left, right json.RawMessage) bool {
	if bytes.Equal(left, right) {
		return true
	}
	if len(left) == 0 || len(right) == 0 {
		return false
	}
	var a, b any
	decode := func(raw json.RawMessage, dst *any) error {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		return decoder.Decode(dst)
	}
	if decode(left, &a) != nil || decode(right, &b) != nil {
		return false
	}
	return reflect.DeepEqual(a, b)
}

type retryState struct {
	rv       int64
	attempts int
	seen     bool
}

func (s *Reconciler) recordRetryCount() {
	pending := 0
	for _, state := range s.retries {
		if state.attempts < maxEventAttempts {
			pending++
		}
	}
	s.metrics.ReconcilerPendingEvents.Set(float64(pending))
}

// pickLatestRV keeps the cursor strictly below any unhandled failure so
// the failed item is retried before the cursor moves past.
func pickLatestRV(sinceRv, latestRv, lowestFailedRv int64) int64 {
	if lowestFailedRv == math.MaxInt64 {
		return latestRv
	}
	candidate := min(latestRv, lowestFailedRv-1)
	if candidate < sinceRv {
		return sinceRv
	}
	return candidate
}

const (
	minEmbedRetryDelay = time.Minute
	maxEmbedRetryDelay = 5 * time.Minute
)

func (s *Reconciler) backoffEmbedding(ctx context.Context, ev *reconcileEvent, err *embedder.RetryableError) {
	if ctx.Err() != nil {
		return
	}
	if s.embedBackoff == nil {
		s.embedBackoff = backoff.New(ctx, backoff.Config{
			MinBackoff: minEmbedRetryDelay,
			MaxBackoff: maxEmbedRetryDelay,
			MaxRetries: 0,
		})
	}
	now := time.Now()
	providerDelay := err.RetryAfter
	delay := min(maxEmbedRetryDelay, max(s.embedBackoff.NextDelay(), providerDelay))
	s.embedRetryAt = now.Add(delay)
	s.log.FromContext(ctx).Warn("reconciler: embedding provider backoff; checkpoint retained",
		"namespace", ev.namespace, "name", ev.name, "rv", ev.rv,
		"retryAt", s.embedRetryAt, "delay", delay, "providerDelay", providerDelay, "err", err)
}
