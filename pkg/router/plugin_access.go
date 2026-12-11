package router

import (
	"context"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
)

// Core apps and custom APIs have no plugin settings to grant legacy app access.
// Their kind and storage authorizers decide access after router authentication.
type nonPluginAccessControl struct{}

var _ accesscontrol.AccessControl = nonPluginAccessControl{}

func (nonPluginAccessControl) Evaluate(_ context.Context, _ identity.Requester, evaluator accesscontrol.Evaluator) (bool, error) {
	return evaluator.Evaluate(map[string][]string{
		pluginaccesscontrol.ActionAppAccess: {"*"},
	}), nil
}

func (nonPluginAccessControl) RegisterScopeAttributeResolver(string, accesscontrol.ScopeAttributeResolver) {
}

func (a nonPluginAccessControl) WithoutResolvers() accesscontrol.AccessControl {
	return a
}

func (nonPluginAccessControl) InvalidateResolverCache(int64, string) {}
