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

const externalIndexWriterTTL = time.Minute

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

// Lifecycle callers, not the query path, acquire the writer and build its index.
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
