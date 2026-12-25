package query

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"

	"github.com/grafana/authlib/authn"
	claims "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	dataapi "github.com/grafana/grafana-plugin-sdk-go/experimental/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	queryapi "github.com/grafana/grafana/pkg/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/components/simplejson"
	"github.com/grafana/grafana/pkg/expr"
	"github.com/grafana/grafana/pkg/expr/metrics"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/registry/apis/query/clientapi"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

func loadTestdataFrames(t *testing.T, filename string) *backend.QueryDataResponse {
	t.Helper()

	// Validate filename doesn't contain path traversal
	if strings.Contains(filename, "..") || strings.Contains(filename, "/") {
		t.Fatalf("Invalid test filename: %s", filename)
	}

	testdataPath := filepath.Join("testdata", filename)
	data, err := os.ReadFile(testdataPath) // #nosec G304 -- testdata files in tests
	require.NoError(t, err, "Failed to read testdata file: %s", filename)

	var result *backend.QueryDataResponse
	err = json.Unmarshal(data, &result)
	require.NoError(t, err, "Failed to unmarshal testdata file: %s", filename)

	return result
}

type mockUser struct {
	identity.Requester
}

func (mu mockUser) GetOrgID() int64 {
	return -1
}

func (mu mockUser) GetNamespace() string {
	return "ns"
}

func TestQueryAPI(t *testing.T) {
	testCases := []struct {
		name           string
		queryJSON      string
		headers        map[string]string
		expectedStatus int
		testdataFile   string
		stubbedFrame   *data.Frame
		hasExpression  bool
	}{
		{
			name: "single prometheus query",
			queryJSON: `{
				"queries": [
					{
						"datasource": {
							"type": "prometheus",
							"uid": "demo-prom"
						},
						"expr": "1 + 6",
						"range": false,
						"instant": true,
						"refId": "A"
					}
				],
				"from": "now-1h",
				"to": "now"
			}`,
			expectedStatus: http.StatusOK,
			testdataFile:   "single_prometheus_query.json",
			stubbedFrame: data.NewFrame("",
				data.NewField("Time", nil, []time.Time{time.Unix(1704067200, 0)}),
				data.NewField("Value", nil, []float64{7.0}),
			),
		},

		{
			name: "prometheus query with server side expression",
			queryJSON: `{
				"queries": [
					{
				      	"refId": "A",
						"datasource": {
							"type": "prometheus",
							"uid": "demo-prom"
						},
						"expr": "7",
						"range": false,
						"instant": true,
						"hide": true
					},
					{
						"refId": "B",
						"datasource": {
							"uid": "__expr__",
							"type": "__expr__"
						},
						"type": "math",
						"expression": "$A * 3"
					}
				],
				"from": "now-1h",
				"to": "now"
			}`,
			testdataFile:   "prometheus_with_sse.json",
			hasExpression:  true,
			expectedStatus: http.StatusOK,
			stubbedFrame: data.NewFrame("",
				data.NewField("Value", nil, []float64{7.0}),
			),
		},

		{
			name: "prometheus query with sql expression and hidden prom query",
			queryJSON: `{
				"queries": [
					{
						"datasource": {
							"type": "prometheus",
							"uid": "demo-prom"
						},
						"expr": "1 + 2",
						"range": false,
						"instant": true,
						"refId": "A",
						"hidden": true
					},
					{
						"datasource": {
							"uid": "__expr__",
							"type": "__expr__"
						},
						"type": "sql",
						"expression": "Select Value + 10 from A;",
						"refId": "B"
					}
				],
				"from": "now-1h",
				"to": "now"
			}`,
			testdataFile:   "prometheus_with_sql_expression.json",
			hasExpression:  true,
			expectedStatus: http.StatusOK,
			stubbedFrame: data.NewFrame("",
				data.NewField("Time", nil, []time.Time{time.Unix(1704067200, 0)}),
				data.NewField("Value", nil, []float64{7.0}),
			),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			reg := prometheus.NewRegistry()
			builder := &QueryAPIBuilder{
				metrics: metrics.NewQueryServiceExpressionsMetrics(reg),
				converter: &expr.ResultConverter{
					Features: featuremgmt.WithFeatures(featuremgmt.FlagSqlExpressions),
					Tracer:   tracing.InitializeTracerForTest(),
				},
				instanceProvider: mockInstanceProvider{
					stubbedFrame: tc.stubbedFrame,
				},
				tracer:                 tracing.InitializeTracerForTest(),
				log:                    log.New("test"),
				legacyDatasourceLookup: &mockLegacyDataSourceLookup{},
				reportStatus:           func(context.Context, int) {},
			}

			reqCtx := claims.WithAuthInfo(identity.WithRequester(t.Context(), mockUser{}), &mockAuthInfo{})

			req := httptest.NewRequestWithContext(reqCtx, http.MethodPost, "/some-path", bytes.NewReader([]byte(tc.queryJSON)))
			req.Header.Set("Content-Type", "application/json")

			// Set optional headers
			for key, value := range tc.headers {
				req.Header.Set(key, value)
			}

			rr := httptest.NewRecorder()
			builder.QueryDatasources(rr, req)
			result := rr.Result()

			defer func() {
				_ = result.Body.Close()
			}()

			require.Equal(t, tc.expectedStatus, result.StatusCode, "Should return expected status code")

			wantSeries := 0
			if tc.hasExpression {
				wantSeries = 1
			}
			gotSeries, gatherErr := testutil.GatherAndCount(reg, "grafana_queryservice_expressions_queries_duration_milliseconds")
			require.NoError(t, gatherErr)
			require.Equal(t, wantSeries, gotSeries, "expression durations should be recorded in the builder's registered metrics")

			// Verify the response is the expected type
			qdr := &queryapi.QueryDataResponse{}
			err := json.NewDecoder(result.Body).Decode(qdr)
			require.NoError(t, err, "Failed to decode response body")

			require.NotNil(t, qdr.Responses, "Should have responses")

			// Load expected frames from testdata if provided
			if tc.testdataFile != "" {
				expectedResponse := loadTestdataFrames(t, tc.testdataFile)

				// get refids from expected response
				expectedRefIds := make([]string, 0, len(expectedResponse.Responses))
				for refID := range expectedResponse.Responses {
					expectedRefIds = append(expectedRefIds, refID)
				}

				// Verify all expected refIDs are present
				for _, refID := range expectedRefIds {
					require.Contains(t, qdr.Responses, refID, "Should contain response for refId %s", refID)

					actualResponse := qdr.Responses[refID]
					expectedFrameResponse := expectedResponse.Responses[refID]

					// Verify frame structure matches testdata
					require.Len(t, actualResponse.Frames, len(expectedFrameResponse.Frames), "Frame count should match testdata for refId %s", refID)

					for i, actualFrame := range actualResponse.Frames {
						expectedFrame := expectedFrameResponse.Frames[i]
						if diff := cmp.Diff(expectedFrame, actualFrame, data.FrameTestCompareOptions()...); diff != "" {
							require.FailNowf(t, "Result mismatch (-want +got):%s", diff)
						}
					}
				}
			} else {
				t.Fatalf("No testdata file provided for test case %s", tc.name)
			}

			t.Logf("Test case '%s' completed successfully", tc.name)
		})
	}
}

type mockInstanceProvider struct {
	stubbedFrame *data.Frame
	client       clientapi.QueryDataClient // when set, the client of every datasource
}

type mockInstance struct {
	stubbedFrame *data.Frame
	logger       log.Logger
	client       clientapi.QueryDataClient
}

type mockClient struct {
	stubbedFrame *data.Frame
}

func (m mockInstanceProvider) GetInstance(ctx context.Context, logger log.Logger, headers map[string]string) (clientapi.Instance, error) {
	instance := mockInstance{
		stubbedFrame: m.stubbedFrame,
		logger:       logger,
		client:       m.client,
	}
	return instance, nil
}

func (m mockInstanceProvider) GetMode() string {
	return "testing"
}

func (m mockInstance) ReportMetrics() {
}

func (m mockInstance) GetLogContext() []any {
	return nil
}

func (m mockInstance) GetDataSourceClient(ctx context.Context, ref dataapi.DataSourceRef) (clientapi.QueryDataClient, error) {
	if m.client != nil {
		return m.client, nil
	}
	mclient := mockClient{
		stubbedFrame: m.stubbedFrame,
	}
	return mclient, nil
}

func (m mockClient) QueryChunkedData(ctx context.Context, req dataapi.QueryDataRequest, _ chunked.RawChunkReceiver) (*backend.QueryDataResponse, error) {
	return m.QueryData(ctx, req)
}

func (m mockClient) QueryData(ctx context.Context, req dataapi.QueryDataRequest) (*backend.QueryDataResponse, error) {
	responses := make(backend.Responses)
	for i := range req.Queries {
		refID := req.Queries[i].RefID
		frame := m.stubbedFrame
		frame.RefID = refID
		responses[refID] = backend.DataResponse{
			Status: backend.StatusOK,
			Frames: []*data.Frame{frame},
		}
	}
	return &backend.QueryDataResponse{
		Responses: responses,
	}, nil
}

func (m mockInstance) GetSettings() clientapi.InstanceConfigurationSettings {
	return clientapi.InstanceConfigurationSettings{
		ExpressionsEnabled: true,
		FeatureToggles:     featuremgmt.WithFeatures(featuremgmt.FlagSqlExpressions),
	}
}

type mockLegacyDataSourceLookup struct{}

func (m *mockLegacyDataSourceLookup) GetDataSourceFromDeprecatedFields(ctx context.Context, name string, id int64) (*dataapi.DataSourceRef, error) {
	return &dataapi.DataSourceRef{
		UID:  "demo-prom",
		Type: "prometheus",
	}, nil
}

func TestRuleRequests(t *testing.T) {
	reg := prometheus.NewRegistry()
	instance := mockInstanceProvider{stubbedFrame: data.NewFrame("", data.NewField("Value", nil, []float64{7}))}
	builder, err := NewQueryAPIBuilder(featuremgmt.WithFeatures(), instance, nil, nil, reg,
		tracing.InitializeTracerForTest(), &mockLegacyDataSourceLookup{}, nil, 4, func(context.Context, int) {})
	require.NoError(t, err)
	ctx := claims.WithAuthInfo(identity.WithRequester(t.Context(), mockUser{}), &mockAuthInfo{})
	const body = `{
		"queries": [
			{"refId":"A","datasource":{"uid":"demo-prom"},"instant":true,"expr":"7","hide":true},
			{"refId":"B","datasource":{"uid":"__expr__"},"type":"math","expression":"$A * 3"}
		],
		"from":"now-1h","to":"now"
	}`
	for _, ruleType := range []string{"alerting", "recording", "untrusted-header"} {
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/query", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("FromAlert", "true")
		req.Header.Set("X-Rule-Type", ruleType)
		if ruleType == "recording" {
			// This request must fall back to buffered execution because it has an expression.
			req.Header.Set("Accept", "application/jsonl")
		}
		rec := httptest.NewRecorder()
		builder.QueryDatasources(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.NotContains(t, rec.Header().Get("Content-Type"), "jsonl")
	}
	require.NoError(t, testutil.GatherAndCompare(reg, strings.NewReader(`
		# HELP grafana_ds_querier_rule_requests_total Rule query requests prepared for execution by rule type, datasource inputs and explicit server-side expression type.
		# TYPE grafana_ds_querier_rule_requests_total counter
		grafana_ds_querier_rule_requests_total{expression="math",inputs="single_prometheus_instant",rule_type="alerting"} 1
		grafana_ds_querier_rule_requests_total{expression="math",inputs="single_prometheus_instant",rule_type="recording"} 1
		grafana_ds_querier_rule_requests_total{expression="math",inputs="single_prometheus_instant",rule_type="unknown"} 1
	`), "grafana_ds_querier_rule_requests_total"))
}

func TestRuleQueryShape(t *testing.T) {
	prom := simplejson.MustJson([]byte(`{"datasource":{"uid":"prom","type":"prometheus"},"instant":true,"expr":"a * on (job) group_left b"}`))
	rangeQuery := simplejson.MustJson([]byte(`{"datasource":{"uid":"prom","type":"prometheus"},"instant":true,"range":true}`))
	other := simplejson.MustJson([]byte(`{"datasource":{"uid":"foo","type":"custom-plugin"},"type":"math"}`))
	reduce := simplejson.MustJson([]byte(`{"datasource":{"uid":"-100"},"type":"reduce"}`))
	threshold := simplejson.MustJson([]byte(`{"datasource":{"uid":"__expr__"},"type":"threshold"}`))
	unknown := simplejson.MustJson([]byte(`{"datasource":{"uid":"__expr__"},"type":"untrusted-type"}`))

	for _, tc := range []struct {
		name               string
		queries            []*simplejson.Json
		inputs, expression string
	}{
		{"PromQL join", []*simplejson.Json{prom}, "single_prometheus_instant", "none"},
		{"range", []*simplejson.Json{rangeQuery}, "single_prometheus_other", "none"},
		{"plugin with a type field", []*simplejson.Json{other}, "single_other", "none"},
		{"same datasource twice", []*simplejson.Json{prom, prom}, "multiple", "none"},
		{"same expression twice", []*simplejson.Json{reduce, prom, reduce}, "single_prometheus_instant", "reduce"},
		{"multiple commands", []*simplejson.Json{other, reduce, threshold, prom}, "multiple", "mixed"},
		{"unknown command", []*simplejson.Json{unknown}, "none", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inputs, expression := ruleQueryShape(tc.queries)
			require.Equal(t, tc.inputs, inputs)
			require.Equal(t, tc.expression, expression)
		})
	}
}

func TestMergeHeaders(t *testing.T) {
	tests := []struct {
		name     string
		h1       http.Header
		h2       http.Header
		expected http.Header
	}{
		{
			name: "into empty",
			h1:   http.Header{},
			h2: http.Header{
				"A": {"1", "2"},
				"B": {"3"},
			},
			expected: http.Header{
				"A": {"1", "2"},
				"B": {"3"},
			},
		},
		{
			name: "from empty",
			h1: http.Header{
				"A": {"1", "2"},
				"B": {"3"},
			},
			h2: http.Header{},
			expected: http.Header{
				"A": {"1", "2"},
				"B": {"3"},
			},
		},
		{
			name: "from nil",
			h1: http.Header{
				"A": {"1", "2"},
				"B": {"3"},
			},
			h2: nil,
			expected: http.Header{
				"A": {"1", "2"},
				"B": {"3"},
			},
		},
		{
			name: "no merging",
			h1: http.Header{
				"A": {"1", "2"},
			},
			h2: http.Header{
				"B": {"3", "4"},
			},
			expected: http.Header{
				"A": {"1", "2"},
				"B": {"3", "4"},
			},
		},
		{
			name: "with merging",
			h1: http.Header{
				"A": {"1", "2"},
			},
			h2: http.Header{
				"A": {"3", "4"},
			},
			expected: http.Header{
				"A": {"1", "2", "3", "4"},
			},
		},
		{
			name: "with duplicates",
			h1: http.Header{
				"A": {"1", "2"},
			},
			h2: http.Header{
				"A": {"2", "3"},
			},
			expected: http.Header{
				"A": {"1", "2", "3"},
			},
		},
		{
			name: "with all",
			h1: http.Header{
				"A": {"1", "2", "3"},
				"B": {"4"},
			},
			h2: http.Header{
				"A": {"3", "4"},
				"B": {"5"},
				"C": {"6"},
			},
			expected: http.Header{
				"A": {"1", "2", "3", "4"},
				"B": {"4", "5"},
				"C": {"6"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h1 := tt.h1.Clone() // don't mutate the test-data
			mergeHeaders(h1, tt.h2, log.New("test.logger"))
			require.Equal(t, tt.expected, h1)
		})
	}
}

func TestExtractKnownHeaders(t *testing.T) {
	h := http.Header{}
	h.Set(authn.OAuthPassthroughAccessTokenHeader, "token")
	h.Set(authn.OAuthPassthroughIDTokenHeader, "id-token")

	require.Equal(t, map[string]string{
		authn.OAuthPassthroughAccessTokenHeader: "token",
		authn.OAuthPassthroughIDTokenHeader:     "id-token",
	}, ExtractKnownHeaders(h))
}

type mockAuthInfo struct {
	claims.AuthInfo
}

func (main mockAuthInfo) GetExtra() map[string][]string {
	return nil
}
