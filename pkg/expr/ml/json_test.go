package ml

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/api/response"
)

func TestUnmarshalCommandJSONCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name         string
		query        string
		wantErr      string
		wantInterval time.Duration
		wantExpr     string
	}{
		{name: "case insensitive names", query: strings.NewReplacer(`"type"`, `"TYPE"`, `"intervalMs"`, `"INTERVALMS"`, `"config"`, `"CONFIG"`, `"datasource_uid"`, `"DATASOURCE_UID"`).Replace(outlierQuery)},
		{name: "duplicate type uses last value", query: strings.Replace(outlierQuery, `"type": "outlier"`, `"type":"invalid","type":"outlier"`, 1)},
		{name: "null clears string", query: strings.Replace(outlierQuery, `"type": "outlier"`, `"type":"outlier","type":null`, 1), wantErr: "required field 'type' is not specified or empty"},
		{name: "null interval uses default", query: strings.Replace(outlierQuery, `1234`, `null`, 1), wantInterval: defaultInterval},
		{name: "unpaired surrogate", query: strings.Replace(outlierQuery, `go_goroutines{}`, `\ud800`, 1), wantExpr: "\ufffd"},
		{name: "delimiters remain significant", query: strings.Replace(outlierQuery, `datasource_uid`, `datasourceuid`, 1), wantErr: "required field `config.datasource_uid`"},
		{name: "null config", query: `{"type":"outlier","config":null}`, wantErr: "required field 'config' is not specified"},
		{name: "trailing JSON", query: outlierQuery + `{}`, wantErr: "failed to unmarshal Machine learning command"},
		{name: "truncated JSON", query: strings.TrimSpace(outlierQuery)[:len(strings.TrimSpace(outlierQuery))-1], wantErr: "failed to unmarshal Machine learning command"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd, err := UnmarshalCommand([]byte(tc.query), "https://grafana.com")
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			outlier := cmd.(*OutlierCommand)
			require.Equal(t, "a4ce599c-4c93-44b9-be5b-76385b8c01be", outlier.config.DatasourceUID)
			require.Equal(t, 0.83, outlier.config.Algorithm["sensitivity"])
			if tc.wantInterval != 0 {
				require.Equal(t, tc.wantInterval, outlier.interval)
			}
			if tc.wantExpr != "" {
				require.Equal(t, tc.wantExpr, outlier.config.QueryParams["expr"])
			}
		})
	}
}

func TestUnmarshalCommandDuplicateMapValues(t *testing.T) {
	query := strings.Replace(outlierQuery, `"sensitivity": 0.83`, `"sensitivity":0.83,"config":{"replacement":true}`, 1)
	cmd, err := UnmarshalCommand([]byte(query), "https://grafana.com")
	require.NoError(t, err)
	require.Equal(t, map[string]any{"replacement": true}, cmd.(*OutlierCommand).config.Algorithm["config"])
}

func TestOutlierJSONWireCompatibility(t *testing.T) {
	cmd, err := UnmarshalCommand([]byte(outlierQuery), "https://grafana.com/?a=<b>&c=d")
	require.NoError(t, err)
	outlier := cmd.(*OutlierCommand)
	outlier.config.QueryParams = nil
	outlier.config.Query = "up"
	now := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	_, err = outlier.Execute(now, now, func(_, _ string, payload []byte) (response.Response, error) {
		require.NotContains(t, string(payload), `"query_params"`)
		require.Contains(t, string(payload), `"grafana_url":"https://grafana.com/?a=\u003cb\u003e\u0026c=d"`)
		require.Contains(t, string(payload), `"start":"2026-01-02T03:04:05.123456789"`)
		require.Contains(t, string(payload), `"algorithm":{"config":{"epsilon":7.667},"name":"dbscan","sensitivity":0.83}`)
		return response.CreateNormalResponse(nil, []byte(`{"STATUS":"success"}`), http.StatusNoContent), nil
	})
	require.NoError(t, err)
}
