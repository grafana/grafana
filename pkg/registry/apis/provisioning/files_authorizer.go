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
	return &filesAuthorizerProvider{access: b.accessWithAdmin, fallback: fallback, changeSets: b.changeSets}
}

// FilesAuthorizer returns the files authorizer of the request, built the same
// way in every mode.
func (p *filesAuthorizerProvider) FilesAuthorizer(ctx context.Context, cfg *provisioning.Repository, reader repository.Reader, clients resources.ResourceClients, folders resources.FolderAncestorFinder) resources.Authorizer {
	authorizer := resources.NewFilesAuthorizer(cfg, reader, p.access, p.fallback, clients, folders)
	switch changeSetAuthzModeFor(ctx, cfg.Namespace) {
	case changeSetAuthzShadow:
		// Without an access client, shadow behaves as disabled.
		if p.changeSets == nil {
			return authorizer
		}
		// The files authorizer still decides; the change set of each write is
		// evaluated next to it, with a producer for this request.
		producer := resources.NewChangeSetProducer(reader, clients)
		return resources.NewChangeSetShadow(p.changeSets.authorizer, producer, p.changeSets.metrics, p.changeSets.timeout).Authorizer(authorizer)
	case changeSetAuthzEnabled:
		// The change set authorizer does not decide yet: enabled behaves as
		// disabled.
		fallthrough
	default:
		return authorizer
	}
}
