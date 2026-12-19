package pluginaccesscontrol

import (
	"context"

	authzlib "github.com/grafana/authlib/authz"
	"github.com/grafana/authlib/types"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	appv0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
)

// NewAppAccessCheckerWithClient checks app access with AuthZ's Check, which maps
// get on plugins.grafana.app/app/<plugin ID> to plugins.app:access on
// plugins:id:<plugin ID>: the same check unified storage makes for app settings.
func NewAppAccessCheckerWithClient(client types.AccessClient) AppAccessChecker {
	if client == nil {
		return nil
	}
	return func(ctx context.Context, user identity.Requester, id string) (authorizer.Decision, string, error) {
		ns := concreteNamespace(ctx)
		if ns == "" {
			return authorizer.DecisionDeny, "a concrete namespace is required", nil
		}
		// An access policy is decided by its token's permissions alone. Users get
		// the app-access check only, as in ST: the calling service's delegated
		// permissions do not narrow it.
		if types.IsIdentityType(user.GetIdentityType(), types.TypeAccessPolicy) {
			verb, subresource := "get", ""
			if info, ok := request.RequestInfoFrom(ctx); ok {
				verb = info.Verb
				// For settings requests, authorize the actual subresource. When used
				// as another API's app-access gate, the target remains the app itself.
				if info.APIGroup == id && info.Resource == appv0.APP_RESOURCE_NAME {
					subresource = info.Subresource
				}
			}
			if !authzlib.CheckServicePermissions(user, id, appv0.APP_RESOURCE_NAME, subresource, verb).Allowed {
				return authorizer.DecisionDeny, "token does not allow this app operation", nil
			}
			return authorizer.DecisionAllow, "", nil
		}
		rsp, err := client.Check(ctx, appAccessAuthInfo{AuthInfo: user}, types.CheckRequest{
			Verb:      utils.VerbGet,
			Group:     appv0.GROUP,
			Resource:  appv0.APP_RESOURCE_NAME,
			Namespace: ns,
			Name:      id,
		}, "")
		if err != nil || !rsp.Allowed {
			return authorizer.DecisionDeny, "app access denied", err
		}
		return authorizer.DecisionAllow, "", nil
	}
}

// NewSettingsWriteCheckerWithClient checks settings writes with AuthZ's Check,
// which maps create, update and patch on plugins.grafana.app/app/<plugin ID> to
// plugins:write on plugins:id:<plugin ID>: the permission of the legacy endpoint
// that updates plugin settings.
//
// Unlike app access, a user's check keeps the calling service's delegated
// permissions, so a service writes settings for a user only if its token
// allows that.
func NewSettingsWriteCheckerWithClient(client types.AccessClient) AppAccessChecker {
	if client == nil {
		return nil
	}
	return func(ctx context.Context, user identity.Requester, id string) (authorizer.Decision, string, error) {
		ns := concreteNamespace(ctx)
		if ns == "" {
			return authorizer.DecisionDeny, "a concrete namespace is required", nil
		}
		info, ok := request.RequestInfoFrom(ctx)
		if !ok {
			return authorizer.DecisionDeny, "request info is required", nil
		}
		switch info.Verb {
		case utils.VerbCreate, utils.VerbUpdate, utils.VerbPatch:
		default:
			return authorizer.DecisionDeny, "unsupported settings write", nil
		}
		if types.IsIdentityType(user.GetIdentityType(), types.TypeAccessPolicy) {
			if !authzlib.CheckServicePermissions(user, id, appv0.APP_RESOURCE_NAME, "", info.Verb).Allowed {
				return authorizer.DecisionDeny, "token does not allow this settings write", nil
			}
			return authorizer.DecisionAllow, "", nil
		}
		rsp, err := client.Check(ctx, user, types.CheckRequest{
			Verb:      info.Verb,
			Group:     appv0.GROUP,
			Resource:  appv0.APP_RESOURCE_NAME,
			Namespace: ns,
			Name:      id,
		}, "")
		if err != nil || !rsp.Allowed {
			return authorizer.DecisionDeny, "settings write denied", err
		}
		return authorizer.DecisionAllow, "", nil
	}
}

// concreteNamespace returns the request's namespace, or "" when it names none
// or every namespace.
func concreteNamespace(ctx context.Context) string {
	ns := request.NamespaceValue(ctx)
	if ns == "" {
		if info, ok := request.RequestInfoFrom(ctx); ok {
			ns = info.Namespace
		}
	}
	if ns == "*" {
		return ""
	}
	return ns
}

// Authlib's client denies a user's Check, without contacting AuthZ, unless the
// calling service's delegated permissions grant the checked group, resource and
// verb. App access is the user's permission alone, as in ST, so this lookup
// supplies only the grant it needs; the caller's delegated permissions do not
// narrow it. Keep this adapter local to Check: storage and plugin calls must
// retain the original credentials.
type appAccessAuthInfo struct {
	types.AuthInfo
}

func (appAccessAuthInfo) GetTokenDelegatedPermissions() []string {
	return []string{appv0.GROUP + "/" + appv0.APP_RESOURCE_NAME + ":" + utils.VerbGet}
}
