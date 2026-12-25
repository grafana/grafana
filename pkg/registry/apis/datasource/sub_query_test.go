package datasource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/endpoints/handlers/responsewriters"
	"k8s.io/apiserver/pkg/server/filters"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	pluginclient "github.com/grafana/grafana/pkg/plugins/manager/client"
	"github.com/grafana/grafana/pkg/services/datasources"
)

func TestSubQueryConnectWhenDatasourceNotFound(t *testing.T) {
	sqr := subQueryREST{
		builder: &DataSourceAPIBuilder{
			client: mockClient{
				lastCalledWithHeaders: &map[string]string{},
			},
			datasources:     mockDatasources{},
			contextProvider: mockContextProvider{},
		},
	}

	mr := mockResponder{}
	_, err := sqr.Connect(t.Context(), "dsname-that-does-not-exist", nil, mr)
	require.Error(t, err)
	var statusErr *k8serrors.StatusError
	require.True(t, errors.As(err, &statusErr))
	require.Equal(t, int32(404), statusErr.Status().Code)
}

func TestSubQueryConnectReturnsDownstreamErrorsAsQueryDataResponses(t *testing.T) {
	tests := []struct {
		name         string
		queryError   error
		errorMessage string
	}{
		{
			name:         "plugin SDK downstream error",
			queryError:   backend.DownstreamError(errors.New("failed to retrieve credentials")),
			errorMessage: "failed to retrieve credentials",
		},
		{
			name: "Grafana server downstream error",
			queryError: errutil.Error{
				Source:     errutil.SourceDownstream,
				LogMessage: "failed to retrieve server credentials",
			},
			errorMessage: "failed to retrieve server credentials",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			responder := executeSubQuery(t, tc.queryError)

			require.NoError(t, responder.err)
			require.Equal(t, http.StatusBadRequest, responder.statusCode)

			qdr, ok := responder.object.(*v0alpha1.QueryDataResponse)
			require.True(t, ok)
			for _, refID := range []string{"A", "B"} {
				require.Contains(t, qdr.Responses, refID)
				require.Equal(t, backend.StatusBadRequest, qdr.Responses[refID].Status)
				require.Equal(t, backend.ErrorSourceDownstream, qdr.Responses[refID].ErrorSource)
				require.EqualError(t, qdr.Responses[refID].Error, tc.errorMessage)
			}
		})
	}
}

func TestSubQueryConnectReturnsLifecycleErrorsAsDownstreamQueryDataResponses(t *testing.T) {
	for _, tc := range []struct {
		name       string
		queryError error
		status     backend.Status
	}{
		{
			name:       "canceled",
			queryError: context.Canceled,
			status:     backend.Status(499),
		},
		{
			name:       "downstream-wrapped canceled",
			queryError: backend.DownstreamError(context.Canceled),
			status:     backend.Status(499),
		},
		{
			name:       "deadline exceeded",
			queryError: context.DeadlineExceeded,
			status:     backend.Status(http.StatusRequestTimeout),
		},
		{
			name:       "downstream-wrapped deadline exceeded",
			queryError: backend.DownstreamError(context.DeadlineExceeded),
			status:     backend.Status(http.StatusRequestTimeout),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			responder := executeSubQuery(t, tc.queryError)

			require.NoError(t, responder.err)
			require.Equal(t, int(tc.status), responder.statusCode)

			qdr, ok := responder.object.(*v0alpha1.QueryDataResponse)
			require.True(t, ok)
			for _, refID := range []string{"A", "B"} {
				require.Contains(t, qdr.Responses, refID)
				require.Equal(t, tc.status, qdr.Responses[refID].Status)
				require.Equal(t, backend.ErrorSourceDownstream, qdr.Responses[refID].ErrorSource)
				require.EqualError(t, qdr.Responses[refID].Error, tc.queryError.Error())
			}
		})
	}
}

func TestSubQueryConnectDoesNotConvertOtherErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "untyped", err: errors.New("internal failure")},
		{name: "explicit plugin", err: backend.PluginError(errors.New("plugin failure"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			responder := executeSubQuery(t, tc.err)

			require.ErrorIs(t, responder.err, tc.err)
			require.Nil(t, responder.object)
		})
	}
}

func executeSubQuery(t *testing.T, queryErr error) *recordingResponder {
	t.Helper()

	headers := map[string]string{}
	sqr := subQueryREST{
		builder: &DataSourceAPIBuilder{
			client: mockClient{
				lastCalledWithHeaders: &headers,
				queryDataError:        queryErr,
			},
			datasources:     mockDatasources{},
			contextProvider: mockContextProvider{},
		},
	}

	responder := &recordingResponder{}
	handler, err := sqr.Connect(t.Context(), "dsname", nil, responder)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(`{
		"queries": [
			{
				"refId": "A",
				"datasource": {
					"type": "cloudwatch",
					"uid": "dsname"
				}
			},
			{
				"refId": "B",
				"datasource": {
					"type": "cloudwatch",
					"uid": "dsname"
				}
			}
		]
	}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(httptest.NewRecorder(), req)

	return responder
}

type mockClient struct {
	lastCalledWithHeaders *map[string]string
	queryDataError        error
	queryChunkedFunc      func(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error
}

func (m mockClient) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	*m.lastCalledWithHeaders = req.Headers
	if m.queryDataError == nil {
		return nil, fmt.Errorf("mock error")
	}
	return nil, m.queryDataError
}

func (m mockClient) QueryChunkedData(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
	*m.lastCalledWithHeaders = req.Headers
	if m.queryChunkedFunc != nil {
		return m.queryChunkedFunc(ctx, req, w)
	}
	return fmt.Errorf("mock error")
}

func handleChunkedClientError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	return pluginclient.HandleQueryError(ctx, err, "client: query chunked data request canceled", "client: failed to query chunked data")
}

func setupChunkedSubQuery(t *testing.T, ctx context.Context, enabled bool, fn func(context.Context, *backend.QueryChunkedDataRequest, backend.ChunkedDataWriter) error) (http.Handler, *http.Request, *recordingResponder) {
	t.Helper()

	headers := map[string]string{}
	sqr := subQueryREST{
		builder: &DataSourceAPIBuilder{
			cfg: DataSourceAPIBuilderConfig{
				EnableChunkedQueryStreaming: enabled,
			},
			client: mockClient{
				lastCalledWithHeaders: &headers,
				queryChunkedFunc:      fn,
			},
			datasources:     mockDatasources{},
			contextProvider: mockContextProvider{},
		},
	}

	responder := &recordingResponder{}
	handler, err := sqr.Connect(ctx, "dsname", nil, responder)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(`{
		"queries": [
			{
				"refId": "A",
				"datasource": {"type": "cloudwatch", "uid": "dsname"}
			},
			{
				"refId": "B",
				"datasource": {"type": "cloudwatch", "uid": "dsname"}
			}
		]
	}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", chunked.CONTENT_TYPE)
	return handler, req, responder
}

func executeChunkedSubQueryWithContext(t *testing.T, ctx context.Context, enabled bool, fn func(context.Context, *backend.QueryChunkedDataRequest, backend.ChunkedDataWriter) error) (*httptest.ResponseRecorder, *recordingResponder) {
	t.Helper()
	handler, req, responder := setupChunkedSubQuery(t, ctx, enabled, fn)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder, responder
}

func executeChunkedSubQuery(t *testing.T, enabled bool, fn func(context.Context, *backend.QueryChunkedDataRequest, backend.ChunkedDataWriter) error) (*httptest.ResponseRecorder, *recordingResponder) {
	t.Helper()
	return executeChunkedSubQueryWithContext(t, t.Context(), enabled, fn)
}

func TestSubQueryConnectChunkedEmptyResponse(t *testing.T) {
	handler, req, responder := setupChunkedSubQuery(t, t.Context(), true, func(context.Context, *backend.QueryChunkedDataRequest, backend.ChunkedDataWriter) error {
		return nil
	})
	// The API server timeout filter buffers headers until Write or WriteHeader.
	handler = filters.WithTimeout(handler, func(r *http.Request) (*http.Request, bool, func(), *k8serrors.StatusError) {
		return r, false, func() {}, nil
	})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)

	require.NoError(t, responder.err)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, chunked.CONTENT_TYPE, recorder.Result().Header.Get("Content-Type"))
	require.Empty(t, recorder.Body.String())
}

func TestSubQueryConnectChunkedPreStreamErrors(t *testing.T) {
	t.Run("streaming disabled calls responder.Error", func(t *testing.T) {
		recorder, responder := executeChunkedSubQuery(t, false, nil)
		require.EqualError(t, responder.err, "chunked query streaming is not enabled")
		require.Empty(t, recorder.Body.String())
	})

	t.Run("plugin errutil error preserves public status and clears text/jsonl header", func(t *testing.T) {
		pluginErr := plugins.ErrPluginGrpcConnectionUnavailableBaseFn(t.Context()).Errorf("secret internal dial error")
		recorder, responder := executeChunkedSubQuery(t, true, func(ctx context.Context, _ *backend.QueryChunkedDataRequest, _ backend.ChunkedDataWriter) error {
			return handleChunkedClientError(ctx, pluginErr)
		})

		require.Empty(t, recorder.Body.String())
		require.Empty(t, recorder.Header().Get("Content-Type"))

		apiStatus := responsewriters.ErrorToAPIStatus(responder.err)
		require.Equal(t, int32(http.StatusInternalServerError), apiStatus.Code)
		require.Equal(t, metav1.StatusReasonInternalError, apiStatus.Reason)
		require.NotContains(t, apiStatus.Message, "secret internal dial error")
		require.Contains(t, apiStatus.Message, "Data source became unavailable")
	})

	t.Run("wrapped deadline exceeded before first chunk returns 504 Timeout status", func(t *testing.T) {
		recorder, responder := executeChunkedSubQuery(t, true, func(ctx context.Context, _ *backend.QueryChunkedDataRequest, _ backend.ChunkedDataWriter) error {
			return handleChunkedClientError(ctx, context.DeadlineExceeded)
		})

		require.Empty(t, recorder.Body.String())
		require.Empty(t, recorder.Header().Get("Content-Type"))
		apiStatus := responsewriters.ErrorToAPIStatus(responder.err)
		require.Equal(t, int32(http.StatusGatewayTimeout), apiStatus.Code)
		require.Equal(t, metav1.StatusReasonTimeout, apiStatus.Reason)
		require.Equal(t, "request timed out", apiStatus.Message)
	})

	t.Run("wrapped gRPC deadline exceeded before first chunk on live context returns 504 Timeout status", func(t *testing.T) {
		recorder, responder := executeChunkedSubQuery(t, true, func(ctx context.Context, _ *backend.QueryChunkedDataRequest, _ backend.ChunkedDataWriter) error {
			return handleChunkedClientError(ctx, grpcstatus.Error(grpccodes.DeadlineExceeded, "secret deadline detail"))
		})

		require.Empty(t, recorder.Body.String())
		require.Empty(t, recorder.Header().Get("Content-Type"))
		apiStatus := responsewriters.ErrorToAPIStatus(responder.err)
		require.Equal(t, int32(http.StatusGatewayTimeout), apiStatus.Code)
		require.Equal(t, metav1.StatusReasonTimeout, apiStatus.Reason)
		require.Equal(t, "request timed out", apiStatus.Message)
		require.NotContains(t, apiStatus.Message, "secret deadline detail")
	})

	t.Run("context canceled before first chunk emits per-query 499 JSONL lines", func(t *testing.T) {
		recorder, responder := executeChunkedSubQuery(t, true, func(ctx context.Context, _ *backend.QueryChunkedDataRequest, _ backend.ChunkedDataWriter) error {
			return handleChunkedClientError(ctx, context.Canceled)
		})

		require.NoError(t, responder.err)
		require.Equal(t, chunked.CONTENT_TYPE, recorder.Header().Get("Content-Type"))
		rsp, err := chunked.AccumulateJSONLines(recorder.Body)
		require.NoError(t, err)
		for _, refID := range []string{"A", "B"} {
			require.Equal(t, backend.Status(499), rsp.Responses[refID].Status)
			require.Equal(t, backend.ErrorSourceDownstream, rsp.Responses[refID].ErrorSource)
		}
	})

	t.Run("gRPC canceled before first chunk returns 499 Status with public message", func(t *testing.T) {
		recorder, responder := executeChunkedSubQuery(t, true, func(ctx context.Context, _ *backend.QueryChunkedDataRequest, _ backend.ChunkedDataWriter) error {
			return handleChunkedClientError(ctx, grpcstatus.Error(grpccodes.Canceled, "secret grpc detail"))
		})

		require.Empty(t, recorder.Body.String())
		require.Empty(t, recorder.Header().Get("Content-Type"))
		apiStatus := responsewriters.ErrorToAPIStatus(responder.err)
		require.Equal(t, int32(499), apiStatus.Code)
		require.NotContains(t, apiStatus.Message, "secret grpc detail")
		require.Contains(t, apiStatus.Message, "Plugin request canceled")
	})

	t.Run("downstream error before first chunk emits per-query JSONL error lines", func(t *testing.T) {
		recorder, responder := executeChunkedSubQuery(t, true, func(_ context.Context, _ *backend.QueryChunkedDataRequest, _ backend.ChunkedDataWriter) error {
			return backend.DownstreamError(errors.New("failed to retrieve credentials"))
		})

		require.NoError(t, responder.err)
		require.Equal(t, chunked.CONTENT_TYPE, recorder.Header().Get("Content-Type"))
		rsp, err := chunked.AccumulateJSONLines(recorder.Body)
		require.NoError(t, err)
		for _, refID := range []string{"A", "B"} {
			require.Equal(t, backend.StatusBadRequest, rsp.Responses[refID].Status)
			require.Equal(t, backend.ErrorSourceDownstream, rsp.Responses[refID].ErrorSource)
			require.EqualError(t, rsp.Responses[refID].Error, "failed to retrieve credentials")
		}
	})

	t.Run("corrupt arrow on first chunk passes through manager client to responder.Error with public message", func(t *testing.T) {
		recorder, responder := executeChunkedSubQuery(t, true, func(ctx context.Context, _ *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
			raw, ok := w.(chunked.RawChunkReceiver)
			require.True(t, ok)
			err := raw.OnChunk(&pluginv2.QueryChunkedDataResponse{
				RefId:   "A",
				FrameId: "1",
				Frame:   []byte("corrupt arrow"),
				Format:  pluginv2.DataFrameFormat_ARROW,
				Status:  http.StatusOK,
			})
			return handleChunkedClientError(ctx, err)
		})

		require.Empty(t, recorder.Body.String())
		require.Empty(t, recorder.Header().Get("Content-Type"))
		apiStatus := responsewriters.ErrorToAPIStatus(responder.err)
		require.Equal(t, int32(http.StatusInternalServerError), apiStatus.Code)
		require.Equal(t, metav1.StatusReasonInternalError, apiStatus.Reason)
		require.Equal(t, "Failed to encode query response", apiStatus.Message)
		require.NotContains(t, apiStatus.Message, "corrupt arrow")
	})
}

func writeOneFrame(t *testing.T, ctx context.Context, w backend.ChunkedDataWriter) {
	t.Helper()
	raw, ok := w.(chunked.RawChunkReceiver)
	require.True(t, ok)
	sdkWriter := backend.NewChunkedDataWriter(backend.DataFrameFormat_JSON, raw.OnChunk)
	require.NoError(t, sdkWriter.WriteFrame(ctx, "A", "1", data.NewFrame("result", data.NewField("v", nil, []int64{1}))))
}

func TestSubQueryConnectChunkedMidStreamStatusLine(t *testing.T) {
	for _, tc := range []struct {
		name           string
		makeCtx        func(t *testing.T) (context.Context, context.CancelFunc)
		errFn          func(ctx context.Context, w backend.ChunkedDataWriter) error
		wantCode       int32
		wantReason     metav1.StatusReason
		wantMsgContain string
		wantMsgExclude string
	}{
		{
			name: "errutil plugin unavailable keeps code reason and public message",
			errFn: func(ctx context.Context, _ backend.ChunkedDataWriter) error {
				return handleChunkedClientError(ctx, plugins.ErrPluginGrpcConnectionUnavailableBaseFn(ctx).Errorf("internal transport detail"))
			},
			wantCode:       http.StatusInternalServerError,
			wantReason:     metav1.StatusReasonInternalError,
			wantMsgContain: "Data source became unavailable",
			wantMsgExclude: "internal transport detail",
		},
		{
			name: "manager-wrapped generic failure emits 500 Status line with public message",
			errFn: func(ctx context.Context, _ backend.ChunkedDataWriter) error {
				return handleChunkedClientError(ctx, errors.New("secret upstream socket detail"))
			},
			wantCode:       http.StatusInternalServerError,
			wantReason:     metav1.StatusReasonInternalError,
			wantMsgContain: "An error occurred within the plugin",
			wantMsgExclude: "secret upstream socket detail",
		},
		{
			name: "corrupt arrow after first chunk emits 500 Status line with safe public message",
			errFn: func(ctx context.Context, w backend.ChunkedDataWriter) error {
				raw := w.(chunked.RawChunkReceiver)
				err := raw.OnChunk(&pluginv2.QueryChunkedDataResponse{
					RefId:   "A",
					FrameId: "1",
					Frame:   []byte("corrupt arrow payload"),
					Format:  pluginv2.DataFrameFormat_ARROW,
					Status:  http.StatusOK,
				})
				return handleChunkedClientError(ctx, err)
			},
			wantCode:       http.StatusInternalServerError,
			wantReason:     metav1.StatusReasonInternalError,
			wantMsgContain: "Failed to encode query response",
			wantMsgExclude: "failed to unmarshal frame",
		},
		{
			name: "manager-wrapped context canceled produces 499 status line with fixed message",
			errFn: func(ctx context.Context, _ backend.ChunkedDataWriter) error {
				return handleChunkedClientError(ctx, context.Canceled)
			},
			wantCode:       499,
			wantMsgContain: "request canceled",
			wantMsgExclude: "client: query chunked data",
		},
		{
			name: "manager-wrapped context deadline exceeded produces 504 Timeout status line",
			errFn: func(ctx context.Context, _ backend.ChunkedDataWriter) error {
				return handleChunkedClientError(ctx, context.DeadlineExceeded)
			},
			wantCode:       http.StatusGatewayTimeout,
			wantReason:     metav1.StatusReasonTimeout,
			wantMsgContain: "request timed out",
			wantMsgExclude: "client: failed to query chunked data",
		},
		{
			name: "expired request context with unwrapped gRPC deadline error produces 504 Timeout",
			makeCtx: func(t *testing.T) (context.Context, context.CancelFunc) {
				return context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
			},
			errFn: func(ctx context.Context, _ backend.ChunkedDataWriter) error {
				return handleChunkedClientError(ctx, grpcstatus.Error(grpccodes.DeadlineExceeded, "deadline exceeded"))
			},
			wantCode:       http.StatusGatewayTimeout,
			wantReason:     metav1.StatusReasonTimeout,
			wantMsgContain: "request timed out",
			wantMsgExclude: "rpc error",
		},
		{
			name: "live request context with manager-wrapped gRPC deadline error produces 504 Timeout",
			errFn: func(ctx context.Context, _ backend.ChunkedDataWriter) error {
				return handleChunkedClientError(ctx, grpcstatus.Error(grpccodes.DeadlineExceeded, "stream terminated by RST_STREAM"))
			},
			wantCode:       http.StatusGatewayTimeout,
			wantReason:     metav1.StatusReasonTimeout,
			wantMsgContain: "request timed out",
			wantMsgExclude: "RST_STREAM",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			var cancel context.CancelFunc
			if tc.makeCtx != nil {
				ctx, cancel = tc.makeCtx(t)
				defer cancel()
			}
			recorder, responder := executeChunkedSubQueryWithContext(t, ctx, true, func(callCtx context.Context, _ *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
				writeOneFrame(t, callCtx, w)
				return tc.errFn(callCtx, w)
			})

			require.NoError(t, responder.err)
			require.Equal(t, http.StatusOK, recorder.Code)
			require.Equal(t, chunked.CONTENT_TYPE, recorder.Header().Get("Content-Type"))

			body := recorder.Body.String()
			require.True(t, strings.HasSuffix(body, "\n"))
			lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
			require.Len(t, lines, 2, "expected one frame line and one compact Status line")

			// Line 1 is a valid query frame record.
			var frameRec map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(lines[0]), &frameRec))
			require.JSONEq(t, `"A"`, string(frameRec["refId"]))
			require.Contains(t, frameRec, "frame")

			// Line 2 is a single compact Kubernetes Status line.
			var statusRec metav1.Status
			require.NoError(t, json.Unmarshal([]byte(lines[1]), &statusRec))
			require.Equal(t, "Status", statusRec.Kind)
			require.Equal(t, "v1", statusRec.APIVersion)
			require.Equal(t, metav1.StatusFailure, statusRec.Status)
			require.Equal(t, tc.wantCode, statusRec.Code)
			require.Equal(t, tc.wantReason, statusRec.Reason)
			require.Contains(t, statusRec.Message, tc.wantMsgContain)
			if tc.wantMsgExclude != "" {
				require.NotContains(t, statusRec.Message, tc.wantMsgExclude)
			}

			// AccumulateJSONLines also treats the trailing Status line as a fatal error.
			rsp, accErr := chunked.AccumulateJSONLines(strings.NewReader(body))
			require.Nil(t, rsp)
			require.ErrorContains(t, accErr, tc.wantMsgContain)
		})
	}
}

func TestWithChunkedTimeoutMargin(t *testing.T) {
	t.Run("no deadline keeps the context", func(t *testing.T) {
		ctx, cancel := withChunkedTimeoutMargin(t.Context())
		defer cancel()
		_, ok := ctx.Deadline()
		require.False(t, ok)
	})

	for _, tc := range []struct {
		name       string
		remaining  time.Duration
		wantMargin time.Duration
	}{
		{name: "long deadline stops 500ms early", remaining: time.Minute, wantMargin: 500 * time.Millisecond},
		{name: "short deadline stops a tenth early", remaining: 2 * time.Second, wantMargin: 200 * time.Millisecond},
		{name: "expired deadline is not changed", remaining: -time.Second, wantMargin: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				outer, cancelOuter := context.WithTimeout(t.Context(), tc.remaining)
				defer cancelOuter()
				outerDeadline, _ := outer.Deadline()

				ctx, cancel := withChunkedTimeoutMargin(outer)
				defer cancel()
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				require.Equal(t, outerDeadline.Add(-tc.wantMargin), deadline)
			})
		})
	}
}

func TestSubQueryConnectChunkedRequestDeadline(t *testing.T) {
	// The plugin streams one frame and then waits until its context ends, like a gRPC plugin
	// client that returns when the call deadline passes.
	streamUntilDone := func(t *testing.T) func(context.Context, *backend.QueryChunkedDataRequest, backend.ChunkedDataWriter) error {
		return func(ctx context.Context, _ *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
			writeOneFrame(t, ctx, w)
			<-ctx.Done()
			return handleChunkedClientError(ctx, ctx.Err())
		}
	}

	requireStatusLine := func(t *testing.T, recorder *httptest.ResponseRecorder, wantCode int32, wantReason metav1.StatusReason) {
		t.Helper()
		lines := strings.Split(strings.TrimSuffix(recorder.Body.String(), "\n"), "\n")
		require.Len(t, lines, 2, "expected one frame line and one Status line")
		var status metav1.Status
		require.NoError(t, json.Unmarshal([]byte(lines[1]), &status))
		require.Equal(t, metav1.StatusFailure, status.Status)
		require.Equal(t, wantCode, status.Code)
		require.Equal(t, wantReason, status.Reason)
	}

	t.Run("mid-stream request deadline writes a 504 Timeout Status line before the deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			requestDeadline, _ := ctx.Deadline()

			recorder, responder := executeChunkedSubQueryWithContext(t, ctx, true, streamUntilDone(t))

			require.Equal(t, requestDeadline.Add(-chunkedTimeoutMargin), time.Now(), "the Status line must be written before the timeout filter fires")
			require.NoError(t, responder.err)
			require.Equal(t, http.StatusOK, recorder.Code)
			requireStatusLine(t, recorder, http.StatusGatewayTimeout, metav1.StatusReasonTimeout)
		})
	})

	t.Run("mid-stream client cancellation before the deadline still writes a 499 Status line", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			go func() {
				time.Sleep(time.Second)
				cancel()
			}()

			recorder, responder := executeChunkedSubQueryWithContext(t, ctx, true, streamUntilDone(t))

			require.NoError(t, responder.err)
			require.Equal(t, http.StatusOK, recorder.Code)
			requireStatusLine(t, recorder, 499, "")
		})
	})
}

func (m mockClient) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	return nil
}

func (m mockClient) CheckHealth(ctx context.Context, req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	return nil, nil
}

type mockResponder struct {
}

// Object writes the provided object to the response. Invoking this method multiple times is undefined.
func (m mockResponder) Object(statusCode int, obj runtime.Object) {
}

// Error writes the provided error to the response. This method may only be invoked once.
func (m mockResponder) Error(err error) {
}

type recordingResponder struct {
	statusCode int
	object     runtime.Object
	err        error
}

func (r *recordingResponder) Object(statusCode int, obj runtime.Object) {
	r.statusCode = statusCode
	r.object = obj
}

func (r *recordingResponder) Error(err error) {
	r.err = err
}

var _ PluginDatasourceProvider = (*mockDatasources)(nil)

type mockDatasources struct {
}

func (mockDatasources) PermissionsOnCreation(context.Context, string) (bool, error) {
	return false, nil
}

// CreateDataSource implements PluginDatasourceProvider.
func (m mockDatasources) CreateDataSource(ctx context.Context, ds *v0alpha1.DataSource) (*v0alpha1.DataSource, error) {
	return nil, nil
}

// UpdateDataSource implements PluginDatasourceProvider.
func (m mockDatasources) UpdateDataSource(ctx context.Context, ds *v0alpha1.DataSource) (*v0alpha1.DataSource, error) {
	return nil, nil
}

// Delete implements PluginDatasourceProvider.
func (m mockDatasources) DeleteDataSource(ctx context.Context, uid string) error {
	return nil
}

// GetDataSource implements PluginDatasourceProvider.
func (m mockDatasources) GetDataSource(ctx context.Context, uid string) (*v0alpha1.DataSource, error) {
	return nil, nil
}

// ListDataSource implements PluginDatasourceProvider.
func (m mockDatasources) ListDataSources(ctx context.Context) (*v0alpha1.DataSourceList, error) {
	return nil, nil
}

// Get gets a specific datasource (that the user in context can see)
func (m mockDatasources) GetConnection(ctx context.Context, uid string) (*v0alpha1.DataSourceConnection, error) {
	return nil, nil
}

// List lists all data sources the user in context can see
func (m mockDatasources) ListConnections(ctx context.Context) (*v0alpha1.DataSourceConnectionList, error) {
	return nil, nil
}

// Return settings (decrypted!) for a specific plugin
// This will require "query" permission for the user in context
func (m mockDatasources) GetInstanceSettings(ctx context.Context, uid string) (*backend.DataSourceInstanceSettings, error) {
	if uid == "dsname" {
		return nil, nil
	}
	return nil, datasources.ErrDataSourceNotFound
}

type mockContextProvider struct {
}

func (m mockContextProvider) PluginContextForDataSource(ctx context.Context, datasourceSettings *backend.DataSourceInstanceSettings) (backend.PluginContext, error) {
	return backend.PluginContext{}, nil
}
