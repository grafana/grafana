package legacypermissions

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/fullstorydev/grpchan/inprocgrpc"
	"github.com/grafana/authlib/types"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
)

type embeddedCallKey struct{}
type embeddedTransactionCallKey struct{}

// A canceled gRPC client can return before its handler exits. A caller-owned SQL
// session must not be committed, rolled back or closed while the handler uses it.
type embeddedTransactionCall struct {
	mu             sync.Mutex
	started        bool
	clientReturned bool
	done           chan struct{}
}

func (c *embeddedTransactionCall) start() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.clientReturned {
		return false
	}
	c.started = true
	return true
}

func (c *embeddedTransactionCall) wait() {
	c.mu.Lock()
	c.clientReturned = true
	started := c.started
	c.mu.Unlock()
	if started {
		<-c.done
	}
}

type embeddedClient struct {
	*legacyclient.LegacyClient
	server *embeddedServer
}

// EmbeddedLegacyCheckHandler runs the RBAC check on the private legacy channel.
type EmbeddedLegacyCheckHandler func(context.Context, *authzv1.LegacyCheckRequest) (*authzv1.LegacyCheckResponse, error)

// EmbeddedLegacyCheckClientBinder connects the private permission channel to
// the RBAC check handler after the RBAC service has been constructed.
type EmbeddedLegacyCheckClientBinder interface {
	BindEmbeddedLegacyCheck(EmbeddedLegacyCheckHandler) (legacyclient.LegacyUserPermissionsClient, error)
}

// BindEmbeddedLegacyCheck completes the private channel's legacy RPC service.
func BindEmbeddedLegacyCheck(client legacyclient.LegacyUserPermissionsClient, handler EmbeddedLegacyCheckHandler) (legacyclient.LegacyUserPermissionsClient, error) {
	embedded, ok := client.(*embeddedClient)
	if !ok {
		return nil, fmt.Errorf("embedded legacy AuthZ client is not configured")
	}

	if handler == nil {
		return nil, fmt.Errorf("embedded legacy check handler is not configured")
	}

	embedded.server.checkMu.Lock()
	defer embedded.server.checkMu.Unlock()

	if embedded.server.check != nil {
		return nil, fmt.Errorf("embedded legacy check handler is already configured")
	}
	embedded.server.check = handler

	return embedded, nil
}

func (c *embeddedClient) LegacyGetUserPermissions(ctx context.Context, caller types.AuthInfo, req legacyclient.LegacyGetUserPermissionsRequest) (legacyclient.LegacyGetUserPermissionsResponse, error) {
	if sess, ok := ctx.Value(sqlstore.ContextSessionKey{}).(*sqlstore.DBSession); ok && sess != nil {
		call := &embeddedTransactionCall{done: make(chan struct{})}
		ctx = context.WithValue(ctx, embeddedTransactionCallKey{}, call)
		defer call.wait()
	}
	return c.LegacyClient.LegacyGetUserPermissions(ctx, caller, req)
}

type embeddedStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s embeddedStream) Context() context.Context { return s.ctx }

type embeddedServer struct {
	authzv1.UnimplementedLegacyAuthzServiceServer
	loader  *Loader
	cfg     *setting.Cfg
	guard   *int
	metrics *serverMetrics
	checkMu sync.RWMutex
	check   EmbeddedLegacyCheckHandler
}

func (s *embeddedServer) LegacyCheck(ctx context.Context, req *authzv1.LegacyCheckRequest) (*authzv1.LegacyCheckResponse, error) {
	if s.guard == nil || ctx.Value(embeddedCallKey{}) != s.guard {
		return nil, status.Error(codes.PermissionDenied, "legacy check is embedded-only")
	}
	s.checkMu.RLock()
	check := s.check
	s.checkMu.RUnlock()
	if check == nil {
		return nil, status.Error(codes.Unavailable, "embedded legacy check is not configured")
	}
	return check(ctx, req)
}

// NewEmbeddedClient owns a private in-process channel. The legacy handler is
// deliberately never registered on a network server or the Check/List channel.
func NewEmbeddedClient(loader *Loader, cfg *setting.Cfg) legacyclient.LegacyUserPermissionsClient {
	return newEmbeddedClient(loader, cfg, nil)
}

func newEmbeddedClient(loader *Loader, cfg *setting.Cfg, reg prometheus.Registerer) legacyclient.LegacyUserPermissionsClient {
	guard := new(int)
	server := &embeddedServer{loader: loader, cfg: cfg, guard: guard, metrics: newMetrics(reg, "embedded")}
	channel := (&inprocgrpc.Channel{}).WithServerUnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if clientCtx := inprocgrpc.ClientContext(ctx); clientCtx != nil {
			ctx = openfeature.WithTransactionContext(ctx, openfeature.TransactionContext(clientCtx))
		}
		return handler(context.WithValue(ctx, embeddedCallKey{}, guard), req)
	}).WithServerStreamInterceptor(func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		ctx := stream.Context()
		search := info.FullMethod == authzv1.LegacyAuthzService_LegacySearchUsersPermissions_FullMethodName
		if clientCtx := inprocgrpc.ClientContext(ctx); clientCtx != nil {
			ctx = trace.ContextWithSpanContext(ctx, trace.SpanContextFromContext(clientCtx))
			// Preserve request targeting so embedded and direct loads evaluate the same flags.
			ctx = openfeature.WithTransactionContext(ctx, openfeature.TransactionContext(clientCtx))
			if shadow.IsShadow(clientCtx) {
				ctx = shadow.WithContext(ctx)
			}
			// Legacy callers can refresh before committing permission mutations.
			// Preserve their SQL session without forwarding unrelated context values.
			// Receiver renames refresh permissions after the outermost transaction commits.
			// No other caller is known to read permissions inside a transaction.
			sess, _ := clientCtx.Value(sqlstore.ContextSessionKey{}).(*sqlstore.DBSession)
			if sess != nil || search {
				call, ok := clientCtx.Value(embeddedTransactionCallKey{}).(*embeddedTransactionCall)
				if !ok || !call.start() {
					return status.Error(codes.Canceled, "embedded transaction call already returned")
				}
				defer close(call.done)
				if sess != nil {
					ctx = context.WithValue(ctx, sqlstore.ContextSessionKey{}, sess)
				}
			}
			if search {
				call, ok := clientCtx.Value(embeddedSearchCallKey{}).(*embeddedSearchCall)
				if !ok {
					return status.Error(codes.PermissionDenied, "legacy search requires an embedded call")
				}
				ctx = context.WithValue(ctx, embeddedSearchCallKey{}, call)
			}
		}
		ctx = context.WithValue(ctx, embeddedCallKey{}, guard)
		if search {
			ctx = types.WithAuthInfo(ctx, LegacySearchPermissionCaller("*"))
		} else {
			ctx = types.WithAuthInfo(ctx, LegacyPermissionCaller("*"))
		}
		return handler(srv, embeddedStream{ServerStream: stream, ctx: ctx})
	})
	authzv1.RegisterLegacyAuthzServiceServer(channel, server)
	return &embeddedClient{LegacyClient: legacyclient.NewLegacyClient(channel, legacyclient.WithLegacyTracerClientOption(tracer)), server: server}
}

func (s *embeddedServer) LegacyGetUserPermissions(req *authzv1.LegacyGetUserPermissionsRequest, stream authzv1.LegacyAuthzService_LegacyGetUserPermissionsServer) (err error) {
	started := time.Now()
	defer func() {
		result := "ok"
		if err != nil {
			result = "error"
		}
		s.metrics.observe(started, result)
	}()
	ctx := stream.Context()
	if s.guard == nil || ctx.Value(embeddedCallKey{}) != s.guard {
		return status.Error(codes.PermissionDenied, "legacy enumeration is embedded-only")
	}
	if req == nil || req.Identity == nil {
		return status.Error(codes.InvalidArgument, "legacy identity is required")
	}
	if req.GlobalOrg && req.NoOrgMembership {
		return status.Error(codes.InvalidArgument, "global org and no org membership are mutually exclusive")
	}
	ns, err := types.ParseNamespace(req.Namespace)
	if err != nil || ns.OrgID < 1 {
		return status.Error(codes.InvalidArgument, "concrete namespace required")
	}
	if s.cfg.StackID != "" {
		if req.Namespace != "stacks-"+s.cfg.StackID {
			return status.Error(codes.PermissionDenied, "namespace does not match this instance")
		}
	} else if ns.StackID != 0 {
		return status.Error(codes.PermissionDenied, "stack namespace is not configured")
	}
	namespace := req.Namespace
	if original := req.Identity.RequesterNamespace; original != nil {
		sentinelNamespace := s.cfg.StackID == "" &&
			((req.GlobalOrg && *original == types.OrgNamespaceFormatter(ac.GlobalOrgID)) ||
				(req.NoOrgMembership && *original == types.OrgNamespaceFormatter(-1)))
		if *original != "" && *original != req.Namespace && !sentinelNamespace {
			return status.Error(codes.PermissionDenied, "requester namespace does not match tenant scope")
		}
		namespace = *original
	}
	orgID := ns.OrgID
	if req.GlobalOrg {
		orgID = ac.GlobalOrgID
	} else if req.NoOrgMembership {
		orgID = -1
	}
	return s.loader.streamPermissions(ctx, req, stream, namespace, orgID)
}

func (l *Loader) streamPermissions(ctx context.Context, req *authzv1.LegacyGetUserPermissionsRequest, stream authzv1.LegacyAuthzService_LegacyGetUserPermissionsServer, namespace string, orgID int64) error {
	requester := &legacyRequester{
		SignedInUser: &user.SignedInUser{
			OrgID: orgID, OrgRole: types.RoleType(req.Identity.OrgRole), IsGrafanaAdmin: req.Identity.IsGrafanaAdmin,
			TeamIDs:        req.Identity.TeamIds, //nolint:staticcheck // The compatibility contract carries numeric RBAC memberships separately from contextual groups.
			ExternalGroups: req.Identity.GetGroups(),
		},
		identity: req.Identity, namespace: namespace,
	}
	if ns, ok := ctx.Value(remoteNamespaceKey{}).(string); ok {
		key, err := remoteIdentityCacheKey(req.Identity, ns, orgID)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}
		requester.remoteCacheKey = key
	}
	permissions, err := l.GetUserPermissions(ctx, requester, ac.Options{ReloadCache: req.ReloadCache, SkipZanzanaCache: req.SkipZanzanaCache})
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Load successfully before streaming; clients discard all chunks on error.
	const chunkSize = 1000
	for start := 0; start < len(permissions); start += chunkSize {
		end := min(start+chunkSize, len(permissions))
		// Allocate message values together instead of allocating one object per permission.
		values := make([]authzv1.LegacyUserPermission, end-start)
		chunk := &authzv1.LegacyGetUserPermissionsResponse{Permissions: make([]*authzv1.LegacyUserPermission, end-start)}
		for i, p := range permissions[start:end] {
			values[i].Action, values[i].Scope = p.Action, p.Scope
			chunk.Permissions[i] = &values[i]
		}
		if err := stream.Send(chunk); err != nil {
			return err
		}
	}
	return nil
}

// Override the identity methods used by enumeration instead of reconstructing
// roles, teams or admin state from database-backed identity caches.
type legacyRequester struct {
	*user.SignedInUser
	identity       *authzv1.LegacyPermissionIdentity
	namespace      string
	remoteCacheKey string
}

func (r *legacyRequester) GetIdentityType() types.IdentityType {
	return types.IdentityType(r.identity.Type)
}
func (r *legacyRequester) IsIdentityType(expected ...types.IdentityType) bool {
	return types.IsIdentityType(r.GetIdentityType(), expected...)
}
func (r *legacyRequester) GetIdentifier() string { return r.identity.Uid }
func (r *legacyRequester) GetUID() string {
	return types.NewTypeID(r.GetIdentityType(), r.identity.Uid)
}
func (r *legacyRequester) GetID() string {
	return types.NewTypeID(r.GetIdentityType(), strconv.FormatInt(r.identity.GetInternalId(), 10))
}
func (r *legacyRequester) GetInternalID() (int64, error) {
	if r.identity.InternalId == nil {
		return 0, identity.ErrIdentifierNotInitialized
	}
	return *r.identity.InternalId, nil
}
func (r *legacyRequester) HasUniqueId() bool    { return r.identity.HasUniqueId }
func (r *legacyRequester) GetNamespace() string { return r.namespace }
func (r *legacyRequester) GetGroups() []string  { return r.identity.Groups }
func (r *legacyRequester) GetCacheKey() string {
	if r.remoteCacheKey != "" {
		return r.remoteCacheKey
	}
	if r.identity.CacheKey != nil {
		return *r.identity.CacheKey
	}
	id := strconv.FormatInt(r.identity.GetInternalId(), 10)
	if !r.HasUniqueId() {
		id = string(r.GetOrgRole())
		if id == "" {
			id = string(types.RoleNone)
		}
	}
	return fmt.Sprintf("%d-%s-%s", r.GetOrgID(), r.GetIdentityType(), id)
}
