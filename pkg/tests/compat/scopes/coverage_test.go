//go:build enterprise

package scopes

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/tests/compat"
)

func TestUncoveredScopeResources(t *testing.T) {
	served := map[schema.GroupResource]compat.Resource{
		gv.WithResource("scopes").GroupResource():                {Kind: "Scope"},
		gv.WithResource("newscopes").GroupResource():             {Kind: "NewScope"},
		gv.WithResource("externalscopes").GroupResource():        {Kind: "ExternalScope"},
		{Group: "dashboard.grafana.app", Resource: "dashboards"}: {Kind: "Dashboard"},
	}
	covered := []fixture{{resource: "scopes", kind: "Scope"}}
	waivers := map[string]string{"externalscopes": "requires an external provider"}
	require.Equal(t, []string{"newscopes"}, uncoveredScopeResources(served, covered, waivers))
}
