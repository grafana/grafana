package folder

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/services/apiserver"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

type serverSearch struct{ resource.ResourceClient }

type loopbackProvider struct{ apiserver.RestConfigProvider }

func TestInProcessServiceIsOptIn(t *testing.T) {
	cfg := setting.NewCfg()
	require.True(t, ProvideInProcessService(cfg, loopbackProvider{}, nil, nil, nil, nil).IsDisabled())

	cfg.FolderCascadeDeleteInProcess = true
	require.False(t, ProvideInProcessService(cfg, loopbackProvider{}, nil, nil, nil, nil).IsDisabled())
}

func TestServerSearchReplacesTheDialedClient(t *testing.T) {
	search := &serverSearch{}
	got, closeSearch, err := Server{Search: search}.searchClient(&runner.Runtime{})
	require.NoError(t, err)
	require.Same(t, search, got)
	closeSearch()
}
