package rbac

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/fullstorydev/grpchan/inprocgrpc"
	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/shadow"
	"github.com/grafana/grafana/pkg/services/authn"
	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/sqlstore"
)

type embeddedLegacyCheckServer struct {
	authzv1.UnimplementedLegacyAuthzServiceServer
	service *Service
}

// RegisterEmbeddedLegacyCheckServer permits internal identity assertions only on
// an in-process channel. Ordinary Service registration rejects these assertions.
func RegisterEmbeddedLegacyCheckServer(channel *inprocgrpc.Channel, service *Service) error {
	authzv1.RegisterLegacyAuthzServiceServer(channel, &embeddedLegacyCheckServer{
		service: service,
	})
	return nil
}

// NewEmbeddedLegacyCheckHandler preserves in-process identity and resolver handling.
func NewEmbeddedLegacyCheckHandler(service *Service) func(context.Context, *authzv1.LegacyCheckRequest) (*authzv1.LegacyCheckResponse, error) {
	return (&embeddedLegacyCheckServer{service: service}).LegacyCheck
}

func (s *embeddedLegacyCheckServer) LegacyCheck(ctx context.Context, req *authzv1.LegacyCheckRequest) (*authzv1.LegacyCheckResponse, error) {
	ctx = s.withLegacyResolverCredentials(ctx)
	if shadow.IsShadow(inprocgrpc.ClientContext(ctx)) {
		ctx = shadow.WithContext(ctx)
		return s.service.withLegacyCheckInstrumentation(ctx, req, s.legacyShadowCheck)
	}

	return s.service.withLegacyCheckInstrumentation(ctx, req, s.service.legacyCheck)
}

type legacyResolverCredentialsKey struct{}

// Keep the RPC deadline, cancellation and server values while making the
// matching caller's request-local resolver data available as a fallback.
type legacyResolverCallerContext struct {
	context.Context
	caller context.Context
}

func (c legacyResolverCallerContext) Value(key any) any {
	if value := c.Context.Value(key); value != nil {
		return value
	}
	if _, ok := key.(sqlstore.ContextSessionKey); ok {
		// The RPC handler can outlive the caller's transaction after cancellation.
		return nil
	}
	return c.caller.Value(key)
}

func withLegacyResolverCallerContext(ctx context.Context, requester identity.Requester) context.Context {
	clientCtx := inprocgrpc.ClientContext(ctx)
	if clientCtx == nil {
		return ctx
	}
	credentials, ok := ctx.Value(legacyResolverCredentialsKey{}).(legacyResolverCredentials)
	if !ok || !credentials.matchesRequester(requester) {
		return ctx
	}

	return legacyResolverCallerContext{Context: ctx, caller: clientCtx}
}

type legacyResolverCredentials struct {
	subject   string
	userID    int64
	namespace string
	orgID     int64
	idToken   string
}

func (c legacyResolverCredentials) matchesRequester(requester identity.Requester) bool {
	subjectMatches := c.subject == requester.GetUID()
	if !subjectMatches && c.userID > 0 {
		// Numeric fallback subjects must match both the typed ID and the stored
		// internal ID, so a numeric UID cannot borrow another user's context.
		requesterID, err := requester.GetInternalID()
		subjectMatches = err == nil && c.subject == requester.GetID() && c.userID == requesterID
	}
	return subjectMatches && c.namespace == requester.GetNamespace() && c.orgID == requester.GetOrgID()
}

func (s *embeddedLegacyCheckServer) withLegacyResolverCredentials(ctx context.Context) context.Context {
	clientCtx := inprocgrpc.ClientContext(ctx)
	if clientCtx == nil {
		return ctx
	}
	caller, err := identity.GetRequester(clientCtx)
	if err != nil {
		return ctx
	}

	namespace := caller.GetNamespace()
	namespaceOrgID := caller.GetOrgID()
	if namespaceOrgID == accesscontrol.NoOrgID || namespaceOrgID == accesscontrol.GlobalOrgID {
		// Match the request builder's instance anchor without treating a global
		// organization ID as a tenant namespace.
		if namespace == "" || namespace == types.OrgNamespaceFormatter(namespaceOrgID) {
			const globalNamespaceAnchorOrgID int64 = 1
			namespaceOrgID, namespace = globalNamespaceAnchorOrgID, ""
		}
	}
	if namespace == "" && s.service.legacyScopeNamespace != nil {
		namespace = s.service.legacyScopeNamespace(namespaceOrgID)
	}

	// Snapshot normalized caller identity even without a token: both credentials
	// and request-local context use it to verify the checked subject.
	credentials := legacyResolverCredentials{
		subject:   caller.GetUID(),
		namespace: namespace,
		orgID:     caller.GetOrgID(),
		idToken:   caller.GetIDToken(),
	}
	if userID, err := caller.GetInternalID(); err == nil {
		credentials.userID = userID
	}
	return context.WithValue(ctx, legacyResolverCredentialsKey{}, credentials)
}

func (s *embeddedLegacyCheckServer) legacyShadowCheck(ctx context.Context, req *authzv1.LegacyCheckRequest) (response *authzv1.LegacyCheckResponse, err error) {
	// In-process RPC handlers run in a separate goroutine from the shadow runner.
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("legacy check shadow panicked: %v", recovered)
		}
	}()

	// Shadow and authoritative LegacyCheck share their dedicated AuthZ entries,
	// isolated from ordinary Check and deprecated AccessControl caches.
	return s.service.legacyCheck(ctx, req)
}

func (s *Service) prepareLegacyInternalEvaluation(
	ctx context.Context,
	req *authzv1.LegacyCheckRequest,
	scopeRequest legacyScopeRequest,
) (legacyEvaluationArgs, error) {
	if err := s.validateLegacyInternalEvaluation(req, scopeRequest.namespace); err != nil {
		return legacyEvaluationArgs{}, err
	}

	if policy := req.GetInternalIdentity().GetAccessPolicy(); policy != nil {
		return s.prepareLegacyAccessPolicyEvaluation(ctx, policy, scopeRequest)
	}

	if background := req.GetInternalIdentity().GetBackground(); background != nil {
		requester := accesscontrol.BackgroundUser(
			background.GetName(),
			scopeRequest.namespace.OrgID,
			org.RoleType(background.GetOrgRole()),
			legacyBackgroundPermissions(background.GetPermissions()),
		)
		permissions := requester.GetPermissions()

		scopeRequest.internalRequester = requester
		return legacyEvaluationArgs{
			permissions:       permissions,
			hasAnyPermissions: len(permissions) > 0,
			scopeRequest:      scopeRequest,
		}, nil
	}

	profile := identity.InternalIdentityProfile(req.GetInternalIdentity().GetProfile())
	permissions, ok := identity.InternalIdentityPermissions(profile)
	if !ok {
		return legacyEvaluationArgs{}, errors.New("unsupported internal legacy identity profile")
	}

	requester, err := newLegacyInternalRequester(ctx, profile, scopeRequest.namespace)
	if err != nil {
		return legacyEvaluationArgs{}, err
	}

	scopeRequest.internalRequester = requester

	return legacyEvaluationArgs{
		permissions:       permissions,
		hasAnyPermissions: len(permissions) > 0,
		scopeRequest:      scopeRequest,
	}, nil
}

func (s *Service) prepareLegacyAccessPolicyEvaluation(
	ctx context.Context,
	policy *authzv1.LegacyAccessPolicyIdentity,
	scopeRequest legacyScopeRequest,
) (legacyEvaluationArgs, error) {
	if s.legacyTokenPermissions == nil {
		return legacyEvaluationArgs{}, errors.New("legacy token permission expansion is not configured")
	}
	roles, actions, k8s := authn.SplitTokenPermissions(policy.GetTokenPermissions())
	grants, err := s.legacyTokenPermissions.Expand(ctx, scopeRequest.namespace.OrgID, roles, actions, k8s)
	if err != nil {
		return legacyEvaluationArgs{}, fmt.Errorf("could not expand access policy permissions: %w", err)
	}
	expanded := accesscontrol.GroupScopesByActionContext(ctx, grants)
	permissions := make(map[string][]string, len(policy.GetAllowedActions()))
	for _, action := range policy.GetAllowedActions() {
		if scopes, ok := expanded[action]; ok {
			permissions[action] = scopes
		}
	}
	scopeRequest.internalRequester = &authn.Identity{
		ID: policy.GetUid(), UID: policy.GetUid(), Name: policy.GetUid(),
		AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{
			Permissions: slices.Clone(policy.GetTokenPermissions()),
		}},
		Type:        types.TypeAccessPolicy,
		OrgID:       scopeRequest.namespace.OrgID,
		Namespace:   scopeRequest.namespace.Value,
		Permissions: map[int64]map[string][]string{scopeRequest.namespace.OrgID: permissions},
	}
	return legacyEvaluationArgs{
		permissions:       permissions,
		hasAnyPermissions: len(permissions) > 0,
		scopeRequest:      scopeRequest,
	}, nil
}

func legacyBackgroundPermissions(grants map[string]*authzv1.LegacyPermissionScopes) []accesscontrol.Permission {
	permissions := make([]accesscontrol.Permission, 0, len(grants))
	for action, grant := range grants {
		scopes := grant.GetScopes()
		if len(scopes) == 0 {
			// An action key without scopes still grants action-only checks.
			permissions = append(permissions, accesscontrol.Permission{Action: action})
			continue
		}

		for _, scope := range scopes {
			permissions = append(permissions, accesscontrol.Permission{Action: action, Scope: scope})
		}
	}

	return permissions
}

func (s *Service) validateLegacyInternalEvaluation(
	req *authzv1.LegacyCheckRequest,
	namespace types.NamespaceInfo,
) error {
	if policy := req.GetInternalIdentity().GetAccessPolicy(); policy != nil {
		if req.GetInternalIdentity().GetBackground() != nil || req.GetInternalIdentity().GetProfile() != "" {
			return errors.New("access policy legacy identity cannot be combined with another internal identity")
		}
		if policy.GetUid() == "" {
			return errors.New("access policy UID must not be empty")
		}
		if strings.Contains(policy.GetUid(), ":") {
			return errors.New("access policy UID must not contain ':'; provide the UID without an identity type prefix")
		}
	}

	if req.GetInternalIdentity().GetBackground() != nil && req.GetInternalIdentity().GetProfile() != "" {
		return errors.New("background legacy identity cannot be combined with a predefined profile")
	}

	if req.GetRestriction() != nil {
		return errors.New("internal legacy identity cannot be combined with an action restriction")
	}

	if req.GetSubject() != "" {
		return errors.New("internal legacy identity cannot be combined with a subject")
	}

	if namespace.OrgID < 1 || s.legacyScopeNamespace == nil || s.legacyScopeNamespace(namespace.OrgID) != namespace.Value {
		return errors.New("internal legacy identity requires a concrete namespace belonging to this instance")
	}

	return nil
}

func newLegacyInternalRequester(
	ctx context.Context,
	profile identity.InternalIdentityProfile,
	namespace types.NamespaceInfo,
) (identity.Requester, error) {
	switch profile {
	case identity.InternalIdentityService:
		_, requester := identity.WithServiceIdentity(ctx, namespace.OrgID, func(r *identity.StaticRequester) {
			r.Namespace = namespace.Value
		})

		return requester, nil
	case identity.InternalIdentityProvisioning:
		_, requester, err := identity.WithProvisioningIdentity(ctx, namespace.Value)
		if err != nil {
			return nil, err
		}

		return requester, nil
	default:
		return nil, errors.New("unsupported internal legacy identity profile")
	}
}

// WithLegacyTokenPermissions configures grant expansion for trusted embedded requests.
func (s *Service) WithLegacyTokenPermissions(expander *TokenPermissionExpander) *Service {
	service := *s
	service.legacyTokenPermissions = expander

	return &service
}
