// SPDX-License-Identifier: AGPL-3.0-only
// Provenance-includes-location: https://github.com/kubernetes-sigs/apiserver-runtime/blob/main/pkg/experimental/storage/filepath/jsonfile_rest.go
// Provenance-includes-license: Apache-2.0
// Provenance-includes-copyright: The Kubernetes Authors.

package apistore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"reflect"
	"strconv"
	"time"

	"github.com/bwmarrin/snowflake"
	"go.opentelemetry.io/otel"
	grpcCodes "google.golang.org/grpc/codes"
	grpcStatus "google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/conversion"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/apiserver/pkg/storage"
	"k8s.io/apiserver/pkg/storage/storagebackend"
	"k8s.io/apiserver/pkg/storage/storagebackend/factory"
	clientrest "k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"

	authtypes "github.com/grafana/authlib/types"
	"github.com/grafana/dskit/backoff"
	"github.com/grafana/dskit/concurrency"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanaregistry "github.com/grafana/grafana/pkg/apiserver/registry/generic"
	secrets "github.com/grafana/grafana/pkg/storage/unified/apistore/securevalue"
	"github.com/grafana/grafana/pkg/storage/unified/apistore/versionpolicy"
	"github.com/grafana/grafana/pkg/storage/unified/resourceclient"
	"github.com/grafana/grafana/pkg/storage/unified/resourceclient/resourceutil"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

var updateRetryConfig = backoff.Config{
	MinBackoff: 10 * time.Millisecond,
	MaxBackoff: 250 * time.Millisecond,
	MaxRetries: 10,
}

var (
	_      storage.Interface = (*Storage)(nil)
	tracer                   = otel.Tracer("github.com/grafana/grafana/pkg/storage/unified/apistore")
)

type DefaultPermissionSetter = func(ctx context.Context, key *resourcepb.ResourceKey, id authtypes.AuthInfo, obj utils.GrafanaMetaAccessor) error

type DeprecatedIDState int

const (
	// The ID property will always be dropped
	DeprecatedID_None DeprecatedIDState = iota
	// The ID will always be added
	DeprecatedID_Required
	// OK if the value is sent, but not added automatically
	DeprecatedID_Optional
)

// Optional settings that apply to a single resource
type StorageOptions struct {
	// GVK identifies the kind this storage serves, including the version.
	//
	// It cannot be derived: the object generic.RESTOptionsGetter passes alongside
	// the GroupResource comes from NewFunc, whose TypeMeta is empty for every
	// typed kind, and asking the Scheme for it is a guess when one Go type is
	// registered under several versions (v1beta1 and v1 dashboards, folders).
	// So it has to be configured, and only by a caller that knows the version --
	// [RESTOptionsGetter.RegisterOptions] is keyed by GroupResource and shared by
	// every version of a resource, so options registered there must leave it
	// empty. Use [RESTOptionsGetter.WithStorageOptions] to set it.
	//
	// Left empty, the serializer receives the object's existing GVK.
	GVK schema.GroupVersionKind

	// FieldSelectorsAfterDecode keeps field selectors other than metadata.name
	// and metadata.namespace out of storage requests, so they are matched only
	// against decoded objects. Set it when the served objects are converted
	// from the stored ones: storage, and its search index, would compare the
	// stored values instead.
	FieldSelectorsAfterDecode bool

	// Serializer overrides encoding and decoding for writes, reads, lists, and watches.
	// When nil, storage decodes through the configured Kubernetes codec and encodes
	// through it unless GVK is declared, in which case writes preserve the object's GVK.
	Serializer Serializer

	// SharedStorage persists this resource in a collection shared with other API groups,
	// for example every datasource type is stored under datasource.grafana.app.
	// Unless Serializer is set, shared storage uses [JSONSerializer].
	SharedStorage *SharedStorage

	// Required to force unique constraints
	Index resourcepb.ResourceIndexClient

	// Allow writing objects with metadata.annotations[grafana.app/folder]
	EnableFolderSupport bool

	// RequireFolder rejects writes that omit the grafana.app/folder annotation
	// or use the root/general folder. Orthogonal to EnableFolderSupport:
	//   - EnableFolderSupport=false rejects writes that DO set the folder annotation.
	//   - RequireFolder=true rejects writes that DO NOT set it (or set it to root).
	// Only meaningful when EnableFolderSupport=true.
	RequireFolder bool

	// Some resources should not allow the absolute maximum (254 characters)
	MaximumNameLength int

	// How should we handle deprecated internal IDs
	DeprecatedInternalID DeprecatedIDState

	// EnableInlineBlobs accepts write-only blobs.<name>.data on the unified side.
	// Enable only for resources whose schema and legacy adapter support this input.
	EnableInlineBlobs bool

	// Process inline secure values
	SecureValues secrets.InlineSecureValueSupport

	// Temporary fix to support adding default permissions AfterCreate
	Permissions DefaultPermissionSetter

	// VersionPolicy rejects a write whose storage version outranks the group's maxAllowedVersion cap.
	// Shared across resources (set via the RESTOptionsGetter); nil disables enforcement.
	VersionPolicy *versionpolicy.VersionPolicyRegistry
}

// Storage implements storage.Interface and storage resources as JSON files on disk.
type Storage struct {
	gr           schema.GroupResource
	keyFunc      func(obj runtime.Object) (string, error)
	newFunc      func() runtime.Object
	newListFunc  func() runtime.Object
	getAttrsFunc storage.AttrFunc
	trigger      storage.IndexerFuncs
	indexers     *cache.Indexers

	store          resourceclient.ResourceClient
	getKey         func(string) (*resourcepb.ResourceKey, error)
	snowflake      *snowflake.Node    // used to enforce internal ids
	configProvider RestConfigProvider // used for provisioning

	serializer Serializer
	versioner  storage.Versioner

	// Resource options like large object support
	opts StorageOptions
}

// ErrFileNotExists means the file doesn't actually exist.
var ErrFileNotExists = fmt.Errorf("file doesn't exist")

// ErrNamespaceNotExists means the directory for the namespace doesn't actually exist.
var ErrNamespaceNotExists = errors.New("namespace does not exist")

type RestConfigProvider interface {
	GetRestConfig(context.Context) (*clientrest.Config, error)
}

// NewStorage instantiates a new Storage.
func NewStorage(
	config *storagebackend.ConfigForResource,
	store resourceclient.ResourceClient,
	keyFunc func(obj runtime.Object) (string, error),
	keyParser func(key string) (*resourcepb.ResourceKey, error),
	newFunc func() runtime.Object,
	newListFunc func() runtime.Object,
	getAttrsFunc storage.AttrFunc,
	trigger storage.IndexerFuncs,
	indexers *cache.Indexers,
	configProvider RestConfigProvider, // used for provisioning
	opts StorageOptions,
) (storage.Interface, factory.DestroyFunc, error) {
	s := &Storage{
		store:          store,
		gr:             config.GroupResource,
		keyFunc:        keyFunc,
		newFunc:        newFunc,
		newListFunc:    newListFunc,
		getAttrsFunc:   getAttrsFunc,
		trigger:        trigger,
		indexers:       indexers,
		configProvider: configProvider,

		getKey: keyParser,

		serializer: opts.Serializer,
		versioner:  &storage.APIObjectVersioner{},

		opts: opts,
	}

	if s.serializer == nil {
		s.serializer = &codecSerializer{codec: config.Codec, preserveGVK: !opts.GVK.Empty()}
	}

	// Validate the GVK
	if !opts.GVK.Empty() {
		if opts.GVK.Group == "" || opts.GVK.Version == "" || opts.GVK.Kind == "" {
			return nil, nil, fmt.Errorf("incomplete GVK for (%+v) %+v", s.gr, s.opts.GVK)
		}
		if opts.GVK.Group != s.gr.Group {
			return nil, nil, fmt.Errorf("storage group mismatch (%+v) %+v", s.gr, s.opts.GVK)
		}
	}

	if opts.DeprecatedInternalID == DeprecatedID_Required {
		node, err := snowflake.NewNode(rand.Int64N(1024))
		if err != nil {
			return nil, nil, err
		}
		s.snowflake = node
	}

	// The key parsing callback allows us to support the hardcoded paths from upstream tests
	if s.getKey == nil {
		s.getKey = func(key string) (*resourcepb.ResourceKey, error) {
			k, err := grafanaregistry.ParseKey(key)
			if err != nil {
				return nil, err
			}
			if k.Group == "" {
				return nil, apierrors.NewInternalError(fmt.Errorf("missing group in request"))
			}
			if k.Resource == "" {
				return nil, apierrors.NewInternalError(fmt.Errorf("missing resource in request"))
			}
			return &resourcepb.ResourceKey{
				Namespace: k.Namespace,
				Group:     k.Group,
				Resource:  k.Resource,
				Name:      k.Name,
			}, err
		}
	}

	if shared := opts.SharedStorage; shared != nil {
		if err := shared.validate(); err != nil {
			return nil, nil, fmt.Errorf("invalid shared storage for %s: %w", s.gr.String(), err)
		}
		parseKey := s.getKey
		s.getKey = func(key string) (*resourcepb.ResourceKey, error) {
			k, err := parseKey(key)
			if err != nil {
				return nil, err
			}
			k.Group = shared.Group
			k.Name, err = shared.storedName(k.Name)
			return k, err
		}
		// The codec cannot decode the shared group, which the scheme does not register
		inner := opts.Serializer
		if inner == nil {
			inner = JSONSerializer()
		}
		s.serializer = &sharedSerializer{
			inner:  inner,
			shared: *shared,
			served: s.gr.Group,
		}
	}

	return s, func() {}, nil
}

// CompactRevision implements storage.Interface.
// https://github.com/kubernetes/kubernetes/blob/v1.34.0/staging/src/k8s.io/apiserver/pkg/storage/interfaces.go#L278
// https://github.com/kubernetes/kubernetes/blob/v1.34.0/staging/src/k8s.io/apiserver/pkg/storage/etcd3/store.go#L204
func (s *Storage) CompactRevision() int64 {
	return 0
}

// SetKeysFunc allows to override the function used to get keys from storage.
// This allows to replace default function that fetches keys from storage with one using cache.
// https://github.com/kubernetes/kubernetes/blob/v1.34.0/staging/src/k8s.io/apiserver/pkg/storage/interfaces.go#L273
func (s *Storage) SetKeysFunc(storage.KeysFunc) {
	// noop
}

// Stats implements storage.Interface.
func (s *Storage) Stats(ctx context.Context) (storage.Stats, error) {
	return storage.Stats{}, nil
}

// statusErrorFromStorageError sanitizes unstructured gRPC failures before returning a Kubernetes status.
func statusErrorFromStorageError(err error) error {
	return resourceutil.StatusError(resourceutil.AsErrorResult(resourceutil.StatusErrorFromGRPC(err)))
}

// GetCurrentResourceVersion implements storage.Interface.
// See: https://github.com/kubernetes/kubernetes/blob/v1.34.0/staging/src/k8s.io/apiserver/pkg/storage/etcd3/store.go#L686
func (s *Storage) GetCurrentResourceVersion(ctx context.Context) (uint64, error) {
	// Although not totally accurate, this is sufficient
	return uint64(time.Now().UnixMicro()), nil
}

func (s *Storage) Versioner() storage.Versioner {
	return s.versioner
}

func (s *Storage) convertToObject(ctx context.Context, data []byte, obj runtime.Object) (runtime.Object, error) {
	ctx, span := tracer.Start(ctx, "apistore.Storage.convertToObject")
	defer span.End()
	return s.serializer.Decode(ctx, data, obj)
}

// cleanupSecretsAfterFailedPreparation deletes inline secrets a failed preparation created, but only
// when cleanupSafe reports the write definitely did not persist; otherwise they may be referenced.
func (s *Storage) cleanupSecretsAfterFailedPreparation(ctx context.Context, v objectForStorage, cleanupSafe bool, err error) error {
	if err != nil && cleanupSafe {
		return v.finish(ctx, err, s.opts.SecureValues)
	}
	return err
}

const createRollbackTimeout = 10 * time.Second

// Create adds a new object at a key unless it already exists. 'ttl' is time-to-live
// in seconds (0 means forever). If no error is returned and out is not nil, out will be
// set to the read value from database.
func (s *Storage) Create(ctx context.Context, key string, obj runtime.Object, out runtime.Object, ttl uint64) error {
	ctx, span := tracer.Start(ctx, "apistore.Storage.Create")
	defer span.End()

	rkey, err := s.getKey(key)
	if err != nil {
		return err
	}

	meta, err := utils.MetaAccessor(obj)
	if err != nil {
		return err
	}

	// Make sure we are looking at the correct namespace
	if meta.GetNamespace() == "" {
		meta.SetNamespace(rkey.Namespace) // set a missing namespace
	} else if meta.GetNamespace() != rkey.Namespace {
		return apierrors.NewBadRequest("namespace mismatch")
	}

	v, err := s.prepareObjectForStorage(ctx, obj)
	if err != nil {
		// Re-route managed resources; clean up any secrets preparation created if the write failed.
		cleanupSafe, err := s.handleManagedResourceRouting(ctx, err, resourcepb.WatchEvent_ADDED, key, obj, out)
		return s.cleanupSecretsAfterFailedPreparation(ctx, v, cleanupSafe, err)
	}
	v.raw, err = s.prepareInlineBlobs(ctx, v.raw, rkey, obj)
	if err != nil {
		return v.finish(ctx, err, s.opts.SecureValues)
	}
	req := &resourcepb.CreateRequest{
		Value: v.raw,
		Key:   rkey,
	}

	v.permissionCreator, err = afterCreatePermissionCreator(ctx, req.Key, v.grantPermissions, obj, s.opts.Permissions)
	if err != nil {
		// Nothing has been written yet, so clean up any inline secrets preparation created.
		return v.finish(ctx, err, s.opts.SecureValues)
	}

	rsp, err := s.createWithRetry(ctx, key, req)
	if err != nil {
		return v.finish(ctx, err, s.opts.SecureValues)
	}

	if _, err := s.convertToObject(ctx, req.Value, out); err != nil {
		return err
	}

	meta, err = utils.MetaAccessor(out)
	if err != nil {
		return err
	}
	meta.SetResourceVersionInt64(rsp.ResourceVersion)

	// set a timer to delete the file after ttl seconds
	if ttl > 0 {
		time.AfterFunc(time.Second*time.Duration(ttl), func() {
			if err := s.Delete(ctx, key, s.newFunc(), &storage.Preconditions{}, func(ctx context.Context, obj runtime.Object) error { return nil }, obj, storage.DeleteOptions{}); err != nil {
				panic(err)
			}
		})
	}

	if err := v.finish(ctx, nil, s.opts.SecureValues); err != nil {
		s.rollbackCreate(ctx, key, rkey, rsp.ResourceVersion, v)
		return err
	}
	return nil
}

// rollbackCreate removes an object whose default permissions could not be set. Without this,
// only admins can open the object and retrying the create fails because it already exists.
func (s *Storage) rollbackCreate(ctx context.Context, key string, rkey *resourcepb.ResourceKey, rv int64, v objectForStorage) {
	logger := logging.FromContext(ctx)

	ns, err := authtypes.ParseNamespace(rkey.Namespace)
	if err != nil {
		logger.Error("failed to roll back create", "key", key, "err", err)
		return
	}

	// Record the creator as the deleter, so they can find the object in the trash.
	actingUser, ok := identity.MetadataIdentityUIDFrom(ctx)
	if !ok {
		if info, found := authtypes.AuthInfoFrom(ctx); found {
			actingUser = info.GetUID()
		}
	}

	// The request may already be canceled, and the creator has no permission to delete the object yet.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), createRollbackTimeout)
	defer cancel()
	ctx, _ = identity.WithServiceIdentity(ctx, ns.OrgID, func(r *identity.StaticRequester) {
		r.Namespace = ns.Value
	})

	if err := s.deleteCreated(ctx, key, rkey, rv, v.ref.UID, actingUser); err != nil {
		logger.Error("failed to roll back create", "key", key, "err", err)
		return
	}

	for _, name := range v.createdSecureValues {
		if err := s.opts.SecureValues.DeleteWhenOwnedByResource(ctx, v.ref, name); err != nil {
			logger.Warn("unable to clean up new secure value", "name", name, "err", err)
		}
	}
}

// deleteCreated deletes the object with the given UID, even if it was updated after the create.
// The UID check keeps a retry from deleting a different object that reused the name.
func (s *Storage) deleteCreated(ctx context.Context, key string, rkey *resourcepb.ResourceKey, rv int64, uid types.UID, actingUser string) error {
	var lastErr error
	bo := backoff.New(ctx, updateRetryConfig)
	for bo.Ongoing() {
		_, err := s.store.Delete(ctx, &resourcepb.DeleteRequest{Key: rkey, ResourceVersion: rv, ActingUserUid: actingUser})
		if err == nil {
			return nil
		}
		if !isRetryableStorageError(err) {
			return err
		}
		lastErr = err
		bo.Wait()

		current := s.newFunc()
		if err := s.Get(ctx, key, storage.GetOptions{}, current); err != nil {
			return err
		}
		if err := (&storage.Preconditions{UID: &uid}).Check(key, current); err != nil {
			return err
		}
		meta, err := utils.MetaAccessor(current)
		if err != nil {
			return err
		}
		if rv, err = meta.GetResourceVersionInt64(); err != nil {
			return err
		}
	}
	return retriesExhausted(ctx, bo, lastErr)
}

// createWithRetry distinguishes an existing object from a temporarily busy write lease.
// A create can hit a lease conflict when another write to the same object is still in
// progress. That write might fail, so the conflict does not prove the object exists.
// An AlreadyExists reason confirms a duplicate; HTTP 409 or a Conflict reason instead
// gets a bounded retry using the same backoff as updates and deletes. AsErrorResult
// classifies the returned gRPC error, including bare Aborted as HTTP 409.
// If contention persists, return Conflict, not KeyExistsError: exhausting retries still
// does not prove the object exists. Unlike updates, a create has no stale RV to refresh.
func (s *Storage) createWithRetry(ctx context.Context, key string, req *resourcepb.CreateRequest) (*resourcepb.CreateResponse, error) {
	bo := backoff.New(ctx, updateRetryConfig)
	var lastErr error
	for bo.Ongoing() {
		rsp, err := s.store.Create(ctx, req)
		if err == nil {
			return rsp, nil
		}
		resErr := resourceutil.AsErrorResult(err)
		if resErr.Reason == string(metaV1.StatusReasonAlreadyExists) {
			return nil, storage.NewKeyExistsError(key, 0)
		}
		if resErr.Code == http.StatusConflict || resErr.Reason == string(metaV1.StatusReasonConflict) {
			lastErr = apierrors.NewConflict(schema.GroupResource{Group: req.Key.Group, Resource: req.Key.Resource}, req.Key.Name, err)
			bo.Wait()
			continue
		}
		return nil, statusErrorFromStorageError(err)
	}
	return nil, retriesExhausted(ctx, bo, lastErr)
}

// Delete removes the specified key and returns the value that existed at that spot.
// If key didn't exist, it will return NotFound storage error.
// If 'cachedExistingObject' is non-nil, it can be used as a suggestion about the
// current version of the object to avoid read operation from storage to get it.
// However, the implementations have to retry in case suggestion is stale.
func (s *Storage) Delete(
	ctx context.Context,
	key string,
	out runtime.Object,
	preconditions *storage.Preconditions,
	validateDeletion storage.ValidateObjectFunc,
	_ runtime.Object,
	opts storage.DeleteOptions,
) error {
	ctx, span := tracer.Start(ctx, "apistore.Storage.Delete")
	defer span.End()
	info, ok := authtypes.AuthInfoFrom(ctx)
	if !ok {
		return errors.New("missing auth info")
	}

	// The delete is conditional on the resource version read here, so a
	// concurrent write (e.g. a controller status update) between the read and
	// the delete produces a conflict. Callers of an unconditional delete never
	// supplied that resource version, so re-read and retry rather than
	// surfacing the conflict; explicit preconditions are re-checked against
	// the fresh read each attempt. This mirrors the upstream etcd3
	// conditionalDelete retry loop.
	k, err := s.getKey(key)
	if err != nil {
		return storage.NewKeyNotFoundError(key, 0)
	}

	// The user a service deletes on behalf of; the server records them as the deleter.
	actingUser, _ := identity.MetadataIdentityUIDFrom(ctx)

	var lastErr error
	bo := backoff.New(ctx, updateRetryConfig)
	for bo.Ongoing() {
		if err := s.Get(ctx, key, storage.GetOptions{}, out); err != nil {
			return err
		}

		cmd := &resourcepb.DeleteRequest{Key: k, ActingUserUid: actingUser}

		if preconditions != nil {
			if err := preconditions.Check(key, out); err != nil {
				return err
			}
			if preconditions.UID != nil {
				cmd.Uid = string(*preconditions.UID)
			}
		}

		if validateDeletion != nil {
			if err := validateDeletion(ctx, out); err != nil {
				return err
			}
		}

		meta, err := utils.MetaAccessor(out)
		if err != nil {
			return fmt.Errorf("unable to read object %w", err)
		}
		// Read the version before routing: the routing re-reads into out, and the
		// delete must stay conditional on the version that passed the checks above.
		resourceVersion, err := meta.GetResourceVersionInt64()
		if err != nil {
			return resourceutil.StatusError(resourceutil.AsErrorResult(err))
		}
		if err = identity.CheckManagerOnDelete(info, meta); err != nil {
			// Nothing left in git to delete, so remove the resource here rather than strand it.
			if !s.isOrphanedRepositoryRootFolder(ctx, meta) {
				_, err = s.handleManagedResourceRouting(ctx, err, resourcepb.WatchEvent_DELETED, key, out, out)
				if !errors.Is(err, errManagerGone) {
					return err
				}
			}
			logging.FromContext(ctx).Info("deleting managed resource whose repository is gone", "key", key)
		}

		cmd.ResourceVersion = resourceVersion
		rsp, err := s.store.Delete(ctx, cmd)
		if err != nil {
			// Classify before normalization so attached gRPC status details remain available.
			retryable := isRetryableStorageError(err)
			err = statusErrorFromStorageError(err)
			if retryable {
				lastErr = err
				bo.Wait()
				continue
			}
			return err
		}

		if err = handleSecureValuesDelete(ctx, s.opts.SecureValues, meta, s.ownerReference(meta)); err != nil {
			logging.FromContext(ctx).Warn("failed to delete inline secure values", "err", err)
		}

		return s.versioner.UpdateObject(out, uint64(rsp.ResourceVersion))
	}

	return retriesExhausted(ctx, bo, lastErr)
}

// This version is not yet passing the watch tests
func (s *Storage) Watch(ctx context.Context, key string, opts storage.ListOptions) (watch.Interface, error) {
	ctx, span := tracer.Start(ctx, "apistore.Storage.Watch")
	defer span.End()
	k, err := s.getKey(key)
	if err != nil {
		if apierrors.IsBadRequest(err) {
			return nil, err
		}
		return watch.NewEmptyWatch(), nil
	}

	req, predicate, err := toListRequest(k, opts, s.opts.FieldSelectorsAfterDecode)
	if err != nil {
		return nil, err
	}
	// WatchRequest has no source option and the backend streams live objects.
	if req.GetSource() == resourcepb.ListRequest_TRASH {
		return nil, apierrors.NewBadRequest("watch is not supported for trash requests")
	}
	if err := s.restrictSharedList(req); err != nil {
		return nil, err
	}

	cmd := &resourcepb.WatchRequest{
		Since:               req.ResourceVersion,
		Options:             req.Options,
		SendInitialEvents:   false,
		AllowWatchBookmarks: opts.Predicate.AllowWatchBookmarks,
	}
	if opts.SendInitialEvents != nil {
		cmd.SendInitialEvents = *opts.SendInitialEvents
	}
	ctx, cancelWatch := context.WithCancel(ctx)
	client, err := s.store.Watch(ctx, cmd)
	if err != nil {
		// if the context was canceled, just return a new empty watch.
		// gRPC clients report a done context as a status code, not the context error.
		cancelWatch()
		code := grpcStatus.Code(err)
		if code == grpcCodes.Canceled || code == grpcCodes.DeadlineExceeded ||
			errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) {
			return watch.NewEmptyWatch(), nil
		}

		return nil, statusErrorFromStorageError(err)
	}

	reporter := apierrors.NewClientErrorReporter(500, "WATCH", "")
	decoder := newStreamDecoder(client, s.newFunc, predicate, s.serializer, cancelWatch, cmd.SendInitialEvents)

	return watch.NewStreamWatcher(decoder, reporter), nil
}

// Get unmarshals object found at key into objPtr. On a not found error, will either
// return a zero object of the requested type, or an error, depending on 'opts.ignoreNotFound'.
// Treats empty responses and nil response nodes exactly like a not found error.
// The returned contents may be delayed, but it is guaranteed that they will
// match 'opts.ResourceVersion' according 'opts.ResourceVersionMatch'.
func (s *Storage) Get(ctx context.Context, key string, opts storage.GetOptions, objPtr runtime.Object) error {
	ctx, span := tracer.Start(ctx, "apistore.Storage.Get")
	defer span.End()
	var err error
	req := &resourcepb.ReadRequest{}
	req.Key, err = s.getKey(key)
	if err != nil {
		if opts.IgnoreNotFound {
			return runtime.SetZeroValue(objPtr)
		}
		return storage.NewKeyNotFoundError(key, 0)
	}

	if opts.ResourceVersion != "" {
		req.ResourceVersion, err = strconv.ParseInt(opts.ResourceVersion, 10, 64)
		if err != nil {
			return err
		}
	}

	rsp, err := s.store.Read(ctx, req)
	if err != nil {
		resErr := resourceutil.AsErrorResult(err)
		if resErr.Code == http.StatusNotFound {
			if opts.IgnoreNotFound {
				return runtime.SetZeroValue(objPtr)
			}
			return storage.NewKeyNotFoundError(key, req.ResourceVersion)
		}
		return statusErrorFromStorageError(err)
	}

	_, err = s.convertToObject(ctx, rsp.Value, objPtr)
	if errors.Is(err, errSharedMismatch) {
		if opts.IgnoreNotFound {
			return runtime.SetZeroValue(objPtr)
		}
		return storage.NewKeyNotFoundError(key, req.ResourceVersion)
	}
	if err != nil {
		return err
	}
	return s.versioner.UpdateObject(objPtr, uint64(rsp.ResourceVersion))
}

// GetList unmarshalls objects found at key into a *List api object (an object
// that satisfies runtime.IsList definition).
// If 'opts.Recursive' is false, 'key' is used as an exact match. If `opts.Recursive'
// is true, 'key' is used as a prefix.
// The returned contents may be delayed, but it is guaranteed that they will
// match 'opts.ResourceVersion' according 'opts.ResourceVersionMatch'.
func (s *Storage) GetList(ctx context.Context, key string, opts storage.ListOptions, listObj runtime.Object) error {
	ctx, span := tracer.Start(ctx, "apistore.Storage.GetList")
	defer span.End()
	k, err := s.getKey(key)
	if err != nil {
		return err
	}

	req, predicate, err := toListRequest(k, opts, s.opts.FieldSelectorsAfterDecode)
	if err != nil {
		return err
	}
	if err := s.restrictSharedList(req); err != nil {
		return err
	}

	rsp, err := s.store.List(ctx, req)
	if err != nil {
		return statusErrorFromStorageError(err)
	}

	if err := s.validateMinimumResourceVersion(opts.ResourceVersion, uint64(rsp.ResourceVersion)); err != nil {
		return err
	}

	listPtr, err := meta.GetItemsPtr(listObj)
	if err != nil {
		return err
	}
	v, err := conversion.EnforcePtr(listPtr)
	if err != nil {
		return err
	}

	if v.IsNil() {
		v.Set(reflect.MakeSlice(v.Type(), 0, len(rsp.Items)))
	}

	// Pre-allocate results slice to preserve order and avoid race conditions.
	// Each goroutine writes to its own index, no mutex needed.
	type resultSlot struct {
		obj          runtime.Object
		shouldAppend bool
	}
	results := make([]resultSlot, len(rsp.Items))

	if decoder, ok := s.serializer.(BatchDecoder); ok {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(rsp.Items) > 0 {
			data := make([][]byte, len(rsp.Items))
			for i, item := range rsp.Items {
				data[i] = item.Value
			}
			objects, err := decoder.DecodeBatch(ctx, data)
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if len(objects) != len(data) {
				return fmt.Errorf("batch decoder returned %d objects, expected %d", len(objects), len(data))
			}
			for idx, obj := range objects {
				if obj == nil {
					return fmt.Errorf("batch decoder returned nil object at index %d", idx)
				}
				obj, appendItem, err := s.processDecodedItem(obj, rsp.Items[idx].ResourceVersion, opts, predicate)
				if err != nil {
					return err
				}
				results[idx] = resultSlot{obj: obj, shouldAppend: appendItem}
			}
		}
	} else {
		// Concurrently process items as some may be large and take a while to process.
		err = concurrency.ForEachJob(ctx, len(rsp.Items), 10, func(ctx context.Context, idx int) error {
			item := rsp.Items[idx]
			obj, shouldAppend, err := s.processItem(ctx, item, opts, predicate)
			if err != nil {
				return err
			}
			if shouldAppend {
				results[idx] = resultSlot{obj: obj, shouldAppend: true}
			}
			return nil
		})
	}
	if err != nil {
		return err
	}

	for _, r := range results {
		if r.shouldAppend {
			v.Set(reflect.Append(v, reflect.ValueOf(r.obj).Elem()))
		}
	}

	var remainingItems *int64
	// Storage counts may include objects excluded by the decoded predicate.
	if rsp.RemainingItemCount > 0 && predicate.Empty() {
		remainingItems = &rsp.RemainingItemCount
	}
	if err := s.versioner.UpdateList(listObj, uint64(rsp.ResourceVersion), rsp.NextPageToken, remainingItems); err != nil {
		return err
	}
	return nil
}

// processItem converts a raw item from the response, updates its version,
// checks resource version matching, and applies predicates.
// Returns the processed object, whether it should be appended to results, and any error.
func (s *Storage) processItem(ctx context.Context, item *resourcepb.ResourceWrapper, opts storage.ListOptions, predicate storage.SelectionPredicate) (runtime.Object, bool, error) {
	_, span := tracer.Start(ctx, "apistore.Storage.processItem")
	defer span.End()

	obj, err := s.convertToObject(ctx, item.Value, s.newFunc())
	if errors.Is(err, errSharedMismatch) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return s.processDecodedItem(obj, item.ResourceVersion, opts, predicate)
}

func (s *Storage) processDecodedItem(obj runtime.Object, resourceVersion int64, opts storage.ListOptions, predicate storage.SelectionPredicate) (runtime.Object, bool, error) {
	if declared := s.opts.GVK; !declared.Empty() {
		gvk := obj.GetObjectKind().GroupVersionKind()
		if gvk.Group == declared.Group {
			obj.GetObjectKind().SetGroupVersionKind(declared.GroupVersion().WithKind(gvk.Kind))
		}
	}

	if err := s.versioner.UpdateObject(obj, uint64(resourceVersion)); err != nil {
		return nil, false, err
	}

	// Skip items that don't match the exact resource version if specified
	if opts.ResourceVersionMatch == metaV1.ResourceVersionMatchExact {
		currentVersion, err := s.versioner.ObjectResourceVersion(obj)
		if err != nil {
			return nil, false, err
		}
		expectedRV, err := s.versioner.ParseResourceVersion(opts.ResourceVersion)
		if err != nil {
			return nil, false, err
		}
		if currentVersion != expectedRV {
			return nil, false, nil
		}
	}

	// Apply predicate filtering
	ok, err := predicate.Matches(obj)
	if err != nil || !ok {
		return nil, false, nil
	}

	return obj, true, nil
}

// GuaranteedUpdate keeps calling 'tryUpdate()' to update key 'key' (of type 'destination')
// retrying the update until success if there is index conflict.
// Note that object passed to tryUpdate may change across invocations of tryUpdate() if
// other writers are simultaneously updating it, so tryUpdate() needs to take into account
// the current contents of the object when deciding how the update object should look.
// If the key doesn't exist, it will return NotFound storage error if ignoreNotFound=false
// else `destination` will be set to the zero value of it's type.
// If the eventual successful invocation of `tryUpdate` returns an output with the same serialized
// contents as the input, it won't perform any update, but instead set `destination` to an object with those
// contents.
// If 'cachedExistingObject' is non-nil, it can be used as a suggestion about the
// current version of the object to avoid read operation from storage to get it.
// However, the implementations have to retry in case suggestion is stale.
// nolint:gocyclo
func (s *Storage) GuaranteedUpdate(
	ctx context.Context,
	key string,
	destination runtime.Object,
	ignoreNotFound bool,
	preconditions *storage.Preconditions,
	tryUpdate storage.UpdateFunc,
	cachedExistingObject runtime.Object,
) error {
	ctx, span := tracer.Start(ctx, "apistore.Storage.GuaranteedUpdate")
	defer span.End()
	var (
		res         storage.ResponseMeta
		updatedObj  runtime.Object
		existingObj runtime.Object
		err         error
	)
	req := &resourcepb.UpdateRequest{}
	req.Key, err = s.getKey(key)
	if err != nil {
		return err
	}
	// NOTE: by default, the RV will **not** be set in the preconditions (it is removed here: https://github.com/kubernetes/kubernetes/blob/v1.34.1/staging/src/k8s.io/apiserver/pkg/registry/rest/update.go#L187)
	// instead, the RV check is done with the object from the request itself.
	//
	// the object from the request is retrieved in the tryUpdate function (we use the generic k8s store one). this function calls the UpdateObject function here: https://github.com/kubernetes/kubernetes/blob/v1.34.1/staging/src/k8s.io/apiserver/pkg/registry/generic/registry/store.go#L653
	// and that will run a series of transformations: https://github.com/kubernetes/kubernetes/blob/v1.34.1/staging/src/k8s.io/apiserver/pkg/registry/rest/update.go#L219
	//
	// the specific transformations it runs depends on what type of update it is.
	// for patch, the transformers are set here and use the patchBytes from the request: https://github.com/kubernetes/kubernetes/blob/v1.34.1/staging/src/k8s.io/apiserver/pkg/endpoints/handlers/patch.go#L697
	// for put, it uses the object from the request here: https://github.com/kubernetes/kubernetes/blob/v1.34.1/staging/src/k8s.io/apiserver/pkg/endpoints/handlers/update.go#L163
	//
	// after those transformations, the RV will then be on the object so that the RV check can properly be done here: https://github.com/kubernetes/kubernetes/blob/v1.34.1/staging/src/k8s.io/apiserver/pkg/registry/generic/registry/store.go#L662
	// it will be compared to the current object that we pass in below from storage.
	if preconditions != nil && preconditions.ResourceVersion != nil {
		req.ResourceVersion, err = strconv.ParseInt(*preconditions.ResourceVersion, 10, 64)
		if err != nil {
			return err
		}
	}

	var lastErr error
	bo := backoff.New(ctx, updateRetryConfig)
	for bo.Ongoing() {
		// Read the latest value
		readResponse, err := s.store.Read(ctx, &resourcepb.ReadRequest{Key: req.Key})
		if err != nil {
			resErr := resourceutil.AsErrorResult(err)
			if resErr.Code != http.StatusNotFound {
				return statusErrorFromStorageError(err)
			}
			if !ignoreNotFound {
				return apierrors.NewNotFound(s.gr, req.Key.Name)
			}
			// A NotFound reported as a transport error leaves readResponse nil, so
			// substitute an empty response and let the upsert path below handle it.
			readResponse = &resourcepb.ReadResponse{}
		}

		// Upsert?  (create because it does not already exist)
		if len(readResponse.Value) == 0 {
			if !ignoreNotFound {
				return apierrors.NewNotFound(s.gr, req.Key.Name)
			}

			updatedObj, _, err = tryUpdate(s.newFunc(), res)
			if err != nil {
				return err
			}

			// A write that carries a resourceVersion is a conditional (optimistic
			// concurrency) update, not a create. Reaching here means the object was
			// deleted between the caller's read and this write, so the precondition can
			// never hold. Report a Conflict so the caller re-reads and retries, rather
			// than resurrecting the object or failing downstream with the opaque
			// "resourceVersion should not be set on objects to be created" create error.
			// Unconditional writes (no resourceVersion) still upsert as before.
			if m, merr := utils.MetaAccessor(updatedObj); merr == nil && m.GetResourceVersion() != "" {
				return apierrors.NewConflict(s.gr, req.Key.Name, errors.New("the object was deleted"))
			}
			return s.Create(ctx, key, updatedObj, destination, 0)
		}

		existingObj, err = s.convertToObject(ctx, readResponse.Value, s.newFunc())
		if errors.Is(err, errSharedMismatch) {
			// The name is taken by another group in the shared collection
			if ignoreNotFound {
				return apierrors.NewAlreadyExists(s.gr, req.Key.Name)
			}
			return apierrors.NewNotFound(s.gr, req.Key.Name)
		}
		if err != nil {
			return err
		}

		existing, err := utils.MetaAccessor(existingObj)
		if err != nil {
			return err
		}
		existing.SetResourceVersionInt64(readResponse.ResourceVersion)
		res.ResourceVersion = uint64(readResponse.ResourceVersion)

		if err := preconditions.Check(key, existingObj); err != nil {
			return err
		}

		updatedObj, _, err = tryUpdate(existingObj, res)
		if err != nil {
			return err
		}

		v, err := s.prepareObjectForUpdate(ctx, updatedObj, existingObj)
		if err != nil {
			// Re-route managed resources; clean up any secrets preparation created if the write failed.
			cleanupSafe, err := s.handleManagedResourceRouting(ctx, err, resourcepb.WatchEvent_MODIFIED, key, updatedObj, destination)
			return s.cleanupSecretsAfterFailedPreparation(ctx, v, cleanupSafe, err)
		}

		v.raw, err = s.prepareInlineBlobs(ctx, v.raw, req.Key, updatedObj)
		if err != nil {
			return v.finish(ctx, err, s.opts.SecureValues)
		}
		req.Value = v.raw
		req.ResourceVersion = readResponse.ResourceVersion
		updateResponse, err := s.store.Update(ctx, req) // Also does RBAC check
		if err != nil {
			// Classify before normalization so attached gRPC status details remain available.
			retryable := isRetryableStorageError(err)
			err = statusErrorFromStorageError(err)
			if retryable {
				// Delete the secure values this attempt created; the next attempt recreates them.
				// finish only echoes the conflict back and logs any cleanup failure itself, so we
				// discard its return and retry instead of surfacing it.
				_ = v.finish(ctx, err, s.opts.SecureValues)
				lastErr = err
				bo.Wait()
				continue
			}
		}
		// Cleanup secure values
		if err = v.finish(ctx, err, s.opts.SecureValues); err != nil {
			return err
		}

		if _, err := s.convertToObject(ctx, req.Value, destination); err != nil {
			return err
		}

		if updateResponse.ResourceVersion > 0 {
			rv := uint64(updateResponse.ResourceVersion)
			if err := s.versioner.UpdateObject(destination, rv); err != nil {
				return err
			}
		}
		return nil
	}

	return retriesExhausted(ctx, bo, lastErr)
}

func isRetryableStorageError(err error) bool {
	return resourceutil.IsConflict(err)
}

func retriesExhausted(ctx context.Context, bo *backoff.Backoff, lastErr error) error {
	if ctx.Err() == nil && lastErr != nil {
		return lastErr
	}
	return bo.ErrCause()
}

// Added in k8s 1.35
// See: https://github.com/kubernetes/kubernetes/blob/v1.35.0/staging/src/k8s.io/apiserver/pkg/storage/etcd3/store.go#L668
func (s *Storage) EnableResourceSizeEstimation(getKeys storage.KeysFunc) error {
	if getKeys == nil {
		return errors.New("KeysFunc cannot be nil")
	}
	return nil
}

// RequestWatchProgress requests the a watch stream progress status be sent in the
// watch response stream as soon as possible.
// Used for monitor watch progress even if watching resources with no changes.
//
// If watch is lagging, progress status might:
// * be pointing to stale resource version. Use etcd KV request to get linearizable resource version.
// * not be delivered at all. It's recommended to poll request progress periodically.
//
// Note: Only watches with matching context grpc metadata will be notified.
// https://github.com/kubernetes/kubernetes/blob/9325a57125e8502941d1b0c7379c4bb80a678d5c/vendor/go.etcd.io/etcd/client/v3/watch.go#L1037-L1042
//
// TODO: Remove when storage.Interface will be separate from etc3.store.
// Deprecated: Added temporarily to simplify exposing RequestProgress for watch cache.
func (s *Storage) RequestWatchProgress(_ context.Context) error {
	return nil
}

// ReadinessCheck checks if the storage is ready for accepting requests.
// TODO: Implement readiness check.
func (s *Storage) ReadinessCheck() error {
	return nil
}

// validateMinimumResourceVersion returns a 'too large resource' version error when the provided minimumResourceVersion is
// greater than the most recent actualRevision available from storage.
func (s *Storage) validateMinimumResourceVersion(minimumResourceVersion string, actualRevision uint64) error {
	if minimumResourceVersion == "" {
		return nil
	}
	minimumRV, err := s.versioner.ParseResourceVersion(minimumResourceVersion)
	if err != nil {
		return apierrors.NewBadRequest(fmt.Sprintf("invalid resource version: %v", err))
	}

	// Normalize both to microsecond format for cross-format comparison.
	// RVs may be in either snowflake or microsecond format depending
	// on which backend produced them.
	rvMin := int64(minimumRV)
	if !resourceutil.IsSnowflake(rvMin) {
		rvMin = resourceutil.SnowflakeFromRV(rvMin)
	}
	rvActual := int64(actualRevision)
	if !resourceutil.IsSnowflake(rvActual) {
		rvActual = resourceutil.SnowflakeFromRV(rvActual)
	}

	// Enforce the storage.Interface guarantee that the resource version of the returned data
	// "will be at least 'resourceVersion'".
	if rvMin > rvActual {
		// NOTE, the etcd3 flavor throws a 504 using storage.NewTooLargeResourceVersionError
		// We are throwing a 400 because this is a client error rather than a server error in our case.
		return apierrors.NewBadRequest(
			fmt.Sprintf("too large resource version: %d (current %d)", rvMin, rvActual),
		)
	}
	return nil
}
