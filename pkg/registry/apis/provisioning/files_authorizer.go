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
	// modes counts the mode each request runs in; nil counts nothing.
	modes *changeSetAuthzModes
}

// newFilesAuthorizerProvider returns the provider of the files authorizers,
// built with accessWithAdmin and fallback.
func (b *APIBuilder) newFilesAuthorizerProvider(fallback auth.AccessChecker) *filesAuthorizerProvider {
	return &filesAuthorizerProvider{access: b.accessWithAdmin, fallback: fallback, modes: b.changeSetAuthzModes}
}

// FilesAuthorizer returns the authorizer of the request for the mode it runs
// in, and records that mode.
func (p *filesAuthorizerProvider) FilesAuthorizer(ctx context.Context, cfg *provisioning.Repository, reader repository.Reader, clients resources.ResourceClients, folders resources.FolderAncestorFinder) resources.Authorizer {
	mode, reason := changeSetAuthzModeFor(ctx, cfg.Namespace)
	switch mode {
	case changeSetAuthzShadow, changeSetAuthzEnabled:
		// The change set authorizer is not wired in yet, so these modes run as
		// disabled.
		p.modes.record(changeSetAuthzFiles, changeSetAuthzDisabled, changeSetAuthzReasonNotAvailable)
	default:
		p.modes.record(changeSetAuthzFiles, mode, reason)
	}
	return resources.NewFilesAuthorizer(cfg, reader, p.access, p.fallback, clients, folders)
}
