package foldercontroller

import (
	"context"
	"fmt"
	"slices"

	authnlib "github.com/grafana/authlib/authn"
	claims "github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/authn"
	"github.com/grafana/grafana/pkg/services/folder/cascadedelete"
)

// newInProcessActAs deletes as the requester by making the delete with their identity, since the
// loopback transport hands the controller's context straight to the apiserver. The identity's own
// permission map is narrowed to the actions the cascade needs, which binds checks that evaluate it.
// Checks the RBAC service makes load the requester's grants by ID instead, so unlike an on-behalf-of
// token this does not cap them.
func newInProcessActAs(authnService authn.Service) cascadedelete.ActAs {
	return func(ctx context.Context, subject *authnlib.TokenExchangeSubject) (func(context.Context) context.Context, error) {
		ns, _ := claims.ParseNamespace(subject.Namespace)
		if ns.OrgID < 1 {
			return nil, fmt.Errorf("requester namespace %q has no org", subject.Namespace)
		}
		ident, err := authnService.ResolveIdentity(ctx, ns.OrgID, subject.Sub)
		if err != nil {
			return nil, fmt.Errorf("resolve requester %s: %w", subject.Sub, err)
		}
		// The user store reports another org, such as -1, for a user with no role in this one; narrowing
		// would then miss the permissions, and the identity would not belong to the request's namespace.
		// The ID was recorded with the requester's UID; an ID that now names another account must not
		// act for them.
		if ident.GetIdentifier() != subject.Identifier {
			return nil, fmt.Errorf("requester %s now resolves to another account", subject.Sub)
		}
		if ident.GetOrgID() != ns.OrgID {
			return nil, fmt.Errorf("requester %s resolved into org %d, not %d", subject.Sub, ident.GetOrgID(), ns.OrgID)
		}
		narrow(ident, ns.OrgID)
		return func(ctx context.Context) context.Context { return identity.WithRequester(ctx, ident) }, nil
	}
}

func narrow(ident *authn.Identity, orgID int64) {
	for action := range ident.Permissions[orgID] {
		if !slices.Contains(cascadedelete.CascadeActions, action) {
			delete(ident.Permissions[orgID], action)
		}
	}
}
