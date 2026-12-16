package provisioning

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/grafana/grafana-app-sdk/logging"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/setting"
)

type JobQueueGetter interface {
	GetJobQueue() jobs.Queue
}

type jobsConnector struct {
	statusPatcherProvider StatusPatcherProvider
	jobs                  JobQueueGetter
	historic              jobs.HistoryReader
	// maxBodySize caps the size in bytes of a job request body.
	maxBodySize int64
}

// NewJobsConnector creates the /repositories/<repo>/jobs endpoint.
// This is another entrance point to accessing jobs (/jobs)
// Any job validation should be added to the Job admission validators so both endpoints can share validations
func NewJobsConnector(
	statusPatcherProvider StatusPatcherProvider,
	jobs JobQueueGetter,
	historic jobs.HistoryReader,
) *jobsConnector {
	return &jobsConnector{
		statusPatcherProvider: statusPatcherProvider,
		jobs:                  jobs,
		historic:              historic,
		maxBodySize:           setting.ProvisioningMaxJobBodySizeDefault,
	}
}

func (c *jobsConnector) SetMaxBodySize(maxBodySize int64) {
	if maxBodySize <= 0 {
		maxBodySize = setting.ProvisioningMaxJobBodySizeDefault
	}
	c.maxBodySize = maxBodySize
}

func (*jobsConnector) New() runtime.Object {
	return &provisioning.Repository{}
}

func (*jobsConnector) Destroy() {}

func (*jobsConnector) ProducesMIMETypes(verb string) []string {
	return []string{"application/json"}
}

func (c *jobsConnector) ProducesObject(verb string) any {
	return &provisioning.Job{}
}

func (*jobsConnector) ConnectMethods() []string {
	return []string{http.MethodPost, http.MethodGet}
}

func (*jobsConnector) NewConnectOptions() (runtime.Object, bool, string) {
	return nil, true, "" // path -> uid
}

func (c *jobsConnector) Connect(
	ctx context.Context,
	name string,
	opts runtime.Object,
	responder rest.Responder,
) (http.Handler, error) {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := fmt.Sprintf("/%s/jobs/", name)
		idx := strings.Index(r.URL.Path, prefix)

		if r.Method == http.MethodGet {
			c.handleGetJob(ctx, r.URL.Path, name, prefix, idx, responder)
			return
		}

		if idx > 0 {
			responder.Error(apierrors.NewBadRequest("can not post to a job UID"))
			return
		}

		spec := provisioning.JobSpec{}
		if err := unmarshalJSON(r, c.maxBodySize, &spec); err != nil {
			logger := logging.FromContext(ctx).With("logger", "jobs-connector", "repository_name", name)
			logger.Warn("failed to decode job request", "error", err, "content_length", r.ContentLength)
			responder.Error(newDecodeError("provisioning.Job", err))
			return
		}
		spec.Repository = name

		c.handleCreateJob(ctx, name, spec, responder)
	}), nil
}

// handleGetJob serves GET requests for job history — either a single job by
// UID or the recent jobs list for a repository.
// The namespace is resolved from the request context so that callers can
// retrieve job results even when the repository has been deleted (e.g. orphan
// cleanup jobs).
func (c *jobsConnector) handleGetJob(ctx context.Context, urlPath, name, prefix string, idx int, responder rest.Responder) {
	ns, ok := request.NamespaceFrom(ctx)
	if !ok {
		responder.Error(apierrors.NewBadRequest("missing namespace"))
		return
	}

	if idx > 0 {
		jobUID := urlPath[idx+len(prefix):]
		if !ValidUUID(jobUID) {
			responder.Error(apierrors.NewBadRequest(fmt.Sprintf("invalid job uid: %s", jobUID)))
			return
		}
		job, err := c.historic.GetJob(ctx, ns, name, jobUID)
		if err != nil {
			responder.Error(err)
			return
		}
		responder.Object(http.StatusOK, job)
		return
	}

	recent, err := c.historic.RecentJobs(ctx, ns, name)
	if err != nil {
		responder.Error(err)
		return
	}
	responder.Object(http.StatusOK, recent)
}

// handleCreateJob handles POST requests to create a new job for a repository.
// Rely on validation during Admission (i.e. during Insert) - which is shared with the /jobs endpoint
func (c *jobsConnector) handleCreateJob(ctx context.Context, name string, spec provisioning.JobSpec, responder rest.Responder) {
	ns, ok := request.NamespaceFrom(ctx)
	if !ok {
		responder.Error(apierrors.NewBadRequest("missing namespace"))
		return
	}

	job, err := c.jobs.GetJobQueue().Insert(ctx, ns, spec)
	if err != nil {
		responder.Error(err)
		return
	}

	if spec.Pull != nil {
		// The patcher only uses the name and namespace, so the repository is not read again.
		repo := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
		err = c.statusPatcherProvider.GetStatusPatcher().Patch(ctx, repo,
			map[string]interface{}{
				"op":    "replace",
				"path":  "/status/sync/state",
				"value": provisioning.JobStatePending,
			},
			map[string]interface{}{
				"op":    "replace",
				"path":  "/status/sync/started",
				"value": int64(0),
			},
		)
		if err != nil {
			responder.Error(err)
			return
		}
	}

	responder.Object(http.StatusAccepted, job)
}

var (
	_ rest.Connecter       = (*jobsConnector)(nil)
	_ rest.Storage         = (*jobsConnector)(nil)
	_ rest.StorageMetadata = (*jobsConnector)(nil)
)

// ValidUUID ensures the ID is valid for a blob.
// The ID is always a UUID. As such, this checks for something that can resemble a UUID.
// This does not check for the ID to be an actual UUID, as the blob store may change their ID format, which we do not wish to stand in the way of.
func ValidUUID(id string) bool {
	for _, c := range id {
		// [a-zA-Z0-9\-] are valid characters.
		az := c >= 'a' && c <= 'z'
		AZ := c >= 'A' && c <= 'Z'
		digit := c >= '0' && c <= '9'
		if !az && !AZ && !digit && c != '-' {
			return false
		}
	}
	return true
}
