package testinfra

import (
	"strings"
	"testing"

	"github.com/grafana/grafana/pkg/buildedition"
)

func TestResolveTestEdition(t *testing.T) {
	tests := []struct {
		name      string
		requested string
		compiled  buildedition.Edition
		want      buildedition.Edition
		wantError string
	}{
		{name: "plain OSS test", compiled: buildedition.OSS, want: buildedition.OSS},
		{name: "legacy Enterprise test", compiled: buildedition.Enterprise, want: buildedition.Enterprise},
		{name: "legacy Pro test", compiled: buildedition.Pro, want: buildedition.Pro},
		{name: "explicit Enterprise test", requested: "enterprise", compiled: buildedition.Enterprise, want: buildedition.Enterprise},
		{name: "explicit Pro test", requested: "pro", compiled: buildedition.Pro, want: buildedition.Pro},
		{name: "unknown edition", requested: "cloud", compiled: buildedition.Enterprise, wantError: "invalid GRAFANA_TEST_EDITION"},
		{name: "wrong test binary", requested: "enterprise", compiled: buildedition.OSS, wantError: "does not match"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveTestEdition(tt.requested, tt.compiled)
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("error = %v, want %q", err, tt.wantError)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("edition = %q, error = %v, want %q", got, err, tt.want)
			}
		})
	}
}
