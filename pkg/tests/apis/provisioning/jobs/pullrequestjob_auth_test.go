package jobs

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
)

func TestIntegrationProvisioning_PullRequestJobRejected(t *testing.T) {
	helper := sharedHelper(t)

	const repo = "pr-job-rejected-test"
	testRepo := common.TestRepo{
		Name:       repo,
		SyncTarget: "folder",
		Copies:     map[string]string{},
	}
	helper.CreateLocalRepo(t, testRepo)

	helper.RequireRepoDashboardCount(t, repo, 0)
	helper.RequireRepoFolderCount(t, repo, 1)

	body := common.AsJSON(provisioning.JobSpec{
		Action: provisioning.JobActionPullRequest,
		PullRequest: &provisioning.PullRequestJobOptions{
			PR:  123,
			Ref: "test-ref",
		},
	})

	t.Run("admin cannot create pull request job", func(t *testing.T) {
		var statusCode int
		result := helper.AdminREST.Post().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("jobs").
			Body(body).
			SetHeader("Content-Type", "application/json").
			Do(t.Context()).StatusCode(&statusCode)

		require.Error(t, result.Error(), "admin should not be able to create pull request job")
		require.Equal(t, http.StatusUnprocessableEntity, statusCode, "should return 422 Unprocessable Entity")
		require.True(t, apierrors.IsInvalid(result.Error()), "error should be invalid")
	})

	t.Run("editor cannot create pull request job", func(t *testing.T) {
		var statusCode int
		result := helper.EditorREST.Post().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("jobs").
			Body(body).
			SetHeader("Content-Type", "application/json").
			Do(t.Context()).StatusCode(&statusCode)

		require.Error(t, result.Error(), "editor should not be able to create pull request job")
		require.Equal(t, http.StatusUnprocessableEntity, statusCode, "should return 422 Unprocessable Entity")
		require.True(t, apierrors.IsInvalid(result.Error()), "error should be invalid")
	})

	t.Run("viewer cannot create pull request job", func(t *testing.T) {
		var statusCode int
		result := helper.ViewerREST.Post().
			Namespace("default").
			Resource("repositories").
			Name(repo).
			SubResource("jobs").
			Body(body).
			SetHeader("Content-Type", "application/json").
			Do(t.Context()).StatusCode(&statusCode)

		require.Error(t, result.Error(), "viewer should not be able to create pull request job")
		// Viewer is blocked at the API authorization layer (403) before reaching the connector
		require.Equal(t, http.StatusForbidden, statusCode, "should return 403 Forbidden")
		require.True(t, apierrors.IsForbidden(result.Error()), "error should be forbidden")
	})
}
