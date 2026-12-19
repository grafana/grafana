package search

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/grafana/dskit/backoff"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
	"github.com/grafana/grafana/pkg/storage/unified/search/enginepb"
)

const (
	externalIndexWriterTTL      = time.Minute
	externalIndexBuildTimeout   = 10 * time.Minute
	externalIndexWriteBatch     = 100
	externalIndexRetryInterval  = 5 * time.Second
	externalIndexRetryLimit     = 1000
	externalIndexRepairInterval = time.Hour
)

var (
	errExternalIndexWriterHeld  = errors.New("external search index already has a writer")
	errExternalIndexWriterLost  = errors.New("external search index writer lost ownership")
	errExternalIndexNotReusable = errors.New("external search index cannot be reused")
)

type externalIndexWriter struct {
	backend    *grpcSearchBackend
	key        resource.NamespacedResource
	store      kv.KV
	leaseToken string
	mu         sync.Mutex
}

func (b *routedSearchBackend) MaintainExternalIndex(ctx context.Context, storage resource.KVBackend, key resource.NamespacedResource,
	build func(context.Context, resource.ResourceIndex) (int64, error), apply resource.ExternalIndexApplyFunc, reconcile resource.ExternalIndexReconcileFunc) error {
	retry := time.NewTicker(externalIndexWriterTTL / 3)
	defer retry.Stop()
	for ctx.Err() == nil && b.enabled(key.Namespace) {
		writer, err := b.acquireExternalIndexWriter(ctx, storage.KV(), key)
		if errors.Is(err, errExternalIndexWriterHeld) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-retry.C:
				continue
			}
		}
		if err != nil {
			return err
		}
		err = writer.withRenewal(ctx, func(ctx context.Context) error {
			return b.runExternalIndexWriter(ctx, storage, key, writer, build, apply, reconcile)
		})
		releaseCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), externalIndexWriterTTL/6)
		defer stop()
		if releaseErr := writer.release(releaseCtx); releaseErr != nil && !errors.Is(releaseErr, errExternalIndexWriterLost) {
			log.New("external-search-writer").Warn("could not release external search writer", "namespace", key.Namespace, "error", releaseErr)
		}
		return err
	}
	return ctx.Err()
}

func (b *routedSearchBackend) runExternalIndexWriter(ctx context.Context, storage resource.KVBackend, key resource.NamespacedResource, writer *externalIndexWriter,
	build func(context.Context, resource.ResourceIndex) (int64, error), apply resource.ExternalIndexApplyFunc, reconcile resource.ExternalIndexReconcileFunc) error {
	lost := make(chan struct{}, 1)
	noteLoss := func() {
		select {
		case lost <- struct{}{}:
		default:
		}
	}
	// Subscribe before listing so changes during a build or repair are not missed.
	keys, err := storage.WatchWrittenKeysForResource(ctx, key, noteLoss)
	if err != nil {
		return fmt.Errorf("watch external search index writes: %w", err)
	}
	logger := log.New("external-search-writer").New("namespace", key.Namespace)
	pending := make(map[string]struct{})
	applyNames := func(ctx context.Context, names []string) error {
		index := grpcIndexWithWriteContext{grpcSearchIndex: writer.backend.index, ctx: ctx}
		retryNames, err := apply(ctx, index, names)
		if err != nil {
			return err
		}
		for _, name := range names {
			delete(pending, name)
		}
		for _, name := range retryNames {
			if len(pending) == externalIndexRetryLimit {
				logger.Warn("external search retry queue is full; some updates may be missed")
				noteLoss()
				break
			}
			pending[name] = struct{}{}
		}
		return nil
	}
	follow := func(repairOnStart bool) error {
		return b.followPublishedExternalIndex(ctx, key, keys, lost, pending, applyNames, func(scanCtx context.Context) ([]string, error) {
			return reconcile(scanCtx, writer.backend.index)
		}, logger, repairOnStart)
	}
	if writer.backend.ready.Load() {
		err := follow(true)
		if !errors.Is(err, errExternalIndexNotReusable) && !externalIndexRejectedByAdapter(err) {
			return err
		}
		logger.Warn("rebuilding external search index after handoff", "error", err)
		// The scan and live writes have stopped. Keep the subscription, but
		// build into a separate generation even if an old write is uncertain.
		writer.backend.ready.Store(false)
		backend, err := b.newExternalIndexWriterBackend(key, writer.leaseToken)
		if err != nil {
			return err
		}
		writer.backend = backend
		clear(pending)
		// The replacement snapshot covers losses reported before this build.
		select {
		case <-lost:
		default:
		}
	}
	buildCtx, cancel := context.WithTimeout(ctx, externalIndexBuildTimeout)
	defer cancel()
	_, err = writer.backend.BuildIndex(buildCtx, key, -1, "external build", func(index resource.ResourceIndex) (int64, error) {
		return build(buildCtx, index)
	}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	if err != nil {
		return fmt.Errorf("build external search generation: %w", err)
	}
	if err := catchUpExternalIndex(buildCtx, key, keys, pending, applyNames); err != nil {
		return err
	}
	if !b.enabled(key.Namespace) {
		return nil
	}
	select {
	case <-lost:
		return fmt.Errorf("external search may have missed resource updates during the build")
	default:
	}
	if err := writer.publish(buildCtx); err != nil {
		return err
	}
	cancel()
	return follow(false)
}

func externalIndexRejectedByAdapter(err error) bool {
	// Older Elasticsearch adapters report a missing index as FailedPrecondition.
	code := status.Code(err)
	return code == codes.NotFound || code == codes.FailedPrecondition
}

func catchUpExternalIndex(ctx context.Context, key resource.NamespacedResource, keys <-chan *resource.WrittenEvent, pending map[string]struct{}, apply func(context.Context, []string) error) error {
	// Bound catch-up to notifications already queued when the snapshot finished.
	// Later notifications can arrive continuously and are applied by the live loop.
	for buffered := len(keys); buffered > 0; {
		n := min(buffered, externalIndexWriteBatch)
		if err := applyExternalIndexNotifications(ctx, key, keys, nil, n, apply); err != nil {
			return err
		}
		buffered -= n
	}
	return retryExternalIndexCatchUp(ctx, pending, apply)
}

func (b *routedSearchBackend) followPublishedExternalIndex(ctx context.Context, key resource.NamespacedResource, keys <-chan *resource.WrittenEvent, lost <-chan struct{}, pending map[string]struct{},
	apply func(context.Context, []string) error, scan func(context.Context) ([]string, error), logger log.Logger, repairOnStart bool) error {
	ctx, cancel := context.WithCancel(ctx)
	var scans sync.WaitGroup
	defer func() {
		cancel()
		scans.Wait()
	}()

	checkFlag := time.NewTicker(externalIndexWriterTTL / 3)
	defer checkFlag.Stop()
	retryUpdates := time.NewTicker(externalIndexRetryInterval)
	defer retryUpdates.Stop()
	periodicRepair := time.NewTicker(externalIndexRepairInterval)
	defer periodicRepair.Stop()
	// Notifications during a writer gap are not replayed.
	repair := externalIndexRepairSchedule{requested: repairOnStart, retryBackoff: backoff.New(ctx, backoff.Config{
		MinBackoff: externalIndexRetryInterval, MaxBackoff: time.Minute,
	})}
	type scanResult struct {
		names []string
		err   error
	}
	var scanDone <-chan scanResult
	var repairNames []string
	readyToApply := make(chan struct{})
	close(readyToApply)
	for {
		var nextBatch <-chan struct{}
		if len(repairNames) != 0 {
			nextBatch = readyToApply
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-lost:
			logger.Warn("external search may have missed resource updates")
			repair.requested = true
		case <-periodicRepair.C:
			repair.requested = true
		case <-checkFlag.C:
			if !b.enabled(key.Namespace) {
				return nil
			}
		case <-retryUpdates.C:
			if scanDone == nil && len(repairNames) == 0 && repair.ready(time.Now()) {
				repair.requested = false
				result := make(chan scanResult, 1)
				scanDone = result
				scans.Go(func() {
					scanCtx, stop := context.WithTimeout(ctx, externalIndexBuildTimeout)
					defer stop()
					names, err := scan(scanCtx)
					result <- scanResult{names, err}
				})
			}
			if err := retryExternalIndexUpdates(ctx, pending, apply); err != nil {
				return err
			}
		case result := <-scanDone:
			scanDone = nil
			if result.err != nil {
				unsupported := errors.Is(result.err, resource.ErrListDocumentRefsUnsupported)
				if repairOnStart && errors.Is(result.err, errExternalIndexNotReusable) {
					return result.err
				}
				if repairOnStart && unsupported {
					return errors.Join(errExternalIndexNotReusable, result.err)
				}
				retry := !unsupported
				if retry && ctx.Err() == nil {
					logger.Warn("could not compare external search index with storage; will retry", "error", result.err)
				}
				repair.finished(time.Now(), retry)
				continue
			}
			repairNames = result.names
			if len(repairNames) == 0 {
				repair.finished(time.Now(), false)
			}
		case <-nextBatch:
			// Use the same writer as NATS so a repair cannot race a live write.
			n := min(len(repairNames), externalIndexWriteBatch)
			if err := apply(ctx, repairNames[:n]); err != nil {
				return err
			}
			repairNames = repairNames[n:]
			if len(repairNames) == 0 {
				repairNames = nil
				repair.finished(time.Now(), false)
			}
		case first, ok := <-keys:
			if !ok {
				return fmt.Errorf("external search write watch closed")
			}
			if err := applyExternalIndexNotifications(ctx, key, keys, first, min(len(keys), externalIndexWriteBatch-1), apply); err != nil {
				return err
			}
		}
	}
}

func retryExternalIndexUpdates(ctx context.Context, pending map[string]struct{}, apply func(context.Context, []string) error) error {
	if len(pending) == 0 {
		return nil
	}
	names := make([]string, 0, min(len(pending), externalIndexWriteBatch))
	for name := range pending {
		names = append(names, name)
		if len(names) == externalIndexWriteBatch {
			break
		}
	}
	return apply(ctx, names)
}

type externalIndexRepairSchedule struct {
	requested    bool
	notBefore    time.Time
	retryBackoff *backoff.Backoff
}

func (s *externalIndexRepairSchedule) ready(now time.Time) bool {
	return s.requested && !now.Before(s.notBefore)
}

func (s *externalIndexRepairSchedule) finished(now time.Time, retry bool) {
	s.requested = s.requested || retry
	delay := externalIndexRetryInterval
	if retry {
		delay = s.retryBackoff.NextDelay()
	} else {
		s.retryBackoff.Reset()
	}
	// Let the writer drain notifications before another scan, even after a slow repair.
	s.notBefore = now.Add(delay)
}

// Give known failures two more attempts without waiting on newer notifications.
func retryExternalIndexCatchUp(ctx context.Context, pending map[string]struct{}, apply func(context.Context, []string) error) error {
	retry := backoff.New(ctx, backoff.Config{MinBackoff: time.Second, MaxBackoff: time.Second, MaxRetries: 3})
	for len(pending) > 0 {
		retry.Wait()
		if !retry.Ongoing() {
			return fmt.Errorf("external search could not apply all buffered resource updates: %w", retry.Err())
		}
		for names := range slices.Chunk(slices.Sorted(maps.Keys(pending)), externalIndexWriteBatch) {
			if err := apply(ctx, names); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

func applyExternalIndexNotifications(ctx context.Context, key resource.NamespacedResource, keys <-chan *resource.WrittenEvent, first *resource.WrittenEvent, buffered int, apply func(context.Context, []string) error) error {
	names := make(map[string]struct{}, buffered+1)
	add := func(event *resource.WrittenEvent) {
		if event != nil && event.Key.GetNamespace() == key.Namespace && event.Key.GetGroup() == key.Group &&
			event.Key.GetResource() == key.Resource && event.Key.GetName() != "" {
			names[event.Key.Name] = struct{}{}
		}
	}
	add(first)
	for range buffered {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event, ok := <-keys:
			if !ok {
				return fmt.Errorf("external search write watch closed")
			}
			add(event)
		}
	}
	if len(names) == 0 {
		return nil
	}
	return apply(ctx, slices.Sorted(maps.Keys(names)))
}

func (b *routedSearchBackend) acquireExternalIndexWriter(ctx context.Context, store kv.KV, key resource.NamespacedResource) (*externalIndexWriter, error) {
	head, err := readExternalIndexHead(ctx, store, key)
	if err != nil {
		return nil, err
	}
	now, err := store.UnixTimestamp(ctx)
	if err != nil {
		return nil, err
	}
	if lease := head.state.Writer; lease != nil && now < lease.ExpiresAtMillis {
		return nil, errExternalIndexWriterHeld
	}

	token := rand.Text()
	backend, err := b.newExternalIndexWriterBackend(key, token)
	if err != nil {
		return nil, err
	}
	ref := backend.index.scope.Indexes[0]
	if active := head.state.Active; head.state.Writer == nil && active != nil && active.SchemaRevision == ref.SchemaRevision {
		// Expiry alone cannot rule out in-flight writes to the previous index.
		ref.Generation = active.Generation
		backend.index.rv.Store(active.BuildResourceVersion)
		backend.ready.Store(true)
	}
	head.state.Writer = &externalIndexLease{Token: token, ExpiresAtMillis: now + externalIndexWriterTTL.Milliseconds()}
	if err := appendExternalIndexState(ctx, store, key, head); err != nil {
		if errors.Is(err, kv.ErrKeyAlreadyExists) {
			return nil, errExternalIndexWriterHeld
		}
		return nil, err
	}
	return &externalIndexWriter{backend: backend, key: key, store: store, leaseToken: token}, nil
}

func (b *routedSearchBackend) newExternalIndexWriterBackend(key resource.NamespacedResource, generation string) (*grpcSearchBackend, error) {
	backend, err := newGRPCSearchBackend(b.engine, key, generation, b.registry, b.postRank, b.metrics)
	if err != nil {
		return nil, err
	}
	// Old adapters can accept a generation while still writing to a fixed index.
	backend.index.scope.RequiredFeatures = []string{enginepb.FeatureIndexGenerations}
	return backend, nil
}

func (w *externalIndexWriter) withRenewal(ctx context.Context, run func(context.Context) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		ticker := time.NewTicker(externalIndexWriterTTL / 3)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				renewCtx, stop := context.WithTimeout(ctx, externalIndexWriterTTL/6)
				err := w.renew(renewCtx)
				stop()
				if err != nil {
					cancel(fmt.Errorf("renew external search writer: %w", err))
					return
				}
			}
		}
	})
	defer func() {
		cancel(nil)
		wg.Wait()
	}()

	err := run(ctx)
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}

func (w *externalIndexWriter) renew(ctx context.Context) error {
	return w.advance(ctx, func(state *externalIndexState, now int64) bool {
		state.Writer.ExpiresAtMillis = now + externalIndexWriterTTL.Milliseconds()
		return true
	})
}

// Release allows reuse only after the writer has stopped and all submitted writes are known to have completed.
func (w *externalIndexWriter) release(ctx context.Context) error {
	idx := w.backend.index
	idx.writeMu.Lock()
	defer idx.writeMu.Unlock()
	if !w.backend.ready.Load() || idx.writeFailed {
		return nil
	}
	return w.advance(ctx, func(state *externalIndexState, _ int64) bool {
		if state.Active == nil || state.Active.Generation != idx.scope.Indexes[0].Generation {
			return false
		}
		state.Writer = nil
		return true
	})
}

func (w *externalIndexWriter) publish(ctx context.Context) error {
	if !w.backend.ready.Load() {
		return fmt.Errorf("external search generation has not finished building")
	}
	idx := w.backend.index
	idx.writeMu.Lock()
	defer idx.writeMu.Unlock()
	if idx.writeFailed {
		return errWriteOutcomeUnknown
	}
	ref := idx.scope.Indexes[0]
	active := &publishedExternalIndex{Generation: ref.Generation, SchemaRevision: ref.SchemaRevision, BuildResourceVersion: idx.rv.Load()}
	if err := validatePublishedExternalIndex(active); err != nil {
		return err
	}
	return w.advance(ctx, func(state *externalIndexState, _ int64) bool {
		if state.Active != nil && state.Active.Generation == active.Generation {
			return false
		}
		state.Active = active
		return true
	})
}

// Expiry makes another writer eligible to claim ownership. A transition that
// checked the lease before expiry can still win if takeover hasn't committed.
func (w *externalIndexWriter) advance(ctx context.Context, transition func(*externalIndexState, int64) bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	head, err := readExternalIndexHead(ctx, w.store, w.key)
	if err != nil {
		return err
	}
	now, err := w.store.UnixTimestamp(ctx)
	if err != nil {
		return err
	}
	lease := head.state.Writer
	if lease == nil || lease.Token != w.leaseToken || now >= lease.ExpiresAtMillis {
		return errExternalIndexWriterLost
	}
	if !transition(&head.state, now) {
		return nil
	}
	err = appendExternalIndexState(ctx, w.store, w.key, head)
	if errors.Is(err, kv.ErrKeyAlreadyExists) {
		return errExternalIndexWriterLost
	}
	return err
}
