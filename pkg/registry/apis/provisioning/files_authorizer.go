package provisioning

import (
	"context"

	"github.com/grafana/grafana/apps/provisioning/pkg/apis/auth"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

// FilesAuthorizerProvider returns the authorizer of one files API request.
type FilesAuthorizerProvider interface {
	FilesAuthorizer(ctx context.Context, cfg *provisioning.Repository, reader repository.Reader, clients resources.ResourceClients, folders resources.FolderAncestorFinder) resources.Authorizer
}

// filesAuthorizerProvider builds the authorizer of each files request for the
// mode of the provisioning.changeSetAuthz feature flag.
type filesAuthorizerProvider struct {
	access   auth.AccessChecker
	fallback auth.AccessChecker
}

// newFilesAuthorizerProvider authorizes folders and resources with
// accessWithAdmin, and falls back to fallback where no folder permission can
// apply (see resources.NewFilesAuthorizer).
func (b *APIBuilder) newFilesAuthorizerProvider(fallback auth.AccessChecker) *filesAuthorizerProvider {
	return &filesAuthorizerProvider{access: b.accessWithAdmin, fallback: fallback}
}

func (p *filesAuthorizerProvider) FilesAuthorizer(ctx context.Context, cfg *provisioning.Repository, reader repository.Reader, clients resources.ResourceClients, folders resources.FolderAncestorFinder) resources.Authorizer {
	switch changeSetAuthzModeFor(ctx, cfg.Namespace) {
	case changeSetAuthzShadow, changeSetAuthzEnabled:
		// The change set authorizer is not wired in yet, so these modes use the existing
		// authorizer, as disabled does.
		fallthrough
	default:
		return resources.NewFilesAuthorizer(cfg, reader, p.access, p.fallback, clients, folders)
	}
}
