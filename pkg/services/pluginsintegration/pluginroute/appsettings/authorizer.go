package appsettings

import (
	"context"

	"k8s.io/apiserver/pkg/authorization/authorizer"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
)

type legacySettingsWriteKey struct{}

// WithLegacySettingsWrite preserves the legacy settings POST permission when its
// adapter reads, creates or deletes settings. The API still checks the caller's
// settings write permission; direct API requests keep their normal permissions.
func WithLegacySettingsWrite(ctx context.Context, pluginID string) context.Context {
	return context.WithValue(ctx, legacySettingsWriteKey{}, pluginID)
}

func (b *Builder) GetAuthorizer() authorizer.Authorizer {
	return b.authorizer
}

// Settings require app access for every request, as the legacy app
// endpoints do, except writes to the settings themselves. Updating them requires
// the permission of the legacy endpoint that updates plugin settings, while
// creating and deleting them, which enables and disables the plugin, requires
// the permission to install plugins.
func newSettingsAuthorizer(pluginID string, appAccess pluginaccesscontrol.AppAccessChecker, opts Options) authorizer.Authorizer {
	var writeChecker, installChecker pluginaccesscontrol.AppAccessChecker
	switch {
	case opts.ReadOnly:
	case opts.WriteChecker != nil:
		writeChecker = opts.WriteChecker
		installChecker = opts.WriteChecker
	case opts.AccessControl != nil:
		writeChecker = pluginaccesscontrol.NewSettingsWriteChecker(opts.AccessControl)
		installChecker = pluginaccesscontrol.NewSettingsInstallChecker(opts.AccessControl)
	}
	return authorizer.AuthorizerFunc(
		func(ctx context.Context, attr authorizer.Attributes) (authorized authorizer.Decision, reason string, err error) {
			user, err := identity.GetRequester(ctx)
			if err != nil {
				return authorizer.DecisionDeny, "valid user is required", err
			}
			if legacyPlugin, _ := ctx.Value(legacySettingsWriteKey{}).(string); legacyPlugin == pluginID &&
				attr.GetResource() == apppluginV0.APP_RESOURCE_NAME && attr.GetSubresource() == "" &&
				(attr.GetName() == "instance" || (attr.GetName() == "" && attr.GetVerb() == "create")) {
				if writeChecker == nil {
					return authorizer.DecisionDeny, "no settings write checker is configured", nil
				}
				return writeChecker(ctx, user, pluginID)
			}
			if attr.GetResource() == apppluginV0.APP_RESOURCE_NAME && attr.GetSubresource() == "" && !attr.IsReadOnly() {
				checker := writeChecker
				switch attr.GetVerb() {
				case "create", "delete", "deletecollection":
					checker = installChecker
				}
				if checker == nil {
					return authorizer.DecisionDeny, "no settings write checker is configured", nil
				}
				return checker(ctx, user, pluginID)
			}
			return appAccess(ctx, user, pluginID)
		},
	)
}
