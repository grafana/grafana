package api

import (
	"testing"
)

func TestSSOTokenAllowedPath(t *testing.T) {
	tests := []struct {
		name      string
		proxyPath string
		allowed   bool
	}{
		{name: "plugins list", proxyPath: "plugins", allowed: true},
		{name: "plugin by id", proxyPath: "plugins/grafana-clock-panel", allowed: true},
		{name: "plugin entitlement", proxyPath: "plugins/grafana-clock-panel/entitlement", allowed: true},
		{name: "plugin entitlement leading slash", proxyPath: "/plugins/grafana-clock-panel/entitlement", allowed: true},
		{name: "plugin versions", proxyPath: "plugins/grafana-clock-panel/versions", allowed: true},
		{name: "plugin docs manifest", proxyPath: "plugins/grafana-clock-panel/versions/1.2.3/docs/manifest", allowed: true},
		{name: "plugin docs manifest leading slash", proxyPath: "/plugins/grafana-clock-panel/versions/1.2.3/docs/manifest", allowed: true},
		{name: "plugin docs manifest subpath", proxyPath: "plugins/grafana-clock-panel/versions/1.2.3/docs/manifest/extra", allowed: false},
		{name: "plugin docs without manifest", proxyPath: "plugins/grafana-clock-panel/versions/1.2.3/docs", allowed: false},
		{name: "plugin docs manifest on another path", proxyPath: "plugins/grafana-clock-panel/other/1.2.3/docs/manifest", allowed: false},
		{name: "plugin docs manifest with extra segment", proxyPath: "plugins/grafana-clock-panel/../versions/1.2.3/docs/manifest", allowed: false},
		{name: "dashboards list", proxyPath: "dashboards", allowed: true},
		{name: "entitlement subpath", proxyPath: "plugins/grafana-clock-panel/entitlement/extra", allowed: false},
		{name: "unrelated path", proxyPath: "plugins/grafana-clock-panel/install", allowed: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ssoTokenAllowedPath(tt.proxyPath); got != tt.allowed {
				t.Errorf("ssoTokenAllowedPath(%q) = %v, want %v", tt.proxyPath, got, tt.allowed)
			}
		})
	}
}
