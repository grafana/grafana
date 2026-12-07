package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	authnlib "github.com/grafana/authlib/authn"
	claims "github.com/grafana/authlib/types"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed/embedder"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector/filter"
)

// maxWriteBatch caps ordinary upsert inputs and uids per delete.
const maxWriteBatch = 500

// maxSubresourceWriteBatch caps the complete desired chunk set for an entity.
const maxSubresourceWriteBatch = 2000

// maxMetadataBytes mirrors the proto contract (metadata ≤ 4 KiB JSON).
const maxMetadataBytes = 4096

// maxContentBytes keeps content's tsvector under Postgres's 1 MiB limit
// (the write path stores one per external row).
const maxContentBytes = 128 * 1024

// maxFilterValues caps total $in/$nin values in a filter. Each value expands
// to a few SQL parameters, so this keeps a filter well under Postgres's 65535
// parameter limit instead of failing as Internal at execution.
const maxFilterValues = 1000

// maxKeyFieldLen mirrors the VARCHAR(256) width of the uid and subresource
// columns — reject before spending an embedding on a row Postgres will bounce.
const maxKeyFieldLen = 256

// vectorWriteStore is the narrow slice of vector.VectorBackend the write
// service needs.
type vectorWriteStore interface {
	ResolveCollection(ctx context.Context, group, resource string) (vector.Collection, bool, error)
	EnsureCollectionWithScope(ctx context.Context, group, resource string, isExternal bool, scope vector.CollectionScope) (vector.Collection, error)
	Upsert(ctx context.Context, vectors []vector.Vector) error
	UpsertReplaceSubresources(ctx context.Context, namespace, model, resource, uid string, changed []vector.Vector, metadataOnly []vector.VectorMeta, desired []string) error
	GetSubresourceContent(ctx context.Context, namespace, model, resource, uid string) (map[string]string, string, error)
	DeleteRows(ctx context.Context, namespace, model, resource string, sel vector.DeleteSelector) (int64, bool, error)
	UpdateMetadata(ctx context.Context, namespace, resource string, f *filter.Filter, set json.RawMessage, unset []string) (int64, error)
	WithEntityLock(ctx context.Context, namespace, resource, uid string, fn func(context.Context) error) error
}

// VectorStoreServer implements resourcepb.VectorStoreServer: the write API
// for externally-pushed vector collections. Failures are gRPC status codes
// only — responses carry no ErrorResult.
type VectorStoreServer struct {
	store            vectorWriteStore
	embedder         *embedder.Embedder
	allowlist        vector.CollectionAllowlist
	allowedServices  map[string]struct{}
	sharedPublishers map[string]map[string]struct{}
	log              log.Logger
	metrics          *VectorMetrics
}

var _ resourcepb.VectorStoreServer = (*VectorStoreServer)(nil)

// NewVectorStoreServer builds the external write service. Tenant-scoped collections
// retain their optional service gate; shared collections require a dedicated
// nonempty publisher identity and store rows in the shared namespace.
func NewVectorStoreServer(store vector.VectorBackend, emb *embedder.Embedder, externalAllowlist, allowedServices []string, sharedPublishers map[string][]string, metrics *VectorMetrics) *VectorStoreServer {
	services := make(map[string]struct{}, len(allowedServices))
	for _, s := range allowedServices {
		// A stray comma in the config must not admit identity-less tokens.
		if s != "" {
			services[s] = struct{}{}
		}
	}
	shared := make(map[string]map[string]struct{}, len(sharedPublishers))
	for collection, publishers := range sharedPublishers {
		services := make(map[string]struct{}, len(publishers))
		for _, publisher := range publishers {
			if publisher != "" {
				services[publisher] = struct{}{}
			}
		}
		shared[collection] = services
	}
	// Recording sites should not have to check for nil.
	if metrics == nil {
		metrics = ProvideVectorMetrics(nil)
	}
	return &VectorStoreServer{
		store:            store,
		embedder:         emb,
		allowlist:        vector.NewCollectionAllowlist(nil, externalAllowlist),
		allowedServices:  services,
		sharedPublishers: shared,
		log:              log.New("vector-store-server"),
		metrics:          metrics,
	}
}

// observe records one RPC observation. Wrap in defer at the top of each
// handler: defer s.observe("upsert", time.Now(), &retErr).
func (s *VectorStoreServer) observe(rpc string, start time.Time, errp *error) {
	code := codes.OK
	if errp != nil && *errp != nil {
		code = status.Code(*errp)
	}
	s.metrics.WriteDuration.WithLabelValues(rpc, code.String()).Observe(time.Since(start).Seconds())
}

// countRows adds written/deleted rows for one collection.
func (s *VectorStoreServer) countRows(rpc, group, resource string, n int64) {
	if n == 0 {
		return
	}
	s.metrics.WriteRowsTotal.WithLabelValues(rpc, group, resource).Add(float64(n))
}

// writeStatusError maps a downstream failure to its gRPC status: the
// caller's dead context wins (Canceled/DeadlineExceeded), transient failures
// stay retryable, anything else is Internal. Mirrors the VectorSearch convention.
func writeStatusError(ctx context.Context, err error, msg string) error {
	switch ctx.Err() {
	case context.Canceled:
		return status.Error(codes.Canceled, msg)
	case context.DeadlineExceeded:
		return status.Error(codes.DeadlineExceeded, msg)
	}
	if retryErr := retryableEmbedError(err, msg); retryErr != nil {
		return retryErr
	}
	// A downstream error that already carries an explicitly retryable gRPC
	// code (e.g. the embedding provider's quota pressure or transient
	// outage) keeps that code so client retry policies work as documented.
	if err != nil {
		if s, ok := status.FromError(err); ok && (s.Code() == codes.ResourceExhausted || s.Code() == codes.Unavailable) {
			return status.Error(s.Code(), msg)
		}
	}
	return status.Error(codes.Internal, msg)
}

// retryableEmbedError gives a transient embedding-provider failure a retryable
// code and the provider's delay hint so clients can back off; nil otherwise.
func retryableEmbedError(err error, msg string) error {
	var retryErr *embedder.RetryableError
	if !errors.As(err, &retryErr) {
		return nil
	}
	code := codes.Unavailable
	if retryErr.Throttled {
		code = codes.ResourceExhausted
	}
	st := status.New(code, msg)
	if retryErr.RetryAfter > 0 {
		if withDelay, detailErr := st.WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(retryErr.RetryAfter)}); detailErr == nil {
			st = withDelay
		}
	}
	return st.Err()
}

// writeTarget keeps caller identity separate from the namespace used for storage.
type writeTarget struct {
	collection       vector.Collection
	group            string
	resource         string
	storageNamespace string
	shared           bool
}

// resolveWriteTarget checks the authenticated publisher and enrollment before
// validation and storage. Its scope is never derived from request namespace spelling.
func (s *VectorStoreServer) resolveWriteTarget(ctx context.Context, namespace, group, resource string) (writeTarget, error) {
	if namespace == ClusterNamespace {
		return writeTarget{}, status.Error(codes.PermissionDenied, "reserved search namespace")
	}
	if namespace == "" || group == "" || resource == "" {
		return writeTarget{}, status.Error(codes.InvalidArgument, "namespace, group and resource are required")
	}
	user, ok := claims.AuthInfoFrom(ctx)
	if !ok || user == nil {
		return writeTarget{}, status.Error(codes.Unauthenticated, "no identity in context")
	}
	if !claims.NamespaceMatches(user.GetNamespace(), namespace) {
		return writeTarget{}, status.Error(codes.PermissionDenied, "namespace mismatch")
	}
	identity := ""
	if ids := user.GetExtra()[authnlib.ServiceIdentityKey]; len(ids) > 0 {
		identity = ids[0]
	}
	key := vector.Collection{Group: group, Resource: resource, IsExternal: true}
	publishers, shared := s.sharedPublishers[group+"/"+resource]
	tenantScoped := s.allowlist.Allows(key)
	if shared && tenantScoped {
		s.log.Error("vector store: overlapping collection enrollment", "group", group, "resource", resource)
		return writeTarget{}, status.Error(codes.Internal, "invalid collection enrollment")
	}
	if shared {
		if len(publishers) == 0 {
			s.log.Error("vector store: missing shared publishers", "group", group, "resource", resource)
			return writeTarget{}, status.Error(codes.Internal, "invalid shared publisher configuration")
		}
		if _, ok := publishers[identity]; !ok {
			return writeTarget{}, status.Error(codes.PermissionDenied, "service identity not allowed to publish shared vectors")
		}
	} else if len(s.allowedServices) > 0 {
		if _, ok := s.allowedServices[identity]; !ok {
			return writeTarget{}, status.Error(codes.PermissionDenied, "service identity not allowed to write vectors")
		}
	}
	if !shared && !tenantScoped {
		return writeTarget{}, status.Errorf(codes.NotFound, "collection %s/%s not found", group, resource)
	}
	storageNamespace := namespace
	if shared {
		storageNamespace = vector.SharedNamespace
	}
	return writeTarget{group: group, resource: resource, storageNamespace: storageNamespace, shared: shared}, nil
}

// resolveWriteCollection verifies the catalog agrees with trusted enrollment.
// Only upserts may provision a missing collection.
func (s *VectorStoreServer) resolveWriteCollection(ctx context.Context, target writeTarget, provision bool) (writeTarget, error) {
	group, resource := target.group, target.resource
	scope := vector.ScopeTenant
	if target.shared {
		scope = vector.ScopeShared
	}
	var coll vector.Collection
	if provision {
		var err error
		coll, err = s.store.EnsureCollectionWithScope(ctx, group, resource, true, scope)
		if err != nil {
			if errors.Is(err, vector.ErrCollectionKindMismatch) && !target.shared {
				return writeTarget{}, status.Errorf(codes.NotFound, "collection %s/%s not found", group, resource)
			}
			s.log.Error("vector store: ensure collection", "err", err, "group", group, "resource", resource)
			return writeTarget{}, writeStatusError(ctx, err, "provision collection")
		}
	} else {
		var found bool
		var err error
		coll, found, err = s.store.ResolveCollection(ctx, group, resource)
		if err != nil {
			s.log.Error("vector store: resolve collection", "err", err, "group", group, "resource", resource)
			return writeTarget{}, writeStatusError(ctx, err, "resolve collection")
		}
		if !found {
			return writeTarget{}, status.Errorf(codes.NotFound, "collection %s/%s not found", group, resource)
		}
	}
	if !coll.IsExternal && !target.shared {
		return writeTarget{}, status.Errorf(codes.NotFound, "collection %s/%s not found", group, resource)
	}
	if !coll.IsExternal || coll.Scope != scope {
		s.log.Error("vector store: collection policy mismatch", "group", group, "resource", resource, "scope", coll.Scope, "external", coll.IsExternal)
		return writeTarget{}, status.Error(codes.Internal, "collection policy mismatch")
	}
	target.collection = coll
	return target, nil
}

// parseFilter parses, rejects an empty filter, and bounds the value count so a
// huge $in can't exceed Postgres's parameter limit at execution time.
func parseFilter(raw []byte) (*filter.Filter, error) {
	f, err := filter.Parse(raw)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid filter: %v", err)
	}
	if f == nil {
		return nil, status.Error(codes.InvalidArgument, "filter must not be empty")
	}
	if n := filter.ValueCount(f); n > maxFilterValues {
		return nil, status.Errorf(codes.InvalidArgument, "filter has too many values: %d > %d", n, maxFilterValues)
	}
	return f, nil
}

// validateMetadataObject rejects metadata that is valid JSON but not a
// top-level object. The filter dialect and metadata patches operate on object
// keys, so arrays/scalars/null could never behave per the contract.
func validateMetadataObject(raw []byte) error {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return fmt.Errorf("metadata is not valid JSON")
	}
	if _, ok := v.(map[string]any); !ok {
		return fmt.Errorf("metadata must be a JSON object")
	}
	return nil
}

// validateInputs enforces the per-input contract. When requireUID is
// non-empty (UpsertSubresources), every input's uid must be empty or equal
// to it.
func validateInputs(inputs []*resourcepb.EmbeddingInput, requireUID string, maxInputs int) error {
	if len(inputs) == 0 {
		return status.Error(codes.InvalidArgument, "inputs must not be empty")
	}
	if len(inputs) > maxInputs {
		return status.Errorf(codes.InvalidArgument, "too many inputs: %d > %d", len(inputs), maxInputs)
	}
	for i, in := range inputs {
		switch {
		case in == nil:
			return status.Errorf(codes.InvalidArgument, "inputs[%d]: empty", i)
		case requireUID == "" && in.Uid == "":
			return status.Errorf(codes.InvalidArgument, "inputs[%d]: uid is required", i)
		case utf8.RuneCountInString(in.Uid) > maxKeyFieldLen:
			return status.Errorf(codes.InvalidArgument, "inputs[%d]: uid exceeds %d chars", i, maxKeyFieldLen)
		case utf8.RuneCountInString(in.Subresource) > maxKeyFieldLen:
			return status.Errorf(codes.InvalidArgument, "inputs[%d]: subresource exceeds %d chars", i, maxKeyFieldLen)
		case utf8.RuneCountInString(in.Folder) > maxKeyFieldLen:
			return status.Errorf(codes.InvalidArgument, "inputs[%d]: folder exceeds %d chars", i, maxKeyFieldLen)
		case requireUID != "" && in.Uid != "" && in.Uid != requireUID:
			return status.Errorf(codes.InvalidArgument, "inputs[%d]: uid %q does not match request uid %q", i, in.Uid, requireUID)
		case in.Content == "":
			return status.Errorf(codes.InvalidArgument, "inputs[%d]: content is required", i)
		case len(in.Content) > maxContentBytes:
			return status.Errorf(codes.InvalidArgument, "inputs[%d]: content exceeds %d bytes", i, maxContentBytes)
		case in.Title == "":
			return status.Errorf(codes.InvalidArgument, "inputs[%d]: title is required", i)
		case len(in.Metadata) > maxMetadataBytes:
			return status.Errorf(codes.InvalidArgument, "inputs[%d]: metadata exceeds %d bytes", i, maxMetadataBytes)
		case len(in.Metadata) > 0 && validateMetadataObject(in.Metadata) != nil:
			return status.Errorf(codes.InvalidArgument, "inputs[%d]: %v", i, validateMetadataObject(in.Metadata))
		}
	}
	return nil
}

// stripContentNUL removes NUL bytes from every input's content in place.
// Postgres text columns reject them. It runs before comparison with stored
// content and embedding, so both see the same text as storage, and before the
// required-content check, so all-NUL content is rejected as empty. The size
// limit is checked on the original bytes first so a NUL can't be used to
// exceed it.
func stripContentNUL(inputs []*resourcepb.EmbeddingInput) error {
	for i, in := range inputs {
		if in == nil {
			continue
		}
		if len(in.Content) > maxContentBytes {
			return status.Errorf(codes.InvalidArgument, "inputs[%d]: content exceeds %d bytes", i, maxContentBytes)
		}
		if strings.Contains(in.Content, "\x00") {
			in.Content = strings.ReplaceAll(in.Content, "\x00", "")
		}
	}
	return nil
}

func validateSharedFolders(inputs []*resourcepb.EmbeddingInput) error {
	for _, in := range inputs {
		if in.Folder != "" {
			return status.Error(codes.InvalidArgument, "shared vectors cannot have a folder")
		}
	}
	return nil
}

// embedInputs embeds every input's content (retrieval-document task) and
// returns one Vector per input, stamped with the collection's partition key.
// Embedding is all-or-nothing per batch: a provider failure fails the call.
func (s *VectorStoreServer) embedInputs(ctx context.Context, publisherNamespace, storageNamespace string, coll vector.Collection, uid string, inputs []*resourcepb.EmbeddingInput) ([]vector.Vector, error) {
	texts := make([]string, len(inputs))
	for i, in := range inputs {
		texts[i] = in.Content
	}
	out, err := s.embedder.EmbedText(ctx, embedder.EmbedTextInput{
		Texts:     texts,
		Normalize: s.embedder.ShouldNormalize(),
		Task:      embedder.TaskRetrievalDocument,
		Tenant:    publisherNamespace,
	})
	if err != nil {
		s.log.Error("vector store: embed batch", "err", err, "group", coll.Group, "resource", coll.Resource)
		return nil, writeStatusError(ctx, err, "embed batch")
	}
	if len(out.Embeddings) != len(inputs) {
		return nil, writeStatusError(ctx, nil, fmt.Sprintf("embedder returned %d embeddings for %d inputs", len(out.Embeddings), len(inputs)))
	}
	rows := make([]vector.Vector, len(inputs))
	for i, in := range inputs {
		rowUID := in.Uid
		if rowUID == "" {
			rowUID = uid
		}
		rows[i] = vector.Vector{
			Namespace:   storageNamespace,
			Resource:    coll.PartitionKey,
			UID:         rowUID,
			Title:       in.Title,
			Subresource: in.Subresource,
			Folder:      in.Folder,
			Content:     in.Content,
			Metadata:    in.Metadata,
			Embedding:   out.Embeddings[i].Dense,
			Model:       s.embedder.Model,
		}
	}
	return rows, nil
}

func (s *VectorStoreServer) Upsert(ctx context.Context, req *resourcepb.VectorUpsertRequest) (resp *resourcepb.VectorUpsertResponse, retErr error) {
	defer s.observe("upsert", time.Now(), &retErr)

	target, err := s.resolveWriteTarget(ctx, req.Namespace, req.Group, req.Resource)
	if err != nil {
		return nil, err
	}

	if err := stripContentNUL(req.Inputs); err != nil {
		return nil, err
	}
	if err := validateInputs(req.Inputs, "", maxWriteBatch); err != nil {
		return nil, err
	}

	if target.shared {
		if err := validateSharedFolders(req.Inputs); err != nil {
			return nil, err
		}
	}
	target, err = s.resolveWriteCollection(ctx, target, true)
	if err != nil {
		return nil, err
	}
	coll := target.collection

	rows, err := s.embedInputs(ctx, req.Namespace, target.storageNamespace, coll, "", req.Inputs)
	if err != nil {
		return nil, err
	}
	if err := s.store.Upsert(ctx, rows); err != nil {
		s.log.Error("vector store: upsert", "err", err, "group", req.Group, "resource", req.Resource)
		return nil, writeStatusError(ctx, err, "upsert")
	}
	s.countRows("upsert", req.Group, req.Resource, int64(len(rows)))
	return &resourcepb.VectorUpsertResponse{Upserted: int64(len(rows))}, nil
}

func (s *VectorStoreServer) UpsertSubresources(ctx context.Context, req *resourcepb.VectorUpsertSubresourcesRequest) (resp *resourcepb.VectorUpsertSubresourcesResponse, retErr error) {
	defer s.observe("upsert_subresources", time.Now(), &retErr)

	target, err := s.resolveWriteTarget(ctx, req.Namespace, req.Group, req.Resource)
	if err != nil {
		return nil, err
	}

	if req.Uid == "" {
		return nil, status.Error(codes.InvalidArgument, "uid is required")
	}
	if utf8.RuneCountInString(req.Uid) > maxKeyFieldLen {
		return nil, status.Errorf(codes.InvalidArgument, "uid exceeds %d chars", maxKeyFieldLen)
	}
	if err := stripContentNUL(req.Inputs); err != nil {
		return nil, err
	}
	if err := validateInputs(req.Inputs, req.Uid, maxSubresourceWriteBatch); err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(req.Inputs))
	for i, in := range req.Inputs {
		if _, dup := seen[in.Subresource]; dup {
			return nil, status.Errorf(codes.InvalidArgument, "inputs[%d]: duplicate subresource %q", i, in.Subresource)
		}
		seen[in.Subresource] = struct{}{}
	}

	if target.shared {
		if err := validateSharedFolders(req.Inputs); err != nil {
			return nil, err
		}
	}
	target, err = s.resolveWriteCollection(ctx, target, true)
	if err != nil {
		return nil, err
	}
	coll := target.collection

	resp = &resourcepb.VectorUpsertSubresourcesResponse{}
	err = s.store.WithEntityLock(ctx, target.storageNamespace, coll.PartitionKey, req.Uid, func(ctx context.Context) error {
		stored, _, err := s.store.GetSubresourceContent(ctx, target.storageNamespace, s.embedder.Model, coll.PartitionKey, req.Uid)
		if err != nil {
			return writeStatusError(ctx, err, "read stored subresources")
		}

		desired := make([]string, 0, len(req.Inputs))
		toEmbed := make([]*resourcepb.EmbeddingInput, 0, len(req.Inputs))
		metadataOnly := make([]vector.VectorMeta, 0, len(req.Inputs))
		present := make(map[string]struct{}, len(req.Inputs))
		for _, in := range req.Inputs {
			desired = append(desired, in.Subresource)
			prev, ok := stored[in.Subresource]
			if ok {
				present[in.Subresource] = struct{}{}
			}
			switch {
			case !ok:
				resp.Created++
				toEmbed = append(toEmbed, in)
			case prev != in.Content:
				resp.Updated++
				toEmbed = append(toEmbed, in)
			default:
				// Content unchanged: title/folder/metadata still refresh so
				// sync markers (and folder moves) land without re-embed cost.
				metadataOnly = append(metadataOnly, vector.VectorMeta{
					Subresource: in.Subresource,
					Title:       in.Title,
					Folder:      in.Folder,
					Metadata:    in.Metadata,
				})
			}
		}
		resp.Deleted = int64(len(stored) - len(present))

		var changed []vector.Vector
		if len(toEmbed) > 0 {
			changed, err = s.embedInputs(ctx, req.Namespace, target.storageNamespace, coll, req.Uid, toEmbed)
			if err != nil {
				return err // already a status error
			}
		}
		if err := s.store.UpsertReplaceSubresources(ctx, target.storageNamespace, s.embedder.Model, coll.PartitionKey, req.Uid, changed, metadataOnly, desired); err != nil {
			s.log.Error("vector store: replace subresources", "err", err, "group", req.Group, "resource", req.Resource, "uid", req.Uid)
			return writeStatusError(ctx, err, "replace subresources")
		}
		return nil
	})
	if err != nil {
		if _, ok := status.FromError(err); ok {
			return nil, err
		}
		return nil, writeStatusError(ctx, err, "entity lock")
	}
	s.countRows("upsert_subresources", req.Group, req.Resource, resp.Created+resp.Updated+resp.Deleted)
	return resp, nil
}

// deleteAllPageSize is one Delete(delete_all) page, per the proto contract.
const deleteAllPageSize = 10000

func (s *VectorStoreServer) Delete(ctx context.Context, req *resourcepb.VectorDeleteRequest) (resp *resourcepb.VectorDeleteResponse, retErr error) {
	defer s.observe("delete", time.Now(), &retErr)

	target, err := s.resolveWriteTarget(ctx, req.Namespace, req.Group, req.Resource)
	if err != nil {
		return nil, err
	}

	// Deletes never provision: an unknown collection is NOT_FOUND.
	target, err = s.resolveWriteCollection(ctx, target, false)
	if err != nil {
		return nil, err
	}
	coll := target.collection

	// External collections have no backfill, so rows embedded under a prior
	// model would be unreachable orphans — delete across all models.
	sel := vector.DeleteSelector{AllModels: true}
	switch sl := req.Selector.(type) {
	case *resourcepb.VectorDeleteRequest_Uids:
		uids := sl.Uids.GetValues()
		if len(uids) == 0 {
			return nil, status.Error(codes.InvalidArgument, "uids must not be empty")
		}
		if len(uids) > maxWriteBatch {
			return nil, status.Errorf(codes.InvalidArgument, "too many uids: %d > %d", len(uids), maxWriteBatch)
		}
		sel.UIDs = uids
	case *resourcepb.VectorDeleteRequest_DeleteAll:
		if !sl.DeleteAll {
			return nil, status.Error(codes.InvalidArgument, "delete_all must be true when set")
		}
		sel.All = true
		sel.Limit = deleteAllPageSize
	case *resourcepb.VectorDeleteRequest_Filter:
		f, err := parseFilter(sl.Filter)
		if err != nil {
			return nil, err
		}
		sel.Filter = f
		sel.Limit = deleteAllPageSize
	default:
		return nil, status.Error(codes.InvalidArgument, "a selector is required")
	}

	deleted, hasMore, err := s.store.DeleteRows(ctx, target.storageNamespace, s.embedder.Model, coll.PartitionKey, sel)
	if err != nil {
		s.log.Error("vector store: delete rows", "err", err, "group", req.Group, "resource", req.Resource)
		return nil, writeStatusError(ctx, err, "delete rows")
	}
	s.countRows("delete", req.Group, req.Resource, deleted)
	return &resourcepb.VectorDeleteResponse{Deleted: deleted, HasMore: hasMore}, nil
}

func (s *VectorStoreServer) UpdateMetadata(ctx context.Context, req *resourcepb.VectorUpdateMetadataRequest) (resp *resourcepb.VectorUpdateMetadataResponse, retErr error) {
	defer s.observe("update_metadata", time.Now(), &retErr)

	target, err := s.resolveWriteTarget(ctx, req.Namespace, req.Group, req.Resource)
	if err != nil {
		return nil, err
	}

	f, err := parseFilter(req.Filter)
	if err != nil {
		return nil, err
	}
	if len(req.Set) == 0 && len(req.Unset) == 0 {
		return nil, status.Error(codes.InvalidArgument, "at least one of set or unset is required")
	}
	// The 4 KiB cap is checked on the incoming patch only, not the merged
	// result: it's a soft limit (search-response size), an oversized row is
	// harmless, and unbounded growth needs a caller repeatedly adding distinct
	// keys — not worth a per-row size guard that would silently skip updates.
	if len(req.Set) > 0 {
		if err := validateMetadataObject(req.Set); err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "set: %v", err)
		}
		if len(req.Set) > maxMetadataBytes {
			return nil, status.Errorf(codes.InvalidArgument, "set exceeds %d bytes", maxMetadataBytes)
		}
	}

	// Metadata updates never provision.
	target, err = s.resolveWriteCollection(ctx, target, false)
	if err != nil {
		return nil, err
	}
	coll := target.collection

	updated, err := s.store.UpdateMetadata(ctx, target.storageNamespace, coll.PartitionKey, f, req.Set, req.Unset)
	if err != nil {
		s.log.Error("vector store: update metadata", "err", err, "group", req.Group, "resource", req.Resource)
		return nil, writeStatusError(ctx, err, "update metadata")
	}
	s.countRows("update_metadata", req.Group, req.Resource, updated)
	return &resourcepb.VectorUpdateMetadataResponse{Updated: updated}, nil
}
