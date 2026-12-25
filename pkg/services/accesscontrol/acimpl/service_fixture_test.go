package acimpl

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/iam"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/permreg"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

func setupServiceWithFakeStore(t *testing.T, store accesscontrol.Store) *Service {
	svc, err := ProvideOSSService(
		setting.NewCfg(), store, resourcepermissions.NewActionSetService(), localcache.ProvideService(),
		featuremgmt.WithFeatures(featuremgmt.FlagZanzanaMergeUserPermissions), tracing.InitializeTracerForTest(),
		nil, permreg.ProvidePermissionRegistry(), nil, iam.Features{}, nil, nil,
	)
	require.NoError(t, err)
	return svc
}
