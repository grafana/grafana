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

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
	"github.com/grafana/grafana/pkg/storage/unified/search/enginepb"
)

const (
	externalIndexWriterTTL     = time.Minute
	externalIndexBuildTimeout  = 10 * time.Minute
	externalIndexWriteBatch    = 100
	externalIndexRetryInterval = 5 * time.Second
	externalIndexRetryLimit    = 1000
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
	build func(context.Context, resource.ResourceIndex) (int64, error), apply resource.ExternalIndexApplyFunc) error {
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
			return b.runExternalIndexWriter(ctx, storage, key, writer, build, apply)
		})
	}
	return ctx.Err()
}

func (b *routedSearchBackend) runExternalIndexWriter(ctx context.Context, storage resource.KVBackend, key resource.NamespacedResource, writer *externalIndexWriter,
	build func(context.Context, resource.ResourceIndex) (int64, error), apply resource.ExternalIndexApplyFunc) error {
	lost := make(chan struct{}, 1)
	// Subscribe before listing so writes during the build can be applied before publication.
	keys, err := storage.WatchWrittenKeysForResource(ctx, key, func() {
		select {
		case lost <- struct{}{}:
		default:
		}
	})
	if err != nil {
		return fmt.Errorf("watch external search index writes: %w", err)
	}
	buildCtx, cancel := context.WithTimeout(ctx, externalIndexBuildTimeout)
	_, err = writer.backend.BuildIndex(buildCtx, key, -1, "external build", func(index resource.ResourceIndex) (int64, error) {
		return build(buildCtx, index)
	}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	cancel()
	if err != nil {
		return fmt.Errorf("build external search generation: %w", err)
	}
	index := grpcIndexWithWriteContext{grpcSearchIndex: writer.backend.index, ctx: ctx}
	logger := log.New("external-search-writer").New("namespace", key.Namespace)
	pending := make(map[string]struct{})
	applyNames := func(names []string) error {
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
				break
			}
			pending[name] = struct{}{}
		}
		return nil
	}
	applyBatch := func(first *resource.WrittenEvent, buffered int) error {
		names, err := collectExternalIndexUpdates(ctx, key, keys, first, buffered)
		if err != nil || len(names) == 0 {
			return err
		}
		return applyNames(names)
	}
	// Bound catch-up to notifications already queued when the snapshot finished.
	// Later notifications can arrive continuously and are applied by the live loop.
	for buffered := len(keys); buffered > 0; {
		n := min(buffered, externalIndexWriteBatch)
		if err := applyBatch(nil, n); err != nil {
			return err
		}
		buffered -= n
	}
	if len(pending) != 0 {
		return fmt.Errorf("external search could not apply all buffered dashboard updates")
	}
	if !b.enabled(key.Namespace) {
		return nil
	}
	select {
	case <-lost:
		return fmt.Errorf("external search may have missed write notifications during the build")
	default:
	}
	if err := writer.publish(ctx); err != nil {
		return err
	}

	checkFlag := time.NewTicker(externalIndexWriterTTL / 3)
	defer checkFlag.Stop()
	retryUpdates := time.NewTicker(externalIndexRetryInterval)
	defer retryUpdates.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-lost:
			logger.Warn("external search may have missed write notifications")
		case <-checkFlag.C:
			if !b.enabled(key.Namespace) {
				return nil
			}
		case <-retryUpdates.C:
			names := make([]string, 0, min(len(pending), externalIndexWriteBatch))
			for name := range pending {
				names = append(names, name)
				if len(names) == externalIndexWriteBatch {
					break
				}
			}
			if len(names) > 0 {
				if err := applyNames(names); err != nil {
					return err
				}
			}
		case first, ok := <-keys:
			if !ok {
				return fmt.Errorf("external search write watch closed")
			}
			if err := applyBatch(first, min(len(keys), externalIndexWriteBatch-1)); err != nil {
				return err
			}
		}
	}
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
