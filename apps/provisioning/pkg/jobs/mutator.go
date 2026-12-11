package jobs

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/apiserver/pkg/admission"

	"github.com/grafana/authlib/types"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

// LabelRepository contains the repository name as a label. This allows label selectors to find
// the active and the archived jobs of a repository.
const LabelRepository = "provisioning.grafana.app/repository"

// AdmissionMutator names a Job and attributes it to the acting user at creation time.
//
// Attribution comes from the request identity so clients cannot spoof it. The
// provisioning service may preserve webhook attribution, but never its email,
// so background and webhook jobs keep the default commit author.
type AdmissionMutator struct{}

// NewAdmissionMutator creates a new job admission mutator.
func NewAdmissionMutator() *AdmissionMutator {
	return &AdmissionMutator{}
}

// Mutate sets the name and repository label, and stamps the author annotations, on Job creation.
func (m *AdmissionMutator) Mutate(ctx context.Context, a admission.Attributes, o admission.ObjectInterfaces) error {
	if a.GetOperation() != admission.Create {
		return nil
	}

	job, ok := a.GetObject().(*provisioning.Job)
	if !ok {
		return fmt.Errorf("expected job, got %T", a.GetObject())
	}

	// A job without a repository or an action is left for the validator to reject.
	if job.Spec.Repository != "" && job.Spec.Action != "" {
		// Generate the job name to prevent duplicates
		job.Name = generateJobName(job)

		if job.Labels == nil {
			job.Labels = map[string]string{}
		}
		job.Labels[LabelRepository] = job.Spec.Repository
	}

	if job.Annotations == nil {
		job.Annotations = map[string]string{}
	}
	// Never let a caller set the email annotation
	delete(job.Annotations, AnnoAuthorEmail)

	requester, err := identity.GetRequester(ctx)
	isUser := err == nil && requester.IsIdentityType(types.TypeUser)

	if isUser {
		job.Annotations[AnnoAuthor] = requester.GetName()
		job.Annotations[AnnoAuthorEmail] = requester.GetEmail()
		job.Annotations[AnnoAuthorID] = requester.GetUID()
		job.Annotations[AnnoAuthorOrigin] = "Grafana"
		return nil
	}

	info, hasInfo := types.AuthInfoFrom(ctx)
	isProvisioningService := hasInfo && identity.IsProvisioningServiceIdentity(info)

	if isProvisioningService {
		if job.Annotations[AnnoAuthorOrigin] == "" {
			job.Annotations[AnnoAuthorOrigin] = "Grafana"
		}
		return nil
	}

	delete(job.Annotations, AnnoAuthor)
	delete(job.Annotations, AnnoAuthorID)
	delete(job.Annotations, AnnoAuthorOrigin)

	return nil
}

func generateJobName(job *provisioning.Job) string {
	repo := job.Spec.Repository
	switch job.Spec.Action {
	case provisioning.JobActionMigrate, provisioning.JobActionPull:
		// Pull and migrate jobs must never run at the same time so they share a name and the spec tells them apart.
		return repo + "-sync"
	case provisioning.JobActionPullRequest:
		var pr int
		if job.Spec.PullRequest != nil {
			pr = job.Spec.PullRequest.PR
		}
		// Many pull requests can be queued at the same time. They need different names.
		return fmt.Sprintf("%s-pr-%d", repo, pr)
	case provisioning.JobActionTest:
		// Test jobs exist to create concurrent load, so many must be queued on one repository.
		// A random suffix avoids the name collision of a fixed name.
		return fmt.Sprintf("%s-test-%s", repo, rand.String(8))
	default:
		return fmt.Sprintf("%s-%s", repo, job.Spec.Action)
	}
}
