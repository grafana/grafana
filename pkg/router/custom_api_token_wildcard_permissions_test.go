package router

import "testing"

func TestCustomAPITokenWildcardPermissions(t *testing.T) {
	testCustomAPITokenPermissions(t, "*.*.x.grafana.app")
}
