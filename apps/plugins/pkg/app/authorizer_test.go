package app

import (
	"context"
	"testing"

	authlib "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
)

func TestPluginMetaAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name          string
		verb          string
		resource      string
		subresource   string
		authenticated bool
		want          authorizer.Decision
		delegated     bool
	}{
		{name: "get", verb: "get", authenticated: true, want: authorizer.DecisionAllow},
		{name: "list", verb: "list", authenticated: true, want: authorizer.DecisionAllow},
		{name: "missing identity", verb: "get", want: authorizer.DecisionDeny},
		{name: "create", verb: "create", authenticated: true, want: authorizer.DecisionDeny},
		{name: "update", verb: "update", authenticated: true, want: authorizer.DecisionDeny},
		{name: "patch", verb: "patch", authenticated: true, want: authorizer.DecisionDeny},
		{name: "delete", verb: "delete", authenticated: true, want: authorizer.DecisionDeny},
		{name: "watch", verb: "watch", authenticated: true, want: authorizer.DecisionDeny},
		{name: "subresource", verb: "get", subresource: "status", authenticated: true, want: authorizer.DecisionDeny},
		{name: "plugin permissions", verb: "get", resource: "plugins", authenticated: true, want: authorizer.DecisionDeny, delegated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			delegated := false
			p := &PluginAppInstaller{config: PluginAppInstallerConfig{Authorizer: authorizer.AuthorizerFunc(func(context.Context, authorizer.Attributes) (authorizer.Decision, string, error) {
				delegated = true
				return authorizer.DecisionDeny, "", nil
			})}}
			ctx := t.Context()
			if tc.authenticated {
				ctx = authlib.WithAuthInfo(ctx, &struct{ authlib.AuthInfo }{})
			}
			resource := tc.resource
			if resource == "" {
				resource = pluginsv0alpha1.MetaKind().Plural()
			}
			decision, _, err := p.GetAuthorizer().Authorize(ctx, authorizer.AttributesRecord{
				ResourceRequest: true, APIGroup: pluginsv0alpha1.APIGroup, Resource: resource, Verb: tc.verb, Subresource: tc.subresource,
			})
			require.NoError(t, err)
			require.Equal(t, tc.want, decision)
			require.Equal(t, tc.delegated, delegated)
		})
	}
}
