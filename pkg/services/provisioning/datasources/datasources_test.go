package datasources

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/correlations"
)

func TestMakeCreateCorrelationCommandJSON(t *testing.T) {
	for _, tc := range []struct {
		name      string
		config    any
		want      correlations.CorrelationConfig
		wantError bool
	}{
		{
			name: "case insensitive fields and nested target values",
			config: map[string]any{
				"FIELD":           "message",
				"TARGET":          map[string]any{"query": "<value>&", "limit": 10, "enabled": false},
				"TRANSFORMATIONS": []any{map[string]any{"TYPE": "regex", "EXPRESSION": "(.*)", "MAPVALUE": "value"}},
			},
			want: correlations.CorrelationConfig{
				Field:           "message",
				Target:          map[string]any{"query": "<value>&", "limit": float64(10), "enabled": false},
				Transformations: correlations.Transformations{{Type: "regex", Expression: "(.*)", MapValue: "value"}},
			},
		},
		{
			name:   "nil collections",
			config: map[string]any{"target": map[string]any(nil), "transformations": []any(nil)},
		},
		{
			name: "delimiters are significant in field names",
			config: map[string]any{
				"transformations": []any{map[string]any{"type": "logfmt", "map_value": "ignored", "map-value": "ignored"}},
			},
			want: correlations.CorrelationConfig{Transformations: correlations.Transformations{{Type: "logfmt"}}},
		},
		{
			name:      "invalid field type",
			config:    map[string]any{"field": 42},
			wantError: true,
		},
		{
			name:      "unsupported JSON value",
			config:    map[string]any{"target": make(chan int)},
			wantError: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command, err := makeCreateCorrelationCommand(t.Context(), map[string]any{
				"label":       "Logs to traces",
				"description": "Find related traces",
				"targetUID":   "target",
				"config":      tc.config,
			}, "source", "loki", "tempo", 1)
			if tc.wantError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, command.Config)
		})
	}
}
