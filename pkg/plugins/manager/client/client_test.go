package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/stretchr/testify/require"
	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/backendplugin"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/plugins/manager/pluginfakes"
)

func TestQueryData(t *testing.T) {
	t.Run("Empty registry should return not registered error", func(t *testing.T) {
		registry := pluginfakes.NewFakePluginRegistry()
		client := ProvideService(registry)
		_, err := client.QueryData(t.Context(), &backend.QueryDataRequest{})
		require.Error(t, err)
		require.ErrorIs(t, err, plugins.ErrPluginNotRegistered)
	})

	t.Run("Non-empty registry", func(t *testing.T) {
		tcs := []struct {
			err               error
			expectedError     error
			shouldPassThrough bool
		}{
			{
				err:               plugins.ErrPluginUnavailable,
				expectedError:     plugins.ErrPluginUnavailable,
				shouldPassThrough: true,
			},
			{
				err:               plugins.ErrMethodNotImplemented,
				expectedError:     plugins.ErrMethodNotImplemented,
				shouldPassThrough: true,
			},
			{
				err:               errors.New("surprise surprise"),
				expectedError:     plugins.ErrPluginRequestFailureErrorBase,
				shouldPassThrough: false,
			},
			{
				err:               context.Canceled,
				expectedError:     plugins.ErrPluginRequestCanceledErrorBase,
				shouldPassThrough: false,
			},
			{
				err:               plugins.ErrPluginGrpcConnectionUnavailableBaseFn(t.Context()).Errorf("unavailable"),
				expectedError:     plugins.ErrPluginGrpcConnectionUnavailableBaseFn(t.Context()).Errorf("unavailable"),
				shouldPassThrough: true,
			},
			{
				err:               plugins.ErrPluginGrpcResourceExhaustedBase.Errorf("exhausted"),
				expectedError:     plugins.ErrPluginGrpcResourceExhaustedBase.Errorf("exhausted"),
				shouldPassThrough: true,
			},
		}

		for _, tc := range tcs {
			t.Run(fmt.Sprintf("Plugin client error %q should return expected error", tc.err), func(t *testing.T) {
				registry := pluginfakes.NewFakePluginRegistry()
				p := &plugins.Plugin{
					JSONData: plugins.JSONData{
						ID: "grafana",
					},
				}
				p.RegisterClient(&fakePluginBackend{
					qdr: func(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
						return nil, tc.err
					},
				})
				err := registry.Add(t.Context(), p)
				require.NoError(t, err)

				client := ProvideService(registry)
				_, err = client.QueryData(t.Context(), &backend.QueryDataRequest{
					PluginContext: backend.PluginContext{
						PluginID: "grafana",
					},
				})
				require.Error(t, err)
				if tc.shouldPassThrough {
					require.Equal(t, tc.err, err)
				} else {
					require.ErrorIs(t, err, tc.expectedError)
				}
			})
		}
	})
}

func TestQueryChunkedData(t *testing.T) {
	t.Run("Empty registry should return not registered error", func(t *testing.T) {
		registry := pluginfakes.NewFakePluginRegistry()
		c := ProvideService(registry)
		err := c.QueryChunkedData(t.Context(), &backend.QueryChunkedDataRequest{}, backend.NewChunkedDataWriter(backend.DataFrameFormat_ARROW, nil))
		require.ErrorIs(t, err, plugins.ErrPluginNotRegistered)
	})

	t.Run("Error classification matches QueryData", func(t *testing.T) {
		tcs := []struct {
			name              string
			err               error
			expectedError     error
			shouldPassThrough bool
		}{
			{
				name:              "plugin unavailable",
				err:               plugins.ErrPluginUnavailable,
				expectedError:     plugins.ErrPluginUnavailable,
				shouldPassThrough: true,
			},
			{
				name:              "method not implemented",
				err:               plugins.ErrMethodNotImplemented,
				expectedError:     plugins.ErrMethodNotImplemented,
				shouldPassThrough: true,
			},
			{
				name:              "generic error",
				err:               errors.New("boom"),
				expectedError:     plugins.ErrPluginRequestFailureErrorBase,
				shouldPassThrough: false,
			},
			{
				name:              "context canceled",
				err:               context.Canceled,
				expectedError:     plugins.ErrPluginRequestCanceledErrorBase,
				shouldPassThrough: false,
			},
			{
				name:              "grpc canceled",
				err:               grpcstatus.Error(grpccodes.Canceled, "canceled"),
				expectedError:     plugins.ErrPluginRequestCanceledErrorBase,
				shouldPassThrough: false,
			},
			{
				name:              "grpc connection unavailable",
				err:               plugins.ErrPluginGrpcConnectionUnavailableBaseFn(t.Context()).Errorf("unavailable"),
				expectedError:     plugins.ErrPluginGrpcConnectionUnavailableBaseFn(t.Context()).Errorf("unavailable"),
				shouldPassThrough: true,
			},
			{
				name:              "grpc resource exhausted",
				err:               plugins.ErrPluginGrpcResourceExhaustedBase.Errorf("exhausted"),
				expectedError:     plugins.ErrPluginGrpcResourceExhaustedBase.Errorf("exhausted"),
				shouldPassThrough: true,
			},
			{
				name:              "chunked frame conversion error",
				err:               chunked.ErrFrameConversion.Errorf("invalid arrow"),
				expectedError:     chunked.ErrFrameConversion,
				shouldPassThrough: true,
			},
		}

		for _, tc := range tcs {
			t.Run(tc.name, func(t *testing.T) {
				registry := pluginfakes.NewFakePluginRegistry()
				p := &plugins.Plugin{JSONData: plugins.JSONData{ID: "grafana"}}
				p.RegisterClient(&fakePluginBackend{
					qcd: func(context.Context, *backend.QueryChunkedDataRequest, backend.ChunkedDataWriter) error {
						return tc.err
					},
				})
				require.NoError(t, registry.Add(t.Context(), p))

				c := ProvideService(registry)
				err := c.QueryChunkedData(
					t.Context(),
					&backend.QueryChunkedDataRequest{PluginContext: backend.PluginContext{PluginID: "grafana"}},
					backend.NewChunkedDataWriter(backend.DataFrameFormat_ARROW, nil),
				)
				require.Error(t, err)
				if tc.shouldPassThrough {
					require.Equal(t, tc.err, err)
				} else {
					require.ErrorIs(t, err, tc.expectedError)
				}
			})
		}
	})
}

func TestCheckHealth(t *testing.T) {
	t.Run("empty plugin registry should return plugin not registered error", func(t *testing.T) {
		registry := pluginfakes.NewFakePluginRegistry()
		client := ProvideService(registry)
		_, err := client.CheckHealth(t.Context(), &backend.CheckHealthRequest{})
		require.Error(t, err)
		require.ErrorIs(t, err, plugins.ErrPluginNotRegistered)
	})

	t.Run("non-empty plugin registry", func(t *testing.T) {
		tcs := []struct {
			err           error
			expectedError error
		}{
			{
				err:           plugins.ErrPluginUnavailable,
				expectedError: plugins.ErrPluginUnavailable,
			},
			{

				err:           plugins.ErrMethodNotImplemented,
				expectedError: plugins.ErrMethodNotImplemented,
			},
			{
				err:           errors.New("surprise surprise"),
				expectedError: plugins.ErrPluginHealthCheck,
			},
			{
				err:           context.Canceled,
				expectedError: plugins.ErrPluginRequestCanceledErrorBase,
			},
		}

		for _, tc := range tcs {
			t.Run(fmt.Sprintf("Plugin client error %q should return expected error", tc.err), func(t *testing.T) {
				registry := pluginfakes.NewFakePluginRegistry()
				p := &plugins.Plugin{
					JSONData: plugins.JSONData{
						ID: "grafana",
					},
				}
				p.RegisterClient(&fakePluginBackend{
					chr: func(ctx context.Context, req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
						return nil, tc.err
					},
				})
				err := registry.Add(t.Context(), p)
				require.NoError(t, err)

				client := ProvideService(registry)
				_, err = client.CheckHealth(t.Context(), &backend.CheckHealthRequest{
					PluginContext: backend.PluginContext{
						PluginID: "grafana",
					},
				})
				require.Error(t, err)
				require.ErrorIs(t, err, tc.expectedError)
			})
		}
	})
}

func TestCallResource(t *testing.T) {
	registry := pluginfakes.NewFakePluginRegistry()
	p := &plugins.Plugin{
		JSONData: plugins.JSONData{
			ID: "pid",
		},
	}

	const backendResponse = "I am the backend"

	t.Run("Should strip request and response hop-by-hop headers", func(t *testing.T) {
		reqHeaders := map[string][]string{
			"Connection":       {"close, TE"},
			"Te":               {"foo", "bar, trailers"},
			"Proxy-Connection": {"should be deleted"},
			"Upgrade":          {"foo"},
			"X-Custom":         {"should not be deleted"},
		}

		resHeaders := make(map[string][]string, len(reqHeaders))
		for k, v := range reqHeaders {
			resHeaders[k] = v
		}

		req := &backend.CallResourceRequest{
			PluginContext: backend.PluginContext{
				PluginID: "pid",
			},
			Headers: reqHeaders,
		}

		responses := []*backend.CallResourceResponse{}
		sender := backend.CallResourceResponseSenderFunc(func(res *backend.CallResourceResponse) error {
			responses = append(responses, res)
			return nil
		})

		var actualReq *backend.CallResourceRequest
		p.RegisterClient(&fakePluginBackend{
			crr: func(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
				actualReq = req
				return sender.Send(&backend.CallResourceResponse{
					Headers: resHeaders,
					Status:  http.StatusOK,
					Body:    []byte(backendResponse),
				})
			},
		})
		err := registry.Add(t.Context(), p)
		require.NoError(t, err)

		client := ProvideService(registry)

		err = client.CallResource(t.Context(), req, sender)
		require.NoError(t, err)

		require.NotNil(t, actualReq)
		require.Len(t, actualReq.Headers, 1)
		require.Equal(t, "should not be deleted", actualReq.Headers["X-Custom"][0])

		require.Len(t, responses, 1)
		res := responses[0]
		require.Equal(t, http.StatusOK, res.Status)
		require.Equal(t, []byte(backendResponse), res.Body)
		require.Equal(t, "should not be deleted", actualReq.Headers["X-Custom"][0])
	})

	t.Run("Should strip request and response headers present in Connection", func(t *testing.T) {
		//nolint:gosec
		const fakeConnectionToken = "X-fake-Connection-Token"

		// someConnHeader is some arbitrary header to be declared as a hop-by-hop header
		// in the Request's Connection header.
		const someConnHeader = "X-Some-Conn-Header"

		reqHeaders := map[string][]string{
			"Connection":        {"Upgrade, " + fakeConnectionToken, someConnHeader},
			someConnHeader:      {"should be deleted"},
			fakeConnectionToken: {"should be deleted"},
			"X-Custom":          {"should not be deleted"},
		}

		resHeaders := make(map[string][]string, len(reqHeaders))
		for k, v := range reqHeaders {
			resHeaders[k] = v
		}

		req := &backend.CallResourceRequest{
			PluginContext: backend.PluginContext{
				PluginID: "pid",
			},
			Headers: reqHeaders,
		}

		responses := []*backend.CallResourceResponse{}
		sender := backend.CallResourceResponseSenderFunc(func(res *backend.CallResourceResponse) error {
			responses = append(responses, res)
			return nil
		})

		var actualReq *backend.CallResourceRequest
		p.RegisterClient(&fakePluginBackend{
			crr: func(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
				actualReq = req
				return sender.Send(&backend.CallResourceResponse{
					Headers: resHeaders,
					Status:  http.StatusOK,
					Body:    []byte(backendResponse),
				})
			},
		})
		err := registry.Add(t.Context(), p)
		require.NoError(t, err)

		client := ProvideService(registry)

		err = client.CallResource(t.Context(), req, sender)
		require.NoError(t, err)

		require.NotNil(t, actualReq)
		require.Len(t, actualReq.Headers, 1)
		require.Equal(t, "should not be deleted", actualReq.Headers["X-Custom"][0])

		require.Len(t, responses, 1)
		res := responses[0]
		require.Equal(t, http.StatusOK, res.Status)
		require.Equal(t, []byte(backendResponse), res.Body)
		require.Equal(t, "should not be deleted", actualReq.Headers["X-Custom"][0])
	})

	t.Run("Should remove non-allowed response headers", func(t *testing.T) {
		resHeaders := map[string][]string{
			setCookieHeaderName: {"monster"},
			"X-Custom":          {"should not be deleted"},
		}

		req := &backend.CallResourceRequest{
			PluginContext: backend.PluginContext{
				PluginID: "pid",
			},
		}

		responses := []*backend.CallResourceResponse{}
		sender := backend.CallResourceResponseSenderFunc(func(res *backend.CallResourceResponse) error {
			responses = append(responses, res)
			return nil
		})

		p.RegisterClient(&fakePluginBackend{
			crr: func(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
				return sender.Send(&backend.CallResourceResponse{
					Headers: resHeaders,
					Status:  http.StatusOK,
					Body:    []byte(backendResponse),
				})
			},
		})
		err := registry.Add(t.Context(), p)
		require.NoError(t, err)

		client := ProvideService(registry)

		err = client.CallResource(t.Context(), req, sender)
		require.NoError(t, err)

		require.Len(t, responses, 1)
		res := responses[0]
		require.Equal(t, http.StatusOK, res.Status)
		require.Equal(t, []byte(backendResponse), res.Body)
		require.Empty(t, res.Headers[setCookieHeaderName])
		require.Equal(t, "should not be deleted", res.Headers["X-Custom"][0])
	})

	t.Run("Should set proxy response headers", func(t *testing.T) {
		resHeaders := map[string][]string{
			"X-Custom": {"should not be deleted"},
		}

		req := &backend.CallResourceRequest{
			PluginContext: backend.PluginContext{
				PluginID: "pid",
			},
		}

		responses := []*backend.CallResourceResponse{}
		sender := backend.CallResourceResponseSenderFunc(func(res *backend.CallResourceResponse) error {
			responses = append(responses, res)
			return nil
		})

		p.RegisterClient(&fakePluginBackend{
			crr: func(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
				return sender.Send(&backend.CallResourceResponse{
					Headers: resHeaders,
					Status:  http.StatusOK,
					Body:    []byte(backendResponse),
				})
			},
		})
		err := registry.Add(t.Context(), p)
		require.NoError(t, err)

		client := ProvideService(registry)

		err = client.CallResource(t.Context(), req, sender)
		require.NoError(t, err)

		require.Len(t, responses, 1)
		res := responses[0]
		require.Equal(t, http.StatusOK, res.Status)
		require.Equal(t, []byte(backendResponse), res.Body)
		require.Equal(t, "sandbox", res.Headers["Content-Security-Policy"][0])
		require.Equal(t, "should not be deleted", res.Headers["X-Custom"][0])
	})

	t.Run("Should ensure content type header", func(t *testing.T) {
		tcs := []struct {
			contentType    string
			responseStatus int
			expContentType string
		}{
			{
				contentType:    "",
				responseStatus: http.StatusOK,
				expContentType: defaultContentType,
			},
			{
				contentType:    "text/plain",
				responseStatus: http.StatusOK,
				expContentType: "text/plain",
			},
			{
				contentType:    "",
				responseStatus: http.StatusNoContent,
				expContentType: "",
			},
		}

		for _, tc := range tcs {
			t.Run(fmt.Sprintf("content type=%s, status=%d, exp=%s", tc.contentType, tc.responseStatus, tc.expContentType), func(t *testing.T) {
				resHeaders := map[string][]string{}

				if tc.contentType != "" {
					resHeaders[contentTypeHeaderName] = []string{tc.contentType}
				}

				req := &backend.CallResourceRequest{
					PluginContext: backend.PluginContext{
						PluginID: "pid",
					},
				}

				responses := []*backend.CallResourceResponse{}
				sender := backend.CallResourceResponseSenderFunc(func(res *backend.CallResourceResponse) error {
					responses = append(responses, res)
					return nil
				})

				p.RegisterClient(&fakePluginBackend{
					crr: func(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
						return sender.Send(&backend.CallResourceResponse{
							Headers: resHeaders,
							Status:  tc.responseStatus,
							Body:    []byte(backendResponse),
						})
					},
				})
				err := registry.Add(t.Context(), p)
				require.NoError(t, err)

				client := ProvideService(registry)

				err = client.CallResource(t.Context(), req, sender)
				require.NoError(t, err)

				require.Len(t, responses, 1)
				res := responses[0]

				if tc.expContentType != "" {
					require.Equal(t, tc.expContentType, res.Headers[contentTypeHeaderName][0])
				} else {
					require.Empty(t, res.Headers[contentTypeHeaderName])
				}
			})
		}
	})
}

func TestCallResourceErrors(t *testing.T) {
	tests := []struct {
		name          string
		pluginErr     error
		expectedError error
	}{
		{
			name:          "context cancellation",
			pluginErr:     context.Canceled,
			expectedError: plugins.ErrPluginRequestCanceledErrorBase,
		},
		{
			name:          "gRPC cancellation",
			pluginErr:     grpcstatus.Error(grpccodes.Canceled, "context canceled"),
			expectedError: plugins.ErrPluginRequestCanceledErrorBase,
		},
		{
			name:          "plugin failure",
			pluginErr:     errors.New("plugin failure"),
			expectedError: plugins.ErrPluginRequestFailureErrorBase,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registry := pluginfakes.NewFakePluginRegistry()
			p := &plugins.Plugin{
				JSONData: plugins.JSONData{ID: "pid"},
			}
			p.RegisterClient(&fakePluginBackend{
				crr: func(context.Context, *backend.CallResourceRequest, backend.CallResourceResponseSender) error {
					return tt.pluginErr
				},
			})
			require.NoError(t, registry.Add(t.Context(), p))

			client := ProvideService(registry)
			err := client.CallResource(
				t.Context(),
				&backend.CallResourceRequest{PluginContext: backend.PluginContext{PluginID: "pid"}},
				backend.CallResourceResponseSenderFunc(func(*backend.CallResourceResponse) error { return nil }),
			)

			require.ErrorIs(t, err, tt.expectedError)
		})
	}
}

type fakePluginBackend struct {
	qdr backend.QueryDataHandlerFunc
	qcd backend.QueryChunkedDataHandlerFunc
	crr backend.CallResourceHandlerFunc
	chr backend.CheckHealthHandlerFunc

	backendplugin.Plugin
}

func (f *fakePluginBackend) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	if f.qdr != nil {
		return f.qdr(ctx, req)
	}
	return backend.NewQueryDataResponse(), nil
}

func (f *fakePluginBackend) QueryChunkedData(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
	if f.qcd != nil {
		return f.qcd(ctx, req, w)
	}
	return nil
}

func (f *fakePluginBackend) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	if f.crr != nil {
		return f.crr(ctx, req, sender)
	}

	return nil
}

func (f *fakePluginBackend) IsDecommissioned() bool {
	return false
}

func (f *fakePluginBackend) CheckHealth(ctx context.Context, req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	if f.chr != nil {
		return f.chr(ctx, req)
	}
	return &backend.CheckHealthResult{}, nil
}

func TestWrapPluginErrorKeepsInnerPublicMessage(t *testing.T) {
	inner := plugins.ErrPluginRequestFailureErrorBase.Errorf("rpc error: boom")
	inner.PublicMessage += ": boom"

	err := wrapPluginError(plugins.ErrPluginRequestFailureErrorBase, "client: failed to query data: %w", inner)
	require.ErrorIs(t, err, plugins.ErrPluginRequestFailureErrorBase)
	require.Equal(t, "An error occurred within the plugin: boom", err.Public().Message)

	err = wrapPluginError(plugins.ErrPluginRequestFailureErrorBase, "client: failed to query data: %w", errors.New("unknown"))
	require.Equal(t, "An error occurred within the plugin", err.Public().Message)
}

func TestWrapPluginErrorHealthCheck(t *testing.T) {
	inner := plugins.ErrPluginHealthCheck.Errorf("boom")
	inner.PublicMessage += ": boom"

	err := wrapPluginError(plugins.ErrPluginHealthCheck, "client: failed to check health: %w", inner)
	require.ErrorIs(t, err, plugins.ErrPluginHealthCheck)
	require.Equal(t, "Plugin health check failed: boom", err.Public().Message)
}
