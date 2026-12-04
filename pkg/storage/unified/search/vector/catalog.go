package vector

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/grafana/grafana/pkg/storage/unified/sql/dbutil"
	"github.com/grafana/grafana/pkg/storage/unified/sql/sqltemplate"
)

// ErrCollectionKindMismatch marks an EnsureCollection call whose
// internal/external flag disagrees with the catalog row. Handlers map it to
// NotFound so it stays indistinguishable from a collection that doesn't
// exist.
var ErrCollectionKindMismatch = errors.New("collection kind mismatch")

type CollectionScope string

const (
	ScopeTenant     CollectionScope = "tenant"
	ScopeShared     CollectionScope = "shared"
	ScopeCluster    CollectionScope = "cluster"
	SharedNamespace                 = "__SHARED__"
)

var ErrCollectionScopeMismatch = errors.New("collection scope mismatch")

// Collection is one row of the embedding_collections catalog. Its stored
// partition key remains authoritative, including for collections created
// before pair-aware keys were introduced.
type Collection struct {
	Group        string
	Resource     string
	PartitionKey string // value stored in embeddings.resource (LIST partition key)
	IsExternal   bool
	Scope        CollectionScope
}

const maxCollectionKeyCandidates = 16

// InternalPartitionKey validates an enrolled pair and returns its initial
// candidate. The catalog may allocate a different candidate if it is owned.
func InternalPartitionKey(group, resource string) (string, error) {
	return collectionPartitionKey(group, resource, false, 0)
}

func collectionPartitionKey(group, resource string, external bool, candidate uint32) (string, error) {
	if group == "" || resource == "" {
		return "", fmt.Errorf("group and resource must not be empty")
	}
	if utf8.RuneCountInString(group) > 256 || utf8.RuneCountInString(resource) > 256 {
		return "", fmt.Errorf("group and resource must each be at most 256 characters")
	}
	encoded := make([]byte, 8+len(group)+len(resource))
	binary.BigEndian.PutUint32(encoded, uint32(len(group)))
	copy(encoded[4:], group)
	offset := 4 + len(group)
	binary.BigEndian.PutUint32(encoded[offset:], uint32(len(resource)))
	copy(encoded[offset+4:], resource)
	if candidate != 0 {
		var suffix [4]byte
		binary.BigEndian.PutUint32(suffix[:], candidate)
		encoded = append(encoded, suffix[:]...)
	}
	digest := sha256.Sum256(encoded)
	stem := sanitizeIdentifier(resource)
	if len(stem) > 6 {
		stem = stem[:6]
	}
	key := "v2_" + stem + "_" + hex.EncodeToString(digest[:10])
	if external {
		key += "_external"
	}
	return key, nil
}

func (b *pgvectorBackend) ResolveCollection(ctx context.Context, group, resource string) (Collection, bool, error) {
	collections, err := b.listCollections(ctx)
	if err != nil {
		return Collection{}, false, err
	}
	for _, c := range collections {
		if c.Group == group && c.Resource == resource {
			return c, true, nil
		}
	}
	return Collection{}, false, nil
}

// EnsureCollection resolves a stored key or provisions a new catalog row.
// Delete paths only resolve; repeated ensures repair a prior failed DDL.
func (b *pgvectorBackend) EnsureCollection(ctx context.Context, group, resource string, isExternal bool) (Collection, error) {
	return b.EnsureCollectionWithScope(ctx, group, resource, isExternal, ScopeTenant)
}

func (b *pgvectorBackend) EnsureCollectionWithScope(ctx context.Context, group, resource string, isExternal bool, scope CollectionScope) (Collection, error) {
	if group == "" || resource == "" {
		return Collection{}, fmt.Errorf("group and resource must not be empty")
	}
	if err := validateCollectionScope(scope, isExternal); err != nil {
		return Collection{}, err
	}
	c, found, err := b.ResolveCollection(ctx, group, resource)
	if err != nil {
		return Collection{}, err
	}
	if found {
		return b.ensureStoredCollection(ctx, c, isExternal, scope)
	}

	for candidate := uint32(0); candidate < maxCollectionKeyCandidates; candidate++ {
		if err := ctx.Err(); err != nil {
			return Collection{}, fmt.Errorf("provision collection %s/%s: %w", group, resource, err)
		}
		key, err := collectionPartitionKey(group, resource, isExternal, candidate)
		if err != nil {
			return Collection{}, err
		}
		_, err = dbutil.Exec(ctx, b.db, sqlVectorCatalogInsert, &sqlVectorCatalogInsertRequest{
			SQLTemplate:  sqltemplate.New(b.dialect),
			GroupName:    group,
			Resource:     resource,
			PartitionKey: key,
			IsExternal:   isExternal,
			Scope:        scope,
		})
		if err != nil {
			return Collection{}, fmt.Errorf("provision collection %s/%s: %w", group, resource, err)
		}

		// A concurrent provisioner may have won with any key, including a
		// legacy one. Always inspect the requested pair first.
		c, found, err = b.ResolveCollection(ctx, group, resource)
		if err != nil {
			return Collection{}, err
		}
		if found {
			return b.ensureStoredCollection(ctx, c, isExternal, scope)
		}
		owner, owned, err := b.collectionByPartitionKey(ctx, key)
		if err != nil {
			return Collection{}, err
		}
		if !owned || (owner.Group == group && owner.Resource == resource) {
			return Collection{}, fmt.Errorf("provision collection %s/%s: catalog row missing after insert of partition key %q", group, resource, key)
		}
	}
	return Collection{}, fmt.Errorf("provision collection %s/%s: exhausted %d partition key candidates", group, resource, maxCollectionKeyCandidates)
}

func (b *pgvectorBackend) ensureStoredCollection(ctx context.Context, c Collection, isExternal bool, scope CollectionScope) (Collection, error) {
	if c.Scope != scope {
		return Collection{}, fmt.Errorf("collection %s/%s has scope %q, requested %q: %w", c.Group, c.Resource, c.Scope, scope, ErrCollectionScopeMismatch)
	}
	if c.IsExternal != isExternal {
		if isExternal {
			return Collection{}, fmt.Errorf("collection %s/%s is internal, not writable through the external API: %w", c.Group, c.Resource, ErrCollectionKindMismatch)
		}
		return Collection{}, fmt.Errorf("collection %s/%s is external, not writable through the internal API: %w", c.Group, c.Resource, ErrCollectionKindMismatch)
	}
	if err := b.ensureResourcePartition(ctx, c.PartitionKey, c.usesPostgresLexicalSearch()); err != nil {
		return Collection{}, err
	}
	return c, nil
}

// hasPartitionKey reports whether any catalog row owns the given partition
// key. Internal callers (reconciler, backfill) work in partition keys
// directly, so validateResource checks this side of the mapping.
func (b *pgvectorBackend) collectionByPartitionKey(ctx context.Context, key string) (Collection, bool, error) {
	collections, err := b.listCollections(ctx)
	if err != nil {
		return Collection{}, false, err
	}
	for _, c := range collections {
		if c.PartitionKey == key {
			return c, true, nil
		}
	}
	return Collection{}, false, nil
}

func (b *pgvectorBackend) listCollections(ctx context.Context) ([]Collection, error) {
	req := &sqlVectorCatalogListRequest{
		SQLTemplate: sqltemplate.New(b.dialect),
		Response:    &sqlVectorCatalogListResponse{},
	}
	rows, err := dbutil.Query(ctx, b.db, sqlVectorCatalogList, req)
	if err != nil {
		return nil, fmt.Errorf("list embedding collections: %w", err)
	}
	out := make([]Collection, 0, len(rows))
	for _, r := range rows {
		if err := validateCollectionScope(CollectionScope(r.Scope), r.IsExternal); err != nil {
			return nil, fmt.Errorf("collection %s/%s: %w", r.GroupName, r.Resource, err)
		}
		out = append(out, Collection{
			Group:        r.GroupName,
			Resource:     r.Resource,
			PartitionKey: r.PartitionKey,
			IsExternal:   r.IsExternal,
			Scope:        CollectionScope(r.Scope),
		})
	}
	return out, nil
}

func validateCollectionScope(scope CollectionScope, isExternal bool) error {
	if scope != ScopeTenant && scope != ScopeShared && scope != ScopeCluster {
		return fmt.Errorf("invalid collection scope %q", scope)
	}
	if scope == ScopeCluster && isExternal {
		return fmt.Errorf("cluster scope requires an internal collection")
	}
	if scope == ScopeShared && !isExternal {
		return fmt.Errorf("shared scope requires an external collection")
	}
	return nil
}

func (c Collection) usesPostgresLexicalSearch() bool {
	return c.IsExternal || c.Scope == ScopeCluster
}
