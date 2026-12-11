package search

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
	"github.com/grafana/grafana/pkg/storage/unified/search/enginepb"
)

const (
	externalIndexWriterTTL    = time.Minute
	externalIndexBuildTimeout = 10 * time.Minute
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

// PublishInitialExternalIndex builds and publishes the first shared generation.
// A published generation is left alone until there is an updater and replacement policy.
func (b *routedSearchBackend) PublishInitialExternalIndex(ctx context.Context, store resource.KV, key resource.NamespacedResource, build func(context.Context, resource.ResourceIndex) (int64, error)) error {
	if store == nil {
		return fmt.Errorf("external search publisher requires shared KV")
	}
	ctx, cancel := context.WithTimeout(ctx, externalIndexBuildTimeout)
	defer cancel()
	retry := time.NewTicker(externalIndexWriterTTL / 3)
	defer retry.Stop()
	for ctx.Err() == nil && b.enabled(key.Namespace) {
		writer, err := b.acquireExternalIndexWriter(ctx, store, key, true)
		if errors.Is(err, errExternalIndexWriterHeld) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-retry.C:
				continue
			}
		}
		if err != nil || writer == nil {
			return err
		}
		return writer.withRenewal(ctx, func(ctx context.Context) error {
			_, err := writer.backend.BuildIndex(ctx, key, -1, "external initial build", func(index resource.ResourceIndex) (int64, error) {
				return build(ctx, index)
			}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
			if err != nil {
				return fmt.Errorf("build initial external search generation: %w", err)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if !b.enabled(key.Namespace) {
				return nil
			}
			return writer.publish(ctx)
		})
	}
	return ctx.Err()
}

// When initialOnly is set, the same state read guards both the decision not to
// replace an active generation and the claim. A concurrent publication wins the next key.
func (b *routedSearchBackend) acquireExternalIndexWriter(ctx context.Context, store kv.KV, key resource.NamespacedResource, initialOnly bool) (*externalIndexWriter, error) {
	head, err := readExternalIndexHead(ctx, store, key)
	if err != nil || initialOnly && head.state.Active != nil {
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
