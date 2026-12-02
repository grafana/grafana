package grpcplugin

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/plugins"
)

func TestHandleGrpcStatusErrorPublicMessage(t *testing.T) {
	const generic = "An error occurred within the plugin"
	grpcErr := grpcstatus.Error(codes.Unknown, "permission denied for table foo")

	t.Run("exposes the plugin message for plugin and downstream sources", func(t *testing.T) {
		for _, source := range []backend.ErrorSource{backend.ErrorSourcePlugin, backend.ErrorSourceDownstream} {
			err := handleGrpcStatusError(context.Background(), source, grpcErr)
			require.ErrorIs(t, err, plugins.ErrPluginRequestFailureErrorBase)
			require.Equal(t, generic+": permission denied for table foo", asPublicMessage(t, err))
		}
	})

	t.Run("empty plugin message keeps the generic message", func(t *testing.T) {
		err := handleGrpcStatusError(context.Background(), backend.ErrorSourceDownstream, grpcstatus.Error(codes.Unknown, " \n"))
		require.Equal(t, generic, asPublicMessage(t, err))
	})

	t.Run("unclassified source is not exposed", func(t *testing.T) {
		err := handleGrpcStatusError(context.Background(), backend.ErrorSource("other"), grpcErr)
		require.NotErrorIs(t, err, plugins.ErrPluginRequestFailureErrorBase)
	})
}

func asPublicMessage(t *testing.T, err error) string {
	t.Helper()
	var e errutil.Error
	require.ErrorAs(t, err, &e)
	return e.Public().Message
}

func TestSanitizePluginMessage(t *testing.T) {
	require.Equal(t, "a b", sanitizePluginMessage("a\nb"))
	require.Equal(t, "ab", sanitizePluginMessage("a\x00b"))
	require.Equal(t, "abc", sanitizePluginMessage("a\x07b\x7fc"))
	require.Equal(t, "ok", sanitizePluginMessage("  ok \r\n"))
	require.Equal(t, "ab", sanitizePluginMessage("a\xffb"))
	require.Empty(t, sanitizePluginMessage("\x00\n\t"))

	long := sanitizePluginMessage(strings.Repeat("é", 2000))
	require.Equal(t, maxPublicPluginMessageLen, len([]rune(long)))
}

func TestQueryDataUnclassifiedError(t *testing.T) {
	run := func(err error) error {
		c := &ClientV2{DataClient: fakeDataClient{err: err}}
		_, qErr := c.QueryData(context.Background(), &backend.QueryDataRequest{})
		return qErr
	}

	t.Run("plain plugin error exposes its message", func(t *testing.T) {
		err := run(grpcstatus.Error(codes.Unknown, "permission denied for table foo"))
		require.ErrorIs(t, err, plugins.ErrPluginRequestFailureErrorBase)
		require.Equal(t, "An error occurred within the plugin: permission denied for table foo", asPublicMessage(t, err))
	})

	t.Run("transport error stays generic", func(t *testing.T) {
		err := run(grpcstatus.Error(codes.Internal, "transport detail"))
		var e errutil.Error
		require.False(t, errors.As(err, &e))
	})
}

type fakeResourceClient struct {
	pluginv2.ResourceClient
	err error
}

func (f fakeResourceClient) CallResource(context.Context, *pluginv2.CallResourceRequest, ...grpc.CallOption) (grpc.ServerStreamingClient[pluginv2.CallResourceResponse], error) {
	return nil, f.err
}

func TestCallResourceErrorExposesPluginMessage(t *testing.T) {
	call := func(err error) error {
		c := &ClientV2{ResourceClient: fakeResourceClient{err: err}}
		return c.CallResource(context.Background(), &backend.CallResourceRequest{}, backend.CallResourceResponseSenderFunc(func(*backend.CallResourceResponse) error { return nil }))
	}

	err := call(grpcstatus.Error(codes.Unknown, "no labels found"))
	require.ErrorIs(t, err, plugins.ErrPluginRequestFailureErrorBase)
	require.Equal(t, "An error occurred within the plugin: no labels found", asPublicMessage(t, err))

	var e errutil.Error
	require.False(t, errors.As(call(errors.New("local failure")), &e))
}

type fakeDiagnosticsClient struct {
	pluginv2.DiagnosticsClient
	err error
}

func (f fakeDiagnosticsClient) CheckHealth(context.Context, *pluginv2.CheckHealthRequest, ...grpc.CallOption) (*pluginv2.CheckHealthResponse, error) {
	return nil, f.err
}

func TestCheckHealthErrorExposesPluginMessage(t *testing.T) {
	check := func(err error) error {
		c := &ClientV2{DiagnosticsClient: fakeDiagnosticsClient{err: err}}
		_, cErr := c.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
		return cErr
	}

	err := check(grpcstatus.Error(codes.Unknown, "invalid credentials"))
	require.ErrorIs(t, err, plugins.ErrPluginHealthCheck)
	require.Equal(t, "Plugin health check failed: invalid credentials", asPublicMessage(t, err))

	var e errutil.Error
	require.False(t, errors.As(check(grpcstatus.Error(codes.Internal, "transport detail")), &e))
}
