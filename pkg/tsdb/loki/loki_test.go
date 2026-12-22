package loki

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/tracing"
	"github.com/stretchr/testify/require"
)

func TestCallResourcePathValidation(t *testing.T) {
	suggestionsBody := func(labelName string) []byte {
		body, err := json.Marshal(SuggestionRequest{LabelName: labelName})
		require.NoError(t, err)
		return body
	}

	tests := []struct {
		name       string
		req        *backend.CallResourceRequest
		wantStatus int
		wantCalled bool
	}{
		{
			name:       "forwards a valid resource path",
			req:        &backend.CallResourceRequest{Method: http.MethodGet, Path: "labels", URL: "labels?start=1&end=2"},
			wantStatus: http.StatusOK,
			wantCalled: true,
		},
		{
			name:       "rejects a traversing url",
			req:        &backend.CallResourceRequest{Method: http.MethodGet, Path: "labels", URL: "../../../a"},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "rejects a percent-encoded traversing url",
			req:        &backend.CallResourceRequest{Method: http.MethodGet, Path: "labels", URL: "label/%2e%2e/%2e%2e/%2e%2e/a"},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "forwards suggestions for a valid label",
			req:        &backend.CallResourceRequest{Method: http.MethodPost, Path: "suggestions", URL: "suggestions", Body: suggestionsBody("app")},
			wantStatus: http.StatusOK,
			wantCalled: true,
		},
		{
			name:       "maps a rejected suggestions label to a 400",
			req:        &backend.CallResourceRequest{Method: http.MethodPost, Path: "suggestions", URL: "suggestions", Body: suggestionsBody("..")},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "maps a suggestions label containing slashes to a 400",
			req:        &backend.CallResourceRequest{Method: http.MethodPost, Path: "suggestions", URL: "suggestions", Body: suggestionsBody("../../../../a")},
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			client := &http.Client{Transport: &mockedRoundTripper{
				statusCode:    http.StatusOK,
				contentType:   "application/json",
				responseBytes: []byte(`{"status":"success","data":[]}`),
				requestCallback: func(*http.Request) {
					called = true
				},
			}}
			dsInfo := &datasourceInfo{HTTPClient: client, URL: "http://localhost:3100"}

			var got *backend.CallResourceResponse
			sender := backend.CallResourceResponseSenderFunc(func(res *backend.CallResourceResponse) error {
				got = res
				return nil
			})

			err := callResource(context.Background(), tt.req, sender, dsInfo, backend.NewLoggerWith("logger", "test"), tracing.DefaultTracer())
			require.NoError(t, err)
			require.NotNil(t, got)
			require.Equal(t, tt.wantStatus, got.Status)
			require.Equal(t, tt.wantCalled, called)
		})
	}
}
