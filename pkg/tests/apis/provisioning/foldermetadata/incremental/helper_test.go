package incremental

import (
	"testing"

	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
)

var gitEnv common.InProcessGitEnv

func newGitHelper(t *testing.T) *common.GitTestHelper {
	t.Helper()
	return gitEnv.New(t, []string{"git"}, nil)
}

func TestMain(m *testing.M) {
	gitEnv.RunTestMain(m)
}
