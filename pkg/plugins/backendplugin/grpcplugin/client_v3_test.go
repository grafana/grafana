package grpcplugin

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	pluginsdk "github.com/grafana/grafana-plugin-sdk-go/backend/grpcplugin"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	v3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
)

func TestPluginSetIncludesV3Services(t *testing.T) {
	services := pluginSet[pluginsdk.ProtocolVersion]
	require.Contains(t, services, "v3-admit")
	require.Contains(t, services, "v3-convert")
	require.Contains(t, services, "v3-route")
	require.Contains(t, services, "v3-data")
	require.Contains(t, services, "v3-health")
	require.Contains(t, services, "v3-metrics")
}

func TestLoadClientV3(t *testing.T) {
	t.Run("loads the available services", func(t *testing.T) {
		protocol := &testClientProtocol{plugins: map[string]any{
			"v3-admit":   pluginproto.NewAdmissionServiceClient(nil),
			"v3-convert": pluginproto.NewConversionServiceClient(nil),
			"v3-route":   pluginproto.NewRouteServiceClient(nil),
			"v3-data":    pluginproto.NewDataServiceClient(nil),
			"v3-health":  pluginproto.NewHealthServiceClient(nil),
			"v3-metrics": pluginproto.NewMetricsServiceClient(nil),
		}}

		client := loadClientV3(protocol)

		require.NotNil(t, client)
		require.Implements(t, (*v3.Client)(nil), client)
	})

	t.Run("keeps legacy plugins working", func(t *testing.T) {
		client := loadClientV3(&testClientProtocol{dispenseErr: errors.New("not available")})

		require.Nil(t, client)
	})
}

type testClientProtocol struct {
	plugins     map[string]any
	dispenseErr error
}

func (*testClientProtocol) Close() error { return nil }

func (c *testClientProtocol) Dispense(key string) (any, error) {
	if c.dispenseErr != nil {
		return nil, c.dispenseErr
	}
	return c.plugins[key], nil
}

func (*testClientProtocol) Ping() error { return nil }
