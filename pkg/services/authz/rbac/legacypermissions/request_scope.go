package legacypermissions

import (
	"github.com/grafana/authlib/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
)

// requestScope is the validated tenant and evaluation scope of an enumeration request.
type requestScope struct {
	tenant types.NamespaceInfo
	// orgID is the evaluated org: the tenant's org, GlobalOrgID, or NoOrgID.
	orgID int64
	// requesterNamespace is the namespace for legacy resolution. It can be empty.
	requesterNamespace string
	// sentinel is true when requesterNamespace is the self-managed org-0 or org--1 namespace.
	sentinel bool
}

// parseRequestScope validates the request fields that the embedded and the remote
// server interpret in the same way. It does not authorize the caller: each server
// must also check that the caller can use the tenant namespace.
func parseRequestScope(req *authzv1.LegacyGetUserPermissionsRequest) (requestScope, error) {
	if req == nil || req.Identity == nil {
		return requestScope{}, status.Error(codes.InvalidArgument, "legacy identity is required")
	}
	if req.GlobalOrg && req.NoOrgMembership {
		return requestScope{}, status.Error(codes.InvalidArgument, "global org and no org membership are mutually exclusive")
	}
	tenant, err := types.ParseNamespace(req.Namespace)
	if err != nil {
		return requestScope{}, status.Errorf(codes.InvalidArgument, "invalid namespace %q: %v", req.Namespace, err)
	}
	if tenant.OrgID < 1 || req.Namespace == "" || req.Namespace == "*" {
		return requestScope{}, status.Errorf(codes.InvalidArgument, "concrete namespace required, got %q", req.Namespace)
	}

	scope := requestScope{tenant: tenant, orgID: tenant.OrgID, requesterNamespace: req.Namespace}
	if req.GlobalOrg {
		scope.orgID = ac.GlobalOrgID
	} else if req.NoOrgMembership {
		scope.orgID = ac.NoOrgID
	}
	if req.Identity.RequesterNamespace == nil {
		return scope, nil
	}
	scope.requesterNamespace = *req.Identity.RequesterNamespace
	scope.sentinel = tenant.StackID == 0 && scope.orgID != tenant.OrgID &&
		scope.requesterNamespace == types.OrgNamespaceFormatter(scope.orgID)
	if scope.requesterNamespace != "" && scope.requesterNamespace != req.Namespace && !scope.sentinel {
		return requestScope{}, status.Errorf(codes.PermissionDenied,
			"requester namespace %q does not match tenant namespace %q (global_org=%t, no_org_membership=%t)",
			scope.requesterNamespace, req.Namespace, req.GlobalOrg, req.NoOrgMembership)
	}
	return scope, nil
}
