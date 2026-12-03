package provisioning

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/grafana/grafana/apps/provisioning/pkg/apis/auth"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/converge/authz"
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
	// changeSets is nil when there is no change set authorizer.
	changeSets *filesChangeSetShadow
	// modes counts the mode each request runs in; nil counts nothing.
	modes *changeSetAuthzModes
}

// filesChangeSetShadow is what the shadow mode of provisioning.changeSetAuthz
// evaluates next to the files authorizer.
type filesChangeSetShadow struct {
	authorizer resources.ChangeSetDecider
	metrics    *resources.ChangeSetShadowMetrics
	timeout    time.Duration
}

// newFilesChangeSetShadow returns nil when deps has no access client: without
// one there is no change set authorizer, and the shadow mode is skipped.
func newFilesChangeSetShadow(deps APIServerDeps) *filesChangeSetShadow {
	if deps.AccessClient == nil {
		return nil
	}
	return &filesChangeSetShadow{
		authorizer: authz.NewAuthorizer(deps.AccessClient, nil),
		// Every registered version builds its own collectors on the shared registry.
		metrics: resources.NewChangeSetShadowMetrics(prometheus.WrapRegistererWith(prometheus.Labels{"api_version": deps.GroupVersion.Version}, deps.Registry)),
		timeout: resources.DefaultChangeSetShadowTimeout,
	}
}

// newFilesAuthorizerProvider returns the provider of the files authorizers,
// built with accessWithAdmin and fallback.
func (b *APIBuilder) newFilesAuthorizerProvider(fallback auth.AccessChecker) *filesAuthorizerProvider {
	return &filesAuthorizerProvider{access: b.accessWithAdmin, fallback: fallback, changeSets: b.changeSets, modes: b.changeSetAuthzModes}
}

// FilesAuthorizer returns the authorizer of the request for the mode it runs
// in, and records that mode.
func (p *filesAuthorizerProvider) FilesAuthorizer(ctx context.Context, cfg *provisioning.Repository, reader repository.Reader, clients resources.ResourceClients, folders resources.FolderAncestorFinder) resources.Authorizer {
	authorizer := resources.NewFilesAuthorizer(cfg, reader, p.access, p.fallback, clients, folders)
	mode, reason := changeSetAuthzModeFor(ctx, cfg.Namespace)
	switch mode {
	case changeSetAuthzShadow:
		// Without an access client there is no change set authorizer, so the existing
		// authorizer decides alone, as with disabled.
		if p.changeSets == nil {
			p.modes.record(changeSetAuthzFiles, changeSetAuthzDisabled, changeSetAuthzReasonMissingAccessClient)
			return authorizer
		}
		p.modes.record(changeSetAuthzFiles, mode, reason)
		producer := resources.NewChangeSetProducer(reader, clients)
		return resources.NewChangeSetShadow(p.changeSets.authorizer, producer, p.changeSets.metrics, p.changeSets.timeout).Authorizer(authorizer)
	case changeSetAuthzEnabled:
		// The files API does not enforce the change set authorizer yet, so enabled uses
		// the existing authorizer, as disabled does.
		p.modes.record(changeSetAuthzFiles, changeSetAuthzDisabled, changeSetAuthzReasonNotAvailable)
		return authorizer
	default:
		p.modes.record(changeSetAuthzFiles, mode, reason)
		return authorizer
	}
}
