package provisioning

import (
	"context"

	"k8s.io/apiserver/pkg/admission"

	appadmission "github.com/grafana/grafana/apps/provisioning/pkg/apis/admission"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	appjobs "github.com/grafana/grafana/apps/provisioning/pkg/jobs"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
)

// newJobValidator returns the validator that runs on every Job create and update, whether
// the job comes from the Job resource or from the repository jobs connector. The checks
// run in this order, and the first error wins:
//  1. the job spec is valid,
//  2. the user may queue the job,
//  3. the repository is in a state that accepts the job.
//
// **IMPORTANT**: Add any new job checks here, so that both entry points apply them.
func newJobValidator(
	supportedResources func() []provisioning.SupportedResource,
	perfTestingEnabled appjobs.PerfTestingEnabledFunc,
	exportEnabled func(ctx context.Context) bool,
	repos RepoGetter,
	newAuthorizer func(repos RepoGetter) appjobs.CreateAuthorizer,
) appadmission.Validator {
	repos = repoGetter{repos}
	return withRepositoryReads{appadmission.NewCombinedValidator(
		appjobs.NewAdmissionValidator(supportedResources, perfTestingEnabled, exportEnabled),
		appjobs.NewAuthzValidator(newAuthorizer(repos)),
		newRepositoryStateValidator(repos),
	)}
}

type repositoryReadsKey struct{}

type repositoryRead struct {
	repo repository.Repository
	err  error
}

// withRepositoryReads gives each Validate call its own list of repository reads.
type withRepositoryReads struct {
	appadmission.Validator
}

func (v withRepositoryReads) Validate(ctx context.Context, a admission.Attributes, o admission.ObjectInterfaces) error {
	reads := map[string]repositoryRead{}
	return v.Validator.Validate(context.WithValue(ctx, repositoryReadsKey{}, reads), a, o)
}

// repoGetter reads each repository once for each Validate call of withRepositoryReads.
type repoGetter struct {
	RepoGetter
}

// GetRepository is cached so different validators can get the repo once
func (g repoGetter) GetRepository(ctx context.Context, name string) (repository.Repository, error) {
	reads, ok := ctx.Value(repositoryReadsKey{}).(map[string]repositoryRead)
	if !ok {
		return g.RepoGetter.GetRepository(ctx, name)
	}
	if read, ok := reads[name]; ok {
		return read.repo, read.err
	}
	repo, err := g.RepoGetter.GetRepository(ctx, name)
	reads[name] = repositoryRead{repo: repo, err: err}
	return repo, err
}
