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
	// uncached decides denied change sets again without the access checker's
	// caches, for the shadow's denials metric.
	uncached resources.ChangeSetDecider
	metrics  *resources.ChangeSetShadowMetrics
	timeout  time.Duration
}

// newFilesChangeSetShadow returns nil when deps has no access client: without
// one there is no change set authorizer, and the shadow mode is skipped.
func newFilesChangeSetShadow(deps APIServerDeps) *filesChangeSetShadow {
	if deps.AccessClient == nil {
		return nil
	}
	return &filesChangeSetShadow{
		authorizer: authz.NewAuthorizer(deps.AccessClient, nil),
		uncached:   authz.NewAuthorizer(resources.UncachedBatchChecker(deps.AccessClient), nil),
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

// FilesAuthorizer returns the files authorizer of the request, built the same
// way in every mode, and records the mode the request runs in.
func (p *filesAuthorizerProvider) FilesAuthorizer(ctx context.Context, cfg *provisioning.Repository, reader repository.Reader, clients resources.ResourceClients, folders resources.FolderAncestorFinder) resources.Authorizer {
	authorizer := resources.NewFilesAuthorizer(cfg, reader, p.access, p.fallback, clients, folders)
	mode, reason := changeSetAuthzModeFor(ctx, cfg.Namespace)
	switch mode {
	case changeSetAuthzShadow:
		// Without an access client, shadow behaves as disabled.
		if p.changeSets == nil {
			p.modes.record(changeSetAuthzFiles, changeSetAuthzDisabled, changeSetAuthzReasonMissingAccessClient)
			return authorizer
		}
		p.modes.record(changeSetAuthzFiles, mode, reason)
		// The files authorizer still decides; the change set of each write is
		// evaluated next to it, with a producer for this request.
		producer := resources.NewChangeSetProducer(reader, clients)
		return resources.NewChangeSetShadow(p.changeSets.authorizer, p.changeSets.uncached, producer, p.changeSets.metrics, p.changeSets.timeout).Authorizer(authorizer)
	case changeSetAuthzEnabled:
		// The change set authorizer does not decide yet: enabled behaves as
		// disabled.
		p.modes.record(changeSetAuthzFiles, changeSetAuthzDisabled, changeSetAuthzReasonNotAvailable)
		return authorizer
	default:
		p.modes.record(changeSetAuthzFiles, mode, reason)
		return authorizer
	}
}
