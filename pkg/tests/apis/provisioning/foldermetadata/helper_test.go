package foldermetadata

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
	"github.com/grafana/grafana/pkg/tests/apiserver"
)

var gitEnv common.InProcessGitEnv

func newGitHelper(t *testing.T, githubClient *http.Client) *common.GitTestHelper {
	t.Helper()
	return gitEnv.New(t, []string{"git", "github", "local"}, githubClient)
}

func TestMain(m *testing.M) {
	gitEnv.RunTestMain(m)
}

func newHelper(t *testing.T) *common.ProvisioningTestHelper {
	t.Helper()
	return common.NewInProcess(t, []string{"git", "github", "local"}, nil)
}

func postPermissions(t *testing.T, helper *common.ProvisioningTestHelper, path string, body any) (map[string]any, int, error) {
	t.Helper()
	result := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User: helper.Users.Admin, Method: http.MethodPost, Path: path, Body: common.AsJSON(body),
	}, &map[string]any{})
	if result.Response.StatusCode != http.StatusOK {
		return nil, result.Response.StatusCode, fmt.Errorf("POST %s: %s", path, result.Body)
	}
	return *result.Result, result.Response.StatusCode, nil
}
