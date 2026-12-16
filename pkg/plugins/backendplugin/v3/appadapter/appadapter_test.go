package appadapter

import (
	"testing"

	"github.com/stretchr/testify/require"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v4/genproto/v3/plugin"
)

type dataHealthApp struct {
	fakeApp
	pluginproto.UnimplementedDataServiceServer
	pluginproto.UnimplementedHealthServiceServer
}

func TestHandlersBindsOptionalServices(t *testing.T) {
	app := &dataHealthApp{}
	handlers := Handlers(app)
	require.Same(t, app, handlers.DataQuery)
	require.NotNil(t, handlers.Health)
	require.NotNil(t, handlers.Admission)
	require.NotNil(t, handlers.Conversion)
	require.NotNil(t, handlers.RouteHandler)

	handlers = Handlers(&fakeApp{})
	require.Nil(t, handlers.DataQuery)
	require.Nil(t, handlers.Health)
}
