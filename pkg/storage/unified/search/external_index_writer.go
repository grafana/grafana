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
	errExternalIndexWriterHeld = errors.New("external search index already has a writer")
	errExternalIndexWriterLost = errors.New("external search index writer lost ownership")
)

// The writer is bound to a fresh concrete index. A write that reaches the
// adapter after takeover can only affect this writer's own generation.
type externalIndexWriter struct {
	backend *grpcSearchBackend
	store   kv.KV
	mu      sync.Mutex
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
		return writer.withRenewal(ctx, func(ctx context.Context) error {
			return b.runExternalIndexWriter(ctx, storage, key, writer, build, apply, reconcile)
		})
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
	// Subscribe before listing so writes during the build can be applied before publication.
	keys, err := storage.WatchWrittenKeysForResource(ctx, key, noteLoss)
	if err != nil {
		return fmt.Errorf("watch external search index writes: %w", err)
	}
	buildCtx, cancel := context.WithTimeout(ctx, externalIndexBuildTimeout)
	defer cancel()
	_, err = writer.backend.BuildIndex(buildCtx, key, -1, "external build", func(index resource.ResourceIndex) (int64, error) {
		return build(buildCtx, index)
	}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	if err != nil {
		return fmt.Errorf("build external search generation: %w", err)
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
	applyBatch := func(ctx context.Context, first *resource.WrittenEvent, buffered int) error {
		names, err := collectExternalIndexUpdates(ctx, key, keys, first, buffered)
		if err != nil || len(names) == 0 {
			return err
		}
		return applyNames(ctx, names)
	}
	// Bound catch-up to notifications already queued when the snapshot finished.
	// Later notifications can arrive continuously and are applied by the live loop.
	for buffered := len(keys); buffered > 0; {
		n := min(buffered, externalIndexWriteBatch)
		if err := applyBatch(buildCtx, nil, n); err != nil {
			return err
		}
		buffered -= n
	}
	if err := retryExternalIndexCatchUp(buildCtx, pending, applyNames); err != nil {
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

	checkFlag := time.NewTicker(externalIndexWriterTTL / 3)
	defer checkFlag.Stop()
	retryUpdates := time.NewTicker(externalIndexRetryInterval)
	defer retryUpdates.Stop()
	periodicRepair := time.NewTicker(externalIndexRepairInterval)
	defer periodicRepair.Stop()
	repair := externalIndexRepairSchedule{retryBackoff: backoff.New(ctx, backoff.Config{
		MinBackoff: externalIndexRetryInterval, MaxBackoff: time.Minute,
	})}
	for {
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
			if repair.ready(time.Now()) {
				index := grpcIndexWithWriteContext{grpcSearchIndex: writer.backend.index, ctx: ctx}
				retry, err := repairExternalIndex(ctx, index, reconcile, applyNames, logger)
				if err != nil {
					return err
				}
				repair.finished(time.Now(), retry)
				continue
			}
			if err := retryExternalIndexUpdates(ctx, pending, applyNames); err != nil {
				return err
			}
		case first, ok := <-keys:
			if !ok {
				return fmt.Errorf("external search write watch closed")
			}
			if err := applyBatch(ctx, first, min(len(keys), externalIndexWriteBatch-1)); err != nil {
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
	s.requested = retry
	delay := externalIndexRetryInterval
	if retry {
		delay = s.retryBackoff.NextDelay()
	} else {
		s.retryBackoff.Reset()
	}
	// Let the writer drain notifications before another scan, even after a slow repair.
	s.notBefore = now.Add(delay)
}

func repairExternalIndex(ctx context.Context, index resource.ResourceIndex, reconcile resource.ExternalIndexReconcileFunc, apply func(context.Context, []string) error, logger log.Logger) (retry bool, err error) {
	scanCtx, cancel := context.WithTimeout(ctx, externalIndexBuildTimeout)
	names, err := reconcile(scanCtx, index)
	cancel()
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, resource.ErrListDocumentRefsUnsupported) {
			return false, ctx.Err()
		}
		logger.Warn("could not compare external search index with storage; will retry", "error", err)
		return true, nil
	}
	for chunk := range slices.Chunk(names, externalIndexWriteBatch) {
		if err := apply(ctx, chunk); err != nil {
			return false, err
		}
	}
	return false, nil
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

func collectExternalIndexUpdates(ctx context.Context, key resource.NamespacedResource, keys <-chan *resource.WrittenEvent, first *resource.WrittenEvent, buffered int) ([]string, error) {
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
			return nil, ctx.Err()
		case event, ok := <-keys:
			if !ok {
				return nil, fmt.Errorf("external search write watch closed")
			}
			add(event)
		}
	}
	return slices.Sorted(maps.Keys(names)), nil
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

	generation := rand.Text()
	backend, err := newGRPCSearchBackend(b.engine, key, generation, b.registry, b.postRank, b.metrics)
	if err != nil {
		return nil, err
	}
	// Old adapters can accept a generation while still writing to a fixed index.
	backend.index.scope.RequiredFeatures = []string{enginepb.FeatureIndexGenerations}
	head.state.Writer = &externalIndexLease{Generation: generation, ExpiresAtMillis: now + externalIndexWriterTTL.Milliseconds()}
	if err := appendExternalIndexState(ctx, store, key, head); err != nil {
		if errors.Is(err, kv.ErrKeyAlreadyExists) {
			return nil, errExternalIndexWriterHeld
		}
		return nil, err
	}
	return &externalIndexWriter{backend: backend, store: store}, nil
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
	return w.advance(ctx, nil)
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
	return w.advance(ctx, active)
}

// Expiry makes another writer eligible to claim ownership. A transition that
// checked the lease before expiry can still win if takeover hasn't committed.
func (w *externalIndexWriter) advance(ctx context.Context, active *publishedExternalIndex) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	idx := w.backend.index
	head, err := readExternalIndexHead(ctx, w.store, idx.key)
	if err != nil {
		return err
	}
	now, err := w.store.UnixTimestamp(ctx)
	if err != nil {
		return err
	}
	lease := head.state.Writer
	if lease == nil || lease.Generation != idx.scope.Indexes[0].Generation || now >= lease.ExpiresAtMillis {
		return errExternalIndexWriterLost
	}
	if active == nil {
		lease.ExpiresAtMillis = now + externalIndexWriterTTL.Milliseconds()
	} else {
		if current := head.state.Active; current != nil && current.Generation == active.Generation {
			return nil
		}
		head.state.Active = active
	}
	err = appendExternalIndexState(ctx, w.store, idx.key, head)
	if errors.Is(err, kv.ErrKeyAlreadyExists) {
		return errExternalIndexWriterLost
	}
	return err
}
