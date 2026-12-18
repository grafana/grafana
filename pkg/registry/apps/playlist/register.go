package playlist

import (
	"context"
	"fmt"

	"k8s.io/apiserver/pkg/authorization/authorizer"
	restclient "k8s.io/client-go/rest"

	authlib "github.com/grafana/authlib/types"
	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"

	"github.com/grafana/grafana/apps/playlist/pkg/apis/manifestdata"
	playlistv0alpha1 "github.com/grafana/grafana/apps/playlist/pkg/apis/playlist/v0alpha1"
	playlistv1 "github.com/grafana/grafana/apps/playlist/pkg/apis/playlist/v1"
	playlistapp "github.com/grafana/grafana/apps/playlist/pkg/app"
	v3manifestdata "github.com/grafana/grafana/apps/playlist/pkg/v3apis/manifestdata"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/v3/appadapter"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	roleauthorizer "github.com/grafana/grafana/pkg/services/apiserver/auth/authorizer"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
)

var (
	_ appsdkapiserver.AppInstaller = (*AppInstaller)(nil)
	_ appadapter.V3Installer       = (*AppInstaller)(nil)
)

type AppInstaller struct {
	appsdkapiserver.AppInstaller
	accessClient authlib.AccessClient
	logger       log.Logger
}

func RegisterAppInstaller(
	cfg *setting.Cfg,
	accessControlService accesscontrol.Service,
	accessClient authlib.AccessClient,
) (*AppInstaller, error) {
	if err := DeclareFixedRoles(accessControlService); err != nil {
		return nil, fmt.Errorf("declaring fixed roles: %w", err)
	}
	return NewAppInstaller(accessClient, cfg.EnablePlaylistsReconciler)
}

func NewAppInstaller(accessClient authlib.AccessClient, enableReconcilers bool) (*AppInstaller, error) {
	installer := &AppInstaller{
		accessClient: accessClient,
		logger:       log.New("playlist.api"),
	}
	provider := NewProvider()
	appConfig := app.Config{
		KubeConfig:   restclient.Config{}, // this will be overridden by the installer's InitializeApp method
		ManifestData: *manifestdata.LocalManifest().ManifestData,
	}
	i, err := appsdkapiserver.NewDefaultAppInstaller(provider, appConfig, &manifestdata.GoTypeAssociator{})
	if err != nil {
		return nil, err
	}
	installer.AppInstaller = i

	return installer, nil
}

// V3App is the playlist app as grafana-plugin-sdk-go/v3 handlers, which the
// router serves.
func (p *AppInstaller) V3App() appadapter.V3App {
	return v3App()
}

// NewProvider returns the playlist app for the embedded API server, which
// serves its v3 handlers.
func NewProvider() app.Provider {
	kinds := []resource.Kind{playlistv0alpha1.PlaylistKind(), playlistv1.PlaylistKind()}
	return appadapter.NewProvider(manifestdata.LocalManifest(), nil, v3App(), kinds)
}

func v3App() appadapter.V3App {
	return appadapter.V3App{
		Manifest: v3manifestdata.LocalManifest(),
		Handlers: func(resourceclient.APIClient) (plugin.Handlers, error) { return playlistapp.New(), nil },
	}
}

func (p *AppInstaller) GetAuthorizer() authorizer.Authorizer {
	return authorizer.AuthorizerFunc(
		func(ctx context.Context, attr authorizer.Attributes) (authorizer.Decision, string, error) {
			if !attr.IsResourceRequest() {
				return authorizer.DecisionNoOpinion, "", nil
			}

			user, err := identity.GetRequester(ctx)
			if err != nil {
				return authorizer.DecisionDeny, "valid user is required", err
			}

			if !openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagPlaylistsRBAC, false, openfeature.TransactionContext(ctx)) {
				// Hotfix: grant None-role users viewer-level access until the toggle is enabled.
				// Other roles use the legacy org-role rules. Multi-tenant API servers have no
				// role authorizer in their chain, so the rules are applied here.
				if user.GetOrgRole() != org.RoleNone {
					//nolint:staticcheck // legacy path behind the toggle
					return roleauthorizer.NewRoleAuthorizer().Authorize(ctx, attr)
				}
				switch attr.GetVerb() {
				case "get", "list", "watch":
					return authorizer.DecisionAllow, "", nil
				default:
					return authorizer.DecisionNoOpinion, "", nil
				}
			}

			switch attr.GetVerb() {
			case "get", "list", "watch", "create", "update", "patch", "delete", "deletecollection":
			default:
				return authorizer.DecisionDeny, "unsupported verb: " + attr.GetVerb(), nil
			}

			res, err := p.accessClient.Check(ctx, user, authlib.CheckRequest{
				Verb:      attr.GetVerb(),
				Group:     attr.GetAPIGroup(),
				Resource:  attr.GetResource(),
				Namespace: attr.GetNamespace(),
			}, "")
			if err != nil {
				p.logger.Error("failed to evaluate permission", "error", err)
				return authorizer.DecisionDeny, "permission evaluation failed", err
			}
			if !res.Allowed {
				return authorizer.DecisionDeny, "insufficient permissions", nil
			}

			return authorizer.DecisionAllow, "", nil
		},
	)
}
