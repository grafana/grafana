package legacypermissions

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/registry/apis/iam/common"
	"github.com/grafana/grafana/pkg/registry/apis/iam/legacy"
	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *RemoteServer) loadIdentity(ctx context.Context, ns types.NamespaceInfo, subject *authzv1.LegacyPermissionIdentity, orgID int64) (_ *authzv1.LegacyPermissionIdentity, err error) {
	ctx, span := s.tracer.Start(ctx, "authz.legacypermissions.remote.loadIdentity")
	teamPages := 0
	var identity *authzv1.LegacyPermissionIdentity
	defer func() {
		span.SetAttributes(attribute.Int("team.pages", teamPages))
		if identity != nil {
			span.SetAttributes(attribute.Int("team.count", len(identity.TeamIds)), attribute.String("identity.role", identity.OrgRole))
		}
		endPermissionSpan(span, err)
	}()
	span.SetAttributes(attribute.String("identity.type", subject.Type), attribute.Int64("org_id", orgID))
	identity = &authzv1.LegacyPermissionIdentity{Type: subject.Type, Groups: slices.Clone(subject.Groups), OrgRole: string(types.RoleNone)}
	if types.IdentityType(subject.Type) == types.TypeAnonymous {
		// AuthN gives anonymous users no groups. Zanzana would resolve caller groups as teams.
		identity.Groups = nil
		if orgID > 0 {
			// AuthN and the Zanzana reconciler identify the anonymous user as anonymous:0.
			identity.Uid = "0"
			// The process config is not the tenant's config. Use the role that the standalone
			// RBAC service gives anonymous users, until the server reads tenant settings.
			identity.OrgRole = string(types.RoleViewer)
		}
		return identity, nil
	}
	if types.IdentityType(subject.Type) == types.TypeRenderService {
		// AuthN creates this identity only for a render key without a user and with the
		// Admin role. It has no user row, so the server sets every claim, as LegacyCheck does.
		identity.Uid, identity.Groups, identity.OrgRole = "0", nil, string(types.RoleAdmin)
		return identity, nil
	}
	sql := store.NewStore(s.loader.store.database, s.tracer)
	query := store.UserIdentifierQuery{UserUID: subject.Uid}
	// Match the existing AuthZ subject convention for numeric identifiers.
	if id, err := strconv.ParseInt(subject.Uid, 10, 64); err == nil {
		query = store.UserIdentifierQuery{UserID: id}
	}
	identifiers, err := sql.GetUserIdentifiers(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("load remote user identifiers: %w", err)
	}
	// The type selects the Zanzana subject, so it must match the stored account.
	if isServiceAccount := types.IdentityType(subject.Type) == types.TypeServiceAccount; isServiceAccount != identifiers.IsServiceAccount {
		return nil, status.Errorf(codes.PermissionDenied, "identity type %q does not match the stored account (is_service_account=%t)", subject.Type, identifiers.IsServiceAccount)
	}
	identity.Uid, identity.InternalId, identity.HasUniqueId = identifiers.UID, &identifiers.ID, true
	roleNamespace := ns
	roleNamespace.OrgID = orgID
	role, err := sql.GetBasicRoles(ctx, roleNamespace, store.BasicRoleQuery{UserID: identifiers.ID})
	if err != nil {
		return nil, fmt.Errorf("load remote user role: %w", err)
	}
	if role == nil {
		return nil, fmt.Errorf("remote user role is missing")
	}
	identity.IsGrafanaAdmin = role.IsAdmin
	// Global and no-membership evaluation must not inherit tenant organization grants.
	if orgID <= 0 {
		return identity, nil
	}
	identity.OrgRole = role.Role
	teams := legacy.NewLegacySQLStores(s.loader.store.database)
	teamQuery := legacy.ListUserTeamsQuery{UserUID: identifiers.UID, Pagination: common.Pagination{Limit: 50}}
	for {
		teamPages++
		page, err := teams.ListUserTeams(ctx, ns, teamQuery)
		if err != nil {
			return nil, fmt.Errorf("load remote user teams: %w", err)
		}
		for _, team := range page.Items {
			identity.TeamIds = append(identity.TeamIds, team.ID)
		}
		if page.Continue == 0 {
			break
		}
		teamQuery.Pagination.Continue = page.Continue
	}
	return identity, nil
}
