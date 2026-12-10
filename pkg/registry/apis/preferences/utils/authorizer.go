package utils

import (
	"context"
	"slices"

	"github.com/grafana/authlib/authz"
	authlib "github.com/grafana/authlib/types"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

type AuthorizeFromName struct {
	AccessClient  authlib.AccessClient
	AllowOrgAdmin bool
	OKNames       []string
	Resource      map[string][]resource.Owner // may include unknown
}

func (a *AuthorizeFromName) Authorize(ctx context.Context, attr authorizer.Attributes) (authorizer.Decision, string, error) {
	user, err := identity.GetRequester(ctx)
	if err != nil || user == nil {
		return authorizer.DecisionDeny, "valid user is required", err
	}

	if !attr.IsResourceRequest() {
		return authorizer.DecisionNoOpinion, "", nil
	}

	owners, ok := a.Resource[attr.GetResource()]
	if !ok {
		return authorizer.DecisionDeny, "missing resource name", nil
	}

	// Check if the request includes explicit permissions
	res := authz.CheckServicePermissions(user, attr.GetAPIGroup(), attr.GetResource(), attr.GetSubresource(), attr.GetVerb())
	if !res.Allowed {
		log := logging.FromContext(ctx)
		log.Info("calling service lacks required permissions",
			"isServiceCall", res.ServiceCall,
			"apiGroup", attr.GetAPIGroup(),
			"resource", attr.GetResource(),
			"subresource", attr.GetSubresource(),
			"verb", attr.GetVerb(),
			"permissions", len(res.Permissions),
		)
		return authorizer.DecisionDeny, "calling service lacks required permissions", nil
	}
	if res.ServiceCall { // request is from an access policy with explicit permissions
		return authorizer.DecisionAllow, "", nil
	}

	if a.AllowOrgAdmin && user.GetOrgRole() == authlib.RoleAdmin {
		return authorizer.DecisionAllow, "", nil
	}

	if attr.GetName() == "" {
		if attr.IsReadOnly() {
			return authorizer.DecisionAllow, "", nil
		}
		return authorizer.DecisionDeny, "mutating request without a name", nil
	}

	// the pseudo sub-resource
	if a.OKNames != nil && slices.Contains(a.OKNames, attr.GetName()) {
		return authorizer.DecisionAllow, "", nil
	}

	info, _ := resource.ParseOwnerFromName(attr.GetName())
	if !slices.Contains(owners, info.Owner) {
		return authorizer.DecisionDeny, "unsupported owner type", nil
	}

	switch info.Owner {
	case resource.NamespaceResourceOwner:
		if attr.IsReadOnly() {
			// Everyone can see the namespace
			return authorizer.DecisionAllow, "", nil
		}
		if user.GetOrgRole() == authlib.RoleAdmin {
			return authorizer.DecisionAllow, "", nil
		}
		return authorizer.DecisionDeny, "must be an org admin to edit", nil

	case resource.UserResourceOwner:
		if user.GetIdentifier() == info.Identifier {
			return authorizer.DecisionAllow, "", nil
		}
		return authorizer.DecisionDeny, "your are not the owner of the resource", nil

	case resource.TeamResourceOwner:
		// Being able to view a team is not sufficient to view Permission resources - you must
		// be a member of the team instead.
		if attr.IsReadOnly() && slices.Contains(user.GetGroups(), info.Identifier) {
			return authorizer.DecisionAllow, "", nil
		}
		rsp, err := a.AccessClient.Check(ctx, user, authlib.CheckRequest{
			Verb:      attr.GetVerb(),
			Group:     "iam.grafana.app",
			Resource:  "teams",
			Namespace: user.GetNamespace(),
			Name:      info.Identifier,
		}, "")
		if err != nil {
			return authorizer.DecisionDeny, "error fetching team permissions", err
		}
		if rsp.Allowed {
			return authorizer.DecisionAllow, "", nil
		}
		return authorizer.DecisionDeny, "no edit permissions for the team", nil

	case resource.UnknownResourceOwner:
		return authorizer.DecisionAllow, "", nil
	}

	// the owner was not explicitly allowed
	return authorizer.DecisionDeny, "", nil
}

// ConditionsAwareAuthorize implements authorizer.Authorizer.
func (a *AuthorizeFromName) ConditionsAwareAuthorize(ctx context.Context, attr authorizer.Attributes) authorizer.ConditionsAwareDecision {
	return authorizer.ConditionsAwareDecisionFromParts(a.Authorize(ctx, attr))
}

// EvaluateConditions implements authorizer.Authorizer.
func (a *AuthorizeFromName) EvaluateConditions(_ context.Context, _ authorizer.ConditionsAwareDecision, _ authorizer.ConditionsData) (authorizer.Decision, string, error) {
	return authorizer.DecisionDeny, "", authorizer.ErrorConditionEvaluationNotSupported
}
