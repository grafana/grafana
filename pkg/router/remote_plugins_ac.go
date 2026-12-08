package router

import (
	"context"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
)

// Remote deployments bypass the legacy app-access permission check because local
// plugin settings are unavailable. Authentication is handled by the router;
// this implementation grants app access regardless of the requester or scope.
type remotePluginAccessControl struct{}

var _ accesscontrol.AccessControl = remotePluginAccessControl{}

func (remotePluginAccessControl) Evaluate(_ context.Context, _ identity.Requester, evaluator accesscontrol.Evaluator) (bool, error) {
	return evaluator.Evaluate(map[string][]string{
		pluginaccesscontrol.ActionAppAccess: {"*"},
	}), nil
}

func (remotePluginAccessControl) RegisterScopeAttributeResolver(string, accesscontrol.ScopeAttributeResolver) {
}

func (a remotePluginAccessControl) WithoutResolvers() accesscontrol.AccessControl {
	return a
}

func (remotePluginAccessControl) InvalidateResolverCache(int64, string) {}
