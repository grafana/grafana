package vector

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/grafana/grafana/pkg/storage/unified/search/vector/filter"
)

// EmbeddingDim is the fixed width of the `embedding halfvec(N)` column. Models
// that produce shorter vectors (e.g. Vertex gemini-embedding-001 at 768) are
// zero-padded up to this width on upsert; longer vectors are rejected.
//
// Zero-padding is harmless under cosine: the trailing zeros contribute nothing
// to dot products or to the L2 norm, so similarity computations are
// equivalent to running them on the un-padded native vectors.
const EmbeddingDim = 1024

// maxTitleLen is the width of the `title VARCHAR(1024)` column. Titles are
// display-only (search results), so an over-long one (e.g. a verbose
// "Dashboard — Panel" subresource title) is truncated to fit rather than
// failing the whole transactional upsert.
const maxTitleLen = 1024

// StoredTitle matches the title persisted by the vector backend.
func StoredTitle(title string) string { return truncateRunes(title, maxTitleLen) }

// VectorBackend is vector storage isolated per (namespace, model) so an HNSW
// never mixes embeddings from different vector spaces.
type VectorBackend interface {
	// ResolveCollection maps a (group, resource) pair to its
	// embedding_collections catalog entry. found=false means the pair is
	// not provisioned — callers surface NOT_FOUND.
	ResolveCollection(ctx context.Context, group, resource string) (c Collection, found bool, err error)

	// EnsureCollection uses the stored key, which may differ from its initial candidate.
	EnsureCollection(ctx context.Context, group, resource string, isExternal bool) (Collection, error)
	EnsureCollectionWithScope(ctx context.Context, group, resource string, isExternal bool, scope CollectionScope) (Collection, error)

	// Search returns top-N nearest neighbors by cosine distance. Query
	// embedding must come from the same model as stored vectors. resource
	// is the partition key (Collection.PartitionKey), not the resource
	// name callers send.
	Search(ctx context.Context, namespace, model, resource string,
		embedding []float32, limit int, filters ...SearchFilter) ([]VectorSearchResult, error)

	Upsert(ctx context.Context, vectors []Vector) error

	// UpsertReplaceSubresources upserts `changed`, rewrites title/metadata
	// for `metadataOnly` rows (no embedding change), and deletes any stored
	// subresource of (namespace, model, resource, uid) not listed in
	// `desired`, in one transaction. `changed` and `metadataOnly` are
	// disjoint subsets of `desired`. Every vector in `changed` must belong
	// to the given tuple.
	UpsertReplaceSubresources(ctx context.Context, namespace, model, resource, uid string, changed []Vector, metadataOnly []VectorMeta, desired []string) error

	// DeleteRows removes rows selected by sel within (namespace, model,
	// resource). Exactly one selector field must be set. UIDs deletes whole
	// entities (all their subresources) in one statement. All deletes
	// everything, paged by Limit — hasMore reports whether another page
	// remains. model must be non-empty.
	DeleteRows(ctx context.Context, namespace, model, resource string, sel DeleteSelector) (deleted int64, hasMore bool, err error)

	// DeleteSubresources removes specific subresources under `uid`. Empty
	// slice is a no-op. model must be non-empty.
	DeleteSubresources(ctx context.Context, namespace, model, resource, uid string, subresources []string) error

	// UpdateMetadata patches metadata on rows matching f within (namespace,
	// resource), spanning all models. set is merged (JSON object, may be
	// empty), then unset keys are removed. At least one of set/unset must be
	// non-empty. Returns the number of rows updated.
	UpdateMetadata(ctx context.Context, namespace, resource string, f *filter.Filter, set json.RawMessage, unset []string) (int64, error)

	// DeleteNamespace removes every row belonging to a namespace across all
	// resources and models, plus its cached query embeddings, rate buckets, and
	// promotion log rows. Used when a tenant is hard-deleted. Returns the number
	// of embedding rows removed. Not scoped by model/resource/uid, unlike DeleteRows.
	DeleteNamespace(ctx context.Context, namespace string) (int64, error)

	// GetSubresourceContent returns subresource → stored content and the
	// resource's stored folder ("" when no rows exist; folder is uniform
	// across a resource's rows). Callers diff content to skip re-embedding
	// unchanged rows and compare folder to catch a move, which changes the
	// authz folder but not content.
	GetSubresourceContent(ctx context.Context, namespace, model, resource, uid string) (content map[string]string, folder string, err error)
	// GetSubresourceState includes display fields so reconcilers can refresh
	// metadata without paying for another embedding.
	GetSubresourceState(ctx context.Context, namespace, model, resource, uid string) (rows map[string]SubresourceState, folder string, err error)

	// Exists reports whether any row exists for the uid. Unused in production since ContentVersion replaced it; kept for tooling/tests.
	Exists(ctx context.Context, namespace, model, resource, uid string) (bool, error)

	// CountStoredEmbeddings returns row counts per (partition key, model)
	// across every partition leaf. Postgres caches no row count, so this
	// is a full aggregate scan — callers must keep it on a slow timer.
	CountStoredEmbeddings(ctx context.Context) ([]EmbeddingCount, error)

	// ContentVersion returns MIN(content_version) across the uid's rows (a partially-updated uid counts as its oldest row); exists=false when no rows.
	ContentVersion(ctx context.Context, namespace, model, resource, uid string) (version int, exists bool, err error)

	// UpdateContentVersion stamps every row of the uid so version-stale scans stop revisiting content a version bump didn't change.
	UpdateContentVersion(ctx context.Context, namespace, model, resource, uid string, version int) error

	// UpdateFolder refreshes the authorization folder of existing rows without
	// changing their content, embedding, metadata, or content version.
	// resource is the collection's partition key.
	UpdateFolder(ctx context.Context, namespace, model, resource, uid, folder string) error

	// GetLatestRV is the reconciler checkpoint. 0 if never advanced.
	GetLatestRV(ctx context.Context) (int64, error)

	// SetLatestRV advances the reconciler checkpoint. The update is
	// monotonic — a smaller rv is silently ignored, so concurrent callers
	// can't rewind the cursor.
	SetLatestRV(ctx context.Context, rv int64) error

	// TryAcquireReconcilerLock obtains a session-level advisory lock so only
	// one reconciler runs across replicas. Same release/leak
	// semantics as TryAcquireBackfillLock; the locks use distinct names so
	// they don't contend with each other.
	TryAcquireReconcilerLock(ctx context.Context) (release func(), acquired bool, err error)

	// ListIncompleteBackfillJobs returns one row per active backfill job for
	// the given model. Filtering server-side keeps instances configured for
	// other embedder models from observing (and erroring on) jobs they don't
	// own. Operators add rows via SQL migrations; the resource embedder drains them.
	ListIncompleteBackfillJobs(ctx context.Context, model string) ([]BackfillJob, error)

	// CreateBackfillJob creates a job stamped with the builder's contentVersion; no-op if one exists for (model, resource).
	CreateBackfillJob(ctx context.Context, model, resource string, stoppingRV int64, contentVersion int) error

	// BackfillContentVersion returns the job's extractor revision, or zero if no job exists.
	BackfillContentVersion(ctx context.Context, model, resource string) (int, error)

	// ReopenStaleBackfillJobs reopens (cursor reset) the resource-specific and ''-catch-all jobs whose content_version trails version.
	ReopenStaleBackfillJobs(ctx context.Context, model, resource string, version int, stoppingRV int64) (reopened bool, err error)

	// UpdateBackfillJobCheckpoint writes the cursor + optional error after
	// each processed resource. Best-effort — race with another writer is
	// acceptable since the resource embedder is single-goroutine.
	UpdateBackfillJobCheckpoint(ctx context.Context, id int64, lastSeenKey string, lastErr string) error

	// MarkBackfillJobError stamps last_error without touching last_seen_key.
	// The error path uses this so a job that fails mid-run keeps the most
	// recent per-item checkpoint instead of rewinding to a stale snapshot.
	MarkBackfillJobError(ctx context.Context, id int64, lastErr string) error

	// CompleteBackfillJob marks the job is_complete=true.
	CompleteBackfillJob(ctx context.Context, id int64) error

	// TryAcquireBackfillLock obtains a session-level advisory lock so that
	// only one backfiller runs at a time. Returns (nil, false, nil)
	// when another pod already holds it. The release function unlocks and
	// returns the underlying connection to the pool; safe to call once.
	// On pod crash the underlying connection drops and Postgres releases
	// the lock automatically.
	TryAcquireBackfillLock(ctx context.Context) (release func(), acquired bool, err error)

	// WithEntityLock runs fn while holding a blocking session advisory lock
	// scoped to (namespace, resource, uid). It serializes the
	// read-diff-embed-write window of subresource syncs for one entity so
	// concurrent writers can't interleave stale diffs. The lock rides a
	// dedicated connection; a crash releases it automatically.
	WithEntityLock(ctx context.Context, namespace, resource, uid string, fn func(context.Context) error) error
}

// BackfillJob is one row from vector_backfill_jobs.
//
// Resource scopes the job. Empty means "every registered Builder under
// this Model"; a non-empty value targets exactly that resource. The
// backfiller iterates Builders in deterministic order, applies the
// Resource filter when set, and per-iteration uses Exists() to skip
// already-embedded items.
//
// LastSeenKey is the cursor for the currently-iterated Builder; encoded
// as JSON {"r":<resource>,"t":<continue token>} so resume picks the
// correct Builder.
type BackfillJob struct {
	ID             int64
	Model          string
	Resource       string // empty = all registered resources for this model
	StoppingRV     int64
	ContentVersion int
	LastSeenKey    string // empty when starting from the beginning
	IsComplete     bool
	LastError      string
}

// EmbeddingCount is the stored row count for one (partition key, model).
type EmbeddingCount struct {
	Resource    string
	Model       string
	Count       int64
	APIGroup    string
	APIResource string
}

// Vector is one embeddable subresource (e.g. a dashboard panel).
type Vector struct {
	Namespace       string
	Resource        string // e.g. "dashboards"
	UID             string // stable resource identifier (e.g. dashboard UID)
	Title           string // human-readable title for search results
	Subresource     string // e.g. "panel/5"
	ResourceVersion int64  // feeds the global checkpoint; not stored per-row
	Folder          string // folder UID for authz filtering
	Content         string // text that was embedded
	Metadata        json.RawMessage
	Embedding       []float32
	Model           string
	ContentVersion  int
}

// VectorMeta is a title/metadata-only rewrite of an existing row.
// UpsertReplaceSubresources applies these without touching the embedding, so
// callers keep sync markers (e.g. an embeddedAt stamp) fresh without
// re-embed cost.
type VectorMeta struct {
	Subresource string
	Title       string
	Folder      string
	Metadata    json.RawMessage
}

// SubresourceState is the stored part of a vector row used for reconciliation.
type SubresourceState struct {
	Content  string
	Title    string
	Metadata json.RawMessage
}

// DeleteSelector picks rows for DeleteRows. Exactly one of UIDs/All is set;
// a Filter field joins with the metadata filter dialect without another method.
type DeleteSelector struct {
	UIDs  []string
	All   bool
	Limit int // page size when All; 0 means defaultDeleteAllPageSize
	// Filter selects rows by metadata using the filter dialect. Paged by
	// Limit like All; exactly one of UIDs/All/Filter must be set.
	Filter *filter.Filter
	// AllModels drops the model scope: rows under every embedding model are
	// deleted. External collections use this — they have no backfill, so
	// rows from a previous model are unreachable orphans otherwise.
	AllModels bool
}

func (v *Vector) Validate() error {
	switch {
	case v.Namespace == "":
		return errors.New("namespace must not be empty")
	case v.Model == "":
		return errors.New("model must not be empty")
	case v.Resource == "":
		return errors.New("resource must not be empty")
	case v.UID == "":
		return errors.New("uid must not be empty")
	case v.Title == "":
		return errors.New("title must not be empty")
	}
	return nil
}

type VectorSearchResult struct {
	UID         string
	Title       string
	Subresource string
	Content     string
	Score       float64
	Folder      string
	Metadata    json.RawMessage
}

// SearchFilter constrains results. Field is a top-level column ("uid",
// "folder") or a JSONB metadata key. DashboardLifecycle is an independent
// predicate and is set only for the internal dashboard collection.
type SearchFilter struct {
	Field              string
	Values             []string
	DashboardLifecycle DashboardLifecycle
}

// DashboardLifecycle selects an internal dashboard lifecycle at query time.
type DashboardLifecycle string

const (
	DashboardPublished DashboardLifecycle = "published"
	DashboardDraft     DashboardLifecycle = "draft"
)
