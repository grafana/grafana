package legacypermissions

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	authzlib "github.com/grafana/authlib/authz"
	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"k8s.io/apiserver/pkg/endpoints/request"

	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
)

type remoteNamespaceKey struct{}

// RemoteServer uses the host service's authenticated gRPC context.
type RemoteServer struct {
	loader  *Loader
	metrics *serverMetrics
	tracer  tracing.Tracer
}

func NewRemoteServer(loader *Loader, reg prometheus.Registerer, tracer tracing.Tracer) *RemoteServer {
	return &RemoteServer{loader: loader, metrics: newMetrics(reg, "remote"), tracer: tracer}
}

func (s *RemoteServer) LegacyGetUserPermissions(req *authzv1.LegacyGetUserPermissionsRequest, stream authzv1.LegacyAuthzService_LegacyGetUserPermissionsServer) (err error) {
	started := time.Now()
	defer func() {
		result := "ok"
		if err != nil {
			result = "error"
		}
		s.metrics.observe(started, result)
	}()
	ctx, span := s.tracer.Start(stream.Context(), "authz.legacypermissions.remote.LegacyGetUserPermissions")
	defer func() { endPermissionSpan(span, err) }()
	span.SetAttributes(
		attribute.String("namespace", req.GetNamespace()),
		attribute.String("requester_namespace", req.GetIdentity().GetRequesterNamespace()),
		attribute.String("identity.type", req.GetIdentity().GetType()),
		attribute.Bool("global_org", req.GetGlobalOrg()),
		attribute.Bool("no_org_membership", req.GetNoOrgMembership()),
	)
	ns, onBehalfOf, err := authorizeRemoteRequest(ctx, req)
	if err != nil {
		return err
	}
	ctx = request.WithNamespace(ctx, req.Namespace)
	ctx = context.WithValue(ctx, remoteNamespaceKey{}, req.Namespace)
	orgID := ns.OrgID
	if req.GlobalOrg {
		orgID = ac.GlobalOrgID
	} else if req.NoOrgMembership {
		orgID = -1
	}
	resolutionNamespace := req.Namespace
	if original := req.Identity.RequesterNamespace; original != nil {
		resolutionNamespace = *original
	}
	subject := req.Identity
	if onBehalfOf != nil {
		subject = delegatedSubject(req.Identity, onBehalfOf)
	}
	identity, err := s.loadIdentity(ctx, ns, subject, orgID)
	if err != nil {
		return err
	}
	identity.RequesterNamespace = &resolutionNamespace
	req = proto.Clone(req).(*authzv1.LegacyGetUserPermissionsRequest)
	req.Identity = identity
	return s.loader.streamPermissions(ctx, req, stream, resolutionNamespace, orgID)
}

// authorizeRemoteRequest returns the tenant namespace. For a call on behalf of
// a user, it also returns the caller; for a service call, the caller is nil.
func authorizeRemoteRequest(ctx context.Context, req *authzv1.LegacyGetUserPermissionsRequest) (types.NamespaceInfo, types.AuthInfo, error) {
	ns, caller, serviceCall, err := authorizeRemoteCaller(ctx, req)
	if err != nil || serviceCall {
		return ns, nil, err
	}
	// The request body names the target identity. A call on behalf of a user can
	// load only the permissions of the identity in its ID token.
	id := req.Identity
	if req.GlobalOrg || req.NoOrgMembership {
		return types.NamespaceInfo{}, nil, status.Errorf(codes.PermissionDenied,
			"a call on behalf of a user requires an organization (global_org=%t, no_org_membership=%t)", req.GlobalOrg, req.NoOrgMembership)
	}
	if id.Type != string(caller.GetIdentityType()) {
		return types.NamespaceInfo{}, nil, status.Errorf(codes.PermissionDenied, "identity type %q does not match the caller type %q", id.Type, caller.GetIdentityType())
	}
	// Anonymous and render identities have one identity for each tenant. The server
	// sets their UID.
	if !types.IsIdentityType(caller.GetIdentityType(), types.TypeAnonymous, types.TypeRenderService) && id.Uid != caller.GetIdentifier() {
		return types.NamespaceInfo{}, nil, status.Errorf(codes.PermissionDenied, "identity UID %q does not match the caller", id.Uid)
	}
	return ns, caller, nil
}

// authorizeRemoteCaller checks the grant, the namespace, and the identity fields.
func authorizeRemoteCaller(ctx context.Context, req *authzv1.LegacyGetUserPermissionsRequest) (_ types.NamespaceInfo, _ types.AuthInfo, serviceCall bool, _ error) {
	caller, ok := types.AuthInfoFrom(ctx)
	if !ok {
		return types.NamespaceInfo{}, nil, false, status.Error(codes.Unauthenticated, "authenticated caller required")
	}
	// A service call needs the grant in the token permissions. A call on behalf of
	// a user needs it in the delegated permissions.
	permission := authzlib.CheckServicePermissions(caller, "authz.grafana.app", "userpermissions", "", "get")
	trace.SpanFromContext(ctx).SetAttributes(attribute.Bool("caller.service_call", permission.ServiceCall))
	if !permission.Allowed {
		return types.NamespaceInfo{}, nil, false, status.Error(codes.PermissionDenied, "user permissions request denied")
	}
	if req == nil || req.Identity == nil {
		return types.NamespaceInfo{}, nil, false, status.Error(codes.InvalidArgument, "legacy identity is required")
	}
	ns, err := types.ParseNamespace(req.Namespace)
	if err != nil {
		return types.NamespaceInfo{}, nil, false, status.Errorf(codes.InvalidArgument, "invalid namespace %q: %v", req.Namespace, err)
	}
	if ns.OrgID < 1 || req.Namespace == "" || req.Namespace == "*" {
		return types.NamespaceInfo{}, nil, false, status.Errorf(codes.InvalidArgument, "concrete namespace required, got %q", req.Namespace)
	}
	if !types.NamespaceMatches(caller.GetNamespace(), req.Namespace) {
		return types.NamespaceInfo{}, nil, false, status.Error(codes.PermissionDenied, "namespace does not match")
	}
	if req.GlobalOrg && req.NoOrgMembership {
		return types.NamespaceInfo{}, nil, false, status.Error(codes.InvalidArgument, "global org and no org membership are mutually exclusive")
	}
	original := req.Identity.GetRequesterNamespace()
	sentinel := ns.StackID == 0 &&
		((req.GlobalOrg && original == types.OrgNamespaceFormatter(ac.GlobalOrgID)) ||
			(req.NoOrgMembership && original == types.OrgNamespaceFormatter(ac.NoOrgID)))
	trace.SpanFromContext(ctx).SetAttributes(attribute.Bool("requester_namespace.sentinel", sentinel))
	if original != "" && original != req.Namespace && !sentinel {
		return types.NamespaceInfo{}, nil, false, status.Errorf(codes.PermissionDenied,
			"requester namespace %q does not match tenant namespace %q (global_org=%t, no_org_membership=%t)",
			original, req.Namespace, req.GlobalOrg, req.NoOrgMembership)
	}
	id := req.Identity
	switch types.IdentityType(id.Type) {
	case types.TypeUser, types.TypeServiceAccount:
		if id.Uid == "" {
			return types.NamespaceInfo{}, nil, false, status.Error(codes.InvalidArgument, "user identity requires UID")
		}
	case types.TypeAnonymous:
	case types.TypeRenderService:
		// LegacyCheck evaluates render service identities only inside an organization.
		if req.GlobalOrg || req.NoOrgMembership {
			return types.NamespaceInfo{}, nil, false, status.Errorf(codes.InvalidArgument,
				"render service identity requires an organization (global_org=%t, no_org_membership=%t)", req.GlobalOrg, req.NoOrgMembership)
		}
	default:
		return types.NamespaceInfo{}, nil, false, status.Error(codes.InvalidArgument, "unsupported legacy identity type")
	}
	return ns, caller, permission.ServiceCall, nil
}

// delegatedSubject replaces the request claims that a call on behalf of a user
// cannot choose. The server looks up users by UID only: a numeric UID must not
// select another user's internal ID. Contextual groups come from the ID token.
func delegatedSubject(requested *authzv1.LegacyPermissionIdentity, caller types.AuthInfo) *authzv1.LegacyPermissionIdentity {
	subject := proto.Clone(requested).(*authzv1.LegacyPermissionIdentity)
	subject.InternalId = nil
	subject.Groups = slices.Clone(caller.GetGroups())
	return subject
}

func tenantCacheKey(ctx context.Context, key string) string {
	if ns, ok := ctx.Value(remoteNamespaceKey{}).(string); ok {
		return fmt.Sprintf("legacy-remote:%q:%s", ns, key)
	}
	return key
}

// remoteIdentityClaims holds the claims that can change remote enumeration results.
type remoteIdentityClaims struct {
	Namespace           string   `json:"namespace"`
	ResolutionNamespace string   `json:"resolutionNamespace"`
	OrgID               int64    `json:"orgId"`
	Type                string   `json:"type"`
	UID                 string   `json:"uid"`
	Role                string   `json:"role"`
	InternalID          int64    `json:"internalId"`
	Admin               bool     `json:"admin"`
	Unique              bool     `json:"unique"`
	Teams               []int64  `json:"teams"`
	Groups              []string `json:"groups"`
}

func remoteIdentityCacheKey(id *authzv1.LegacyPermissionIdentity, namespace string, orgID int64) (string, error) {
	// Ignore caller-selected cache keys. Include claims that can affect nested resolvers.
	data, err := json.Marshal(remoteIdentityClaims{
		Namespace:           namespace,
		ResolutionNamespace: id.GetRequesterNamespace(),
		OrgID:               orgID,
		Type:                id.Type,
		UID:                 id.Uid,
		Role:                id.OrgRole,
		InternalID:          id.GetInternalId(),
		Admin:               id.IsGrafanaAdmin,
		Unique:              id.HasUniqueId,
		Teams:               id.TeamIds,
		Groups:              id.Groups,
	})
	if err != nil {
		return "", fmt.Errorf("encode remote identity cache key: %w", err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}
