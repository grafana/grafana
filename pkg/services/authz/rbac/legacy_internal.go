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
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/org"
)

type embeddedLegacyCheckServer struct {
	authzv1.UnimplementedLegacyAuthzServiceServer
	service     *Service
	shadowCache *legacyShadowCache
}

// RegisterEmbeddedLegacyCheckServer permits internal identity assertions only on
// an in-process channel. Ordinary Service registration rejects these assertions.
func RegisterEmbeddedLegacyCheckServer(channel *inprocgrpc.Channel, service *Service) error {
	shadowCache, err := newLegacyShadowCache()
	if err != nil {
		return err
	}

	authzv1.RegisterLegacyAuthzServiceServer(channel, &embeddedLegacyCheckServer{
		service:     service,
		shadowCache: shadowCache,
	})
	return nil
}

func (s *embeddedLegacyCheckServer) LegacyCheck(ctx context.Context, req *authzv1.LegacyCheckRequest) (*authzv1.LegacyCheckResponse, error) {
	if shadow.IsShadow(inprocgrpc.ClientContext(ctx)) {
		ctx = shadow.WithContext(ctx)
		return s.service.withLegacyCheckInstrumentation(ctx, req, s.legacyShadowCheck)
	}

	return s.service.withLegacyCheckInstrumentation(ctx, req, s.service.legacyCheck)
}

func (s *embeddedLegacyCheckServer) legacyShadowCheck(ctx context.Context, req *authzv1.LegacyCheckRequest) (response *authzv1.LegacyCheckResponse, err error) {
	// In-process RPC handlers run in a separate goroutine from the shadow runner.
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("legacy check shadow panicked: %v", recovered)
		}
	}()

	// Identity and permission caches remain isolated from primary checks. Eligible
	// scope resolutions share the AuthZ-owned cache to avoid repeated resource lookups.
	comparison := *s.service
	comparison.idCache = newCacheWrap[store.UserIdentifiers](s.shadowCache, comparison.logger, comparison.tracer, legacyShadowCacheTTL)
	comparison.permCache = &noopCache[map[string]bool]{}
	comparison.permDenialCache = &noopCache[bool]{}
	comparison.userTeamCache = newCacheWrap[[]int64](s.shadowCache, comparison.logger, comparison.tracer, legacyShadowCacheTTL)
	comparison.basicRoleCache = newCacheWrap[store.BasicRole](s.shadowCache, comparison.logger, comparison.tracer, legacyShadowCacheTTL)
	comparison.folderCache = &noopCache[folderTree]{}
	comparison.teamIDCache = &noopCache[map[int64]string]{}

	return comparison.legacyCheck(ctx, req)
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
