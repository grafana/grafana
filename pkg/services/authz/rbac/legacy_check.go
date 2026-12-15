package rbac

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/proto"

	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	authzextv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/org"
)

// LegacyCheck is a deprecated compatibility RPC used by ST callers during the
// migration from local AccessControl evaluation to centralized AuthZ checks.
// Evaluation failures are returned as deny-with-error to avoid fail-open.
func (s *Service) LegacyCheck(ctx context.Context, req *authzextv1.LegacyCheckRequest) (*authzextv1.LegacyCheckResponse, error) {
	return s.withLegacyCheckInstrumentation(ctx, req, func(ctx context.Context, req *authzextv1.LegacyCheckRequest) (*authzextv1.LegacyCheckResponse, error) {
		if req.GetInternalIdentity() != nil {
			return &authzextv1.LegacyCheckResponse{
				Allowed: false,
				Error:   "internal legacy identities require the embedded server",
			}, nil
		}
		if req.GetTeamIds() != nil {
			return &authzextv1.LegacyCheckResponse{Error: "legacy team memberships require the embedded server"}, nil
		}

		return s.legacyCheck(ctx, req)
	})
}

func (s *Service) withLegacyCheckInstrumentation(
	ctx context.Context,
	req *authzextv1.LegacyCheckRequest,
	check func(context.Context, *authzextv1.LegacyCheckRequest) (*authzextv1.LegacyCheckResponse, error),
) (response *authzextv1.LegacyCheckResponse, err error) {
	start := time.Now()
	evaluation := "organization"
	if req.GetInternalIdentity() != nil {
		evaluation = "internal"
	} else if req != nil && req.RequesterOrgId != nil && (req.GetRequesterOrgId() == accesscontrol.GlobalOrgID || req.GetRequesterOrgId() == accesscontrol.NoOrgID) {
		evaluation = "global"
	}

	ctx, span := s.tracer.Start(ctx, "authz_direct_db.service.LegacyCheck", trace.WithAttributes(
		attribute.String("evaluation", evaluation),
		attribute.Bool("restricted", req.GetRestriction() != nil),
		attribute.Bool("skip_cache", req.GetSkipCache()),
		attribute.Bool("skip_scope_resolution", req.GetSkipScopeResolution()),
	))

	defer func() {
		checkErr := err
		errorType := "rpc"
		// Application failures use a successful gRPC status, so inspect the response too.
		if checkErr == nil && (response.GetError() != "" || response.GetErrorCode() != authzextv1.LegacyCheckErrorCode_LEGACY_CHECK_ERROR_CODE_UNSPECIFIED) {
			checkErr = fmt.Errorf("legacy check failed (%s): %s", response.GetErrorCode(), response.GetError())
			errorType = "application"
		}
		if checkErr != nil {
			s.metrics.legacyCheckErrors.WithLabelValues(evaluation, errorType).Inc()
			_ = tracing.Error(span, checkErr)
		}

		allowed := checkErr == nil && response.GetAllowed()

		s.metrics.legacyCheckRequests.WithLabelValues(evaluation, strconv.FormatBool(allowed)).Inc()
		s.metrics.legacyCheckDuration.WithLabelValues(evaluation, strconv.FormatBool(allowed)).Observe(time.Since(start).Seconds())
		span.SetAttributes(attribute.Bool("allowed", allowed))

		span.End()
	}()

	return check(ctx, req)
}

func (s *Service) legacyCheck(ctx context.Context, req *authzextv1.LegacyCheckRequest) (*authzextv1.LegacyCheckResponse, error) {
	span := trace.SpanFromContext(ctx)

	// TODO: Complete in subsequent PRs:
	//   - Standalone scope resolution: replace embedded service dependencies with namespace-aware providers.
	//			MT AuthZ: https://github.com/grafana/identity-access-team/issues/2436
	ns, err := s.validateLegacyCheckNamespace(ctx, req)
	if err != nil {
		return &authzextv1.LegacyCheckResponse{Allowed: false, Error: err.Error()}, nil
	}

	if err := s.validateLegacyScopeNamespace(ns); err != nil {
		return &authzextv1.LegacyCheckResponse{Allowed: false, Error: err.Error()}, nil
	}

	requesterOrgID, err := legacyRequesterOrgID(req, ns)
	if err != nil {
		return &authzextv1.LegacyCheckResponse{Allowed: false, Error: err.Error()}, nil
	}

	var (
		userUID string
		idType  types.IdentityType

		isInternalIdentity = req.GetInternalIdentity() != nil
	)
	if !isInternalIdentity {
		// An explicit empty restriction cannot grant access, even for an untyped requester.
		if restriction := req.GetRestriction(); restriction != nil && len(restriction.GetActions()) == 0 {
			return &authzextv1.LegacyCheckResponse{Allowed: false}, nil
		}

		userUID, idType, err = s.validateSubject(ctx, req.GetSubject())
		if err != nil {
			return &authzextv1.LegacyCheckResponse{Allowed: false, Error: err.Error()}, nil
		}
	}

	if err := validateLegacyTeamIDs(req, idType, requesterOrgID); err != nil {
		return &authzextv1.LegacyCheckResponse{Error: err.Error()}, nil
	}

	ctx = request.WithNamespace(ctx, ns.Value)
	evaluator, actions, err := convertLegacyExpression(req.GetExpression())
	if err != nil {
		return &authzextv1.LegacyCheckResponse{Allowed: false, Error: err.Error()}, nil
	}
	span.SetAttributes(attribute.Int("action_count", len(actions)))

	permissionCacheHit := false
	scopeRequest := legacyScopeRequest{
		namespace:          ns,
		identityType:       idType,
		userUID:            userUID,
		skipCache:          req.GetSkipCache(),
		permissionCacheHit: &permissionCacheHit,
	}

	if req.GetTeamIds() != nil {
		// Preserve explicit empty membership across protobuf's nil repeated fields.
		scopeRequest.teamIDs = append([]int64{}, req.GetTeamIds().GetIds()...)
	}

	if restriction := req.GetRestriction(); restriction != nil {
		// Preserve presence even when protobuf decodes an empty list as nil.
		scopeRequest.restrictedActions = append([]string{}, restriction.GetActions()...)
	}

	var args legacyEvaluationArgs
	if isInternalIdentity {
		args, err = s.prepareLegacyInternalEvaluation(ctx, req, scopeRequest)
	} else if requesterOrgID == accesscontrol.GlobalOrgID || requesterOrgID == accesscontrol.NoOrgID {
		args, err = s.prepareLegacyGlobalEvaluation(ctx, requesterOrgID, actions, scopeRequest)
	} else {
		args, err = s.prepareLegacyPermissions(ctx, actions, scopeRequest)
	}

	if err != nil {
		return &authzextv1.LegacyCheckResponse{Allowed: false, Error: err.Error()}, nil
	}

	if !args.hasAnyPermissions {
		return &authzextv1.LegacyCheckResponse{Allowed: false}, nil
	}

	allowed, err := s.evaluateLegacyWithResolvers(
		ctx,
		evaluator,
		args.permissions,
		args.hasAnyPermissions,
		req.GetSkipScopeResolution(),
		args.scopeRequest,
	)
	// Like Check, retry a cached denial with fresh grants so newly granted access
	// does not have to wait for the permission cache TTL. SkipCache bounds this to one retry.
	if !allowed && permissionCacheHit && !req.GetSkipCache() {

		freshRequest := proto.Clone(req).(*authzextv1.LegacyCheckRequest)
		freshRequest.SkipCache = true

		return s.legacyCheck(ctx, freshRequest)
	}
	if err != nil {
		code := authzextv1.LegacyCheckErrorCode_LEGACY_CHECK_ERROR_CODE_UNSPECIFIED
		if errors.Is(err, accesscontrol.ErrScopeResourceNotFound) {
			code = authzextv1.LegacyCheckErrorCode_LEGACY_CHECK_ERROR_CODE_SCOPE_RESOURCE_NOT_FOUND
		}
		return &authzextv1.LegacyCheckResponse{
			Allowed:   false,
			Error:     err.Error(),
			ErrorCode: code,
		}, nil
	}

	return &authzextv1.LegacyCheckResponse{Allowed: allowed}, nil
}

func (s *Service) validateLegacyCheckNamespace(ctx context.Context, req *authzextv1.LegacyCheckRequest) (types.NamespaceInfo, error) {
	namespace := req.GetNamespace()
	if namespace == "*" {
		if s.legacyScopeNamespace == nil {
			return types.NamespaceInfo{}, errors.New("wildcard legacy namespace requires the embedded server")
		}
		if req.RequesterOrgId == nil {
			return types.NamespaceInfo{}, errors.New("legacy check requires requester org ID")
		}

		orgID := req.GetRequesterOrgId()
		if orgID < 1 {
			return types.NamespaceInfo{}, errors.New("wildcard legacy namespace requires a positive requester org ID")
		}
		namespace = s.legacyScopeNamespace(orgID)
	}

	// Authorize the concrete target, including when the credential has a wildcard namespace.
	return validateNamespace(ctx, namespace)
}

func legacyRequesterOrgID(req *authzextv1.LegacyCheckRequest, namespace types.NamespaceInfo) (int64, error) {
	if namespace.OrgID < 1 {
		return 0, errors.New("legacy check requires a concrete namespace")
	}
	if req.RequesterOrgId == nil {
		if req.GetInternalIdentity() != nil {
			return namespace.OrgID, nil
		}
		return 0, errors.New("legacy check requires requester org ID")
	}

	orgID := *req.RequesterOrgId
	if orgID < accesscontrol.NoOrgID {
		return 0, errors.New("requester org must be positive, 0 or NoOrgID")
	}
	if orgID > 0 && orgID != namespace.OrgID {
		return 0, errors.New("requester org does not match namespace")
	}
	if req.GetInternalIdentity() != nil && orgID < 1 {
		return 0, errors.New("internal legacy identity requires an organization requester")
	}

	return orgID, nil
}

// getLegacyIdentityPermissions loads only the requested actions, including
// implicit grants that are not stored in the permission store.
func (s *Service) getLegacyIdentityPermissions(
	ctx context.Context,
	req legacyScopeRequest,
	actions []string,
) (map[string][]string, error) {
	ns := req.namespace
	permissions := make(map[string][]string, len(actions))
	query := store.PermissionsQuery{}
	switch req.identityType {
	case types.TypeUser, types.TypeServiceAccount:
		identifiers, err := s.getUserIdentifiers(ctx, ns, req.userUID, req.skipCache)
		if err != nil {
			return nil, fmt.Errorf("could not get user identifiers: %w", err)
		}

		query, err = s.getLegacyUserPermissionQuery(ctx, ns, identifiers, req.skipCache, req.teamIDs)
		if err != nil {
			return nil, fmt.Errorf("could not get legacy user permission query: %w", err)
		}
	case types.TypeAnonymous:
		query.Role = s.settings.AnonOrgRole
	case types.TypeRenderService:
		// TODO: this is a "temporary" fix. We are aiming to ask a render team to use JWT tokens intead
		//		and remove the types.TypeRenderService.
		// Local evaluation authenticates the render service with the Admin org role.
		query.Role = string(org.RoleAdmin)
	default:
		return nil, fmt.Errorf("unsupported identity type: %s", req.identityType)
	}

	for _, action := range actions {
		actionQuery := query
		actionQuery.Action = action
		if s.actionResolver != nil {
			actionQuery.ActionSets = s.actionResolver.ResolveAction(action)
		}

		scopes, cacheHit, err := s.getLegacyPermissionScopes(ctx, ns, actionQuery, req.skipCache)
		if err != nil {
			return nil, fmt.Errorf("could not get user permissions: %w", err)
		}
		if cacheHit && req.permissionCacheHit != nil {
			*req.permissionCacheHit = true
		}
		if len(scopes) > 0 {
			permissions[action] = scopes
		}

		if action == folder.ActionFoldersRead {
			sharedWithMeScope := folder.ScopeFoldersProvider.GetResourceScopeUID(folder.SharedWithMeFolderUID)
			permissions[action] = append(permissions[action], sharedWithMeScope)
		}
	}

	return permissions, nil
}

func (s *Service) getLegacyUserPermissionQuery(
	ctx context.Context,
	ns types.NamespaceInfo,
	userIdentifiers *store.UserIdentifiers,
	skipCache bool,
	teamIDs []int64,
) (store.PermissionsQuery, error) {
	basicRole, err := s.getUserBasicRoleWithCache(ctx, ns, userIdentifiers, skipCache)
	if err != nil {
		return store.PermissionsQuery{}, fmt.Errorf("could not get user basic role: %w", err)
	}

	if teamIDs == nil {
		teamIDs, err = s.getUserTeamsWithCache(ctx, ns, userIdentifiers, skipCache)
		if err != nil {
			return store.PermissionsQuery{}, fmt.Errorf("could not get user teams: %w", err)
		}
	}

	return store.PermissionsQuery{
		UserID:        userIdentifiers.ID,
		TeamIDs:       slices.Clone(teamIDs),
		Role:          basicRole.Role,
		IsServerAdmin: basicRole.IsAdmin,
	}, nil
}

func validateLegacyTeamIDs(req *authzextv1.LegacyCheckRequest, idType types.IdentityType, orgID int64) error {
	if req.GetTeamIds() == nil {
		return nil
	}

	if orgID < 1 || (idType != types.TypeUser && idType != types.TypeServiceAccount) {
		return fmt.Errorf("legacy team memberships require an organization user or service account; got identity type %q with organization ID %d", idType, orgID)
	}

	for _, id := range req.GetTeamIds().GetIds() {
		if id < 1 {
			return errors.New("legacy team IDs must be positive")
		}
	}
	return nil
}

type legacyEvaluationArgs struct {
	permissions       map[string][]string
	hasAnyPermissions bool
	scopeRequest      legacyScopeRequest
}
