package modules

import (
	"testing"

	"github.com/grafana/dskit/services"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/log"
)

func TestAddDependency(t *testing.T) {
	m := New(log.NewNopLogger(), nil)

	m.AddDependency(Router, OperatorServer)
	m.AddDependency("extra", InstrumentationServer, GRPCServer)

	require.Equal(t, []string{InstrumentationServer, UnifiedBackend, OperatorServer}, m.dependencyMap[Router])
	require.Equal(t, []string{InstrumentationServer, GRPCServer}, m.dependencyMap["extra"])

	// The package-level defaults are shared by every manager and must not change.
	require.Equal(t, []string{InstrumentationServer, UnifiedBackend}, dependencyMap[Router])
	require.NotContains(t, dependencyMap, "extra")
}

func TestGRPCDrainHelpersWithLegacyInterfaces(t *testing.T) {
	m := New(log.NewNopLogger(), nil)
	registry := struct{ Registry }{Registry: m}
	deps := struct{ Dependencies }{}

	RegisterGRPCDrainOwner(registry, "owner")
	require.Empty(t, m.grpcDrainOwners)
	require.Nil(t, GRPCServerDrain(deps, "owner"))
}

func TestGRPCDrainOwner(t *testing.T) {
	const owner, other, unrelated = "owner", "other", "unrelated"
	for _, tt := range []struct {
		name    string
		targets []string
		optIn   []string
		deps    map[string][]string
		want    string
		wantErr string
	}{
		{
			name: "dedicated listener", targets: []string{owner, unrelated}, optIn: []string{owner, other}, want: owner,
			deps: map[string][]string{owner: {GRPCServer}, other: {GRPCServer}},
		},
		{
			name: "not opted in", targets: []string{owner},
			deps: map[string][]string{owner: {GRPCServer}},
		},
		{
			name: "shared across targets", targets: []string{owner, other}, optIn: []string{owner, other},
			deps: map[string][]string{owner: {GRPCServer}, other: {GRPCServer}},
		},
		{
			name: "shared with dependency", targets: []string{owner}, optIn: []string{owner},
			deps: map[string][]string{owner: {other, GRPCServer}, other: {GRPCServer}},
		},
		{
			name: "listener also targeted directly", targets: []string{owner, GRPCServer}, optIn: []string{owner},
			deps: map[string][]string{owner: {GRPCServer}},
		},
		{
			name: "unknown target", targets: []string{owner, "unknown"}, optIn: []string{owner},
			deps: map[string][]string{owner: {GRPCServer}}, wantErr: "unrecognised module name: unknown",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := New(log.NewNopLogger(), tt.targets).WithDependencies(tt.deps)
			for _, name := range []string{owner, other, unrelated} {
				m.RegisterModule(name, nil)
			}
			for _, name := range tt.optIn {
				RegisterGRPCDrainOwner(m, name)
			}
			var got string
			m.RegisterInvisibleModule(GRPCServer, func() (services.Service, error) {
				got = m.GRPCDrainOwner()
				return nil, nil
			})
			err := m.starting(t.Context())
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.want, got)
		})
	}
}
