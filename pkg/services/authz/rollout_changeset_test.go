package authz

import (
	"testing"

	authlib "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	changesetauthz "github.com/grafana/grafana/pkg/registry/apis/provisioning/converge/authz"
)

// The change set authorizer sends one kind per BatchCheck, so the rollout client
// routes each kind as it routes a Check, instead of sending a mixed batch to RBAC.
func TestRolloutAccessClient_RoutesChangeSetsPerKind(t *testing.T) {
	rbacClient := authlib.FixedAccessClient(true)
	zanzanaClient := authlib.FixedAccessClient(false)
	client := newRolloutAccessClient(rbacClient, zanzanaClient, map[string]float64{
		"dashboard.grafana.app/dashboards": 1,
	})

	team := changesetauthz.Location{Folder: "team", Provenance: changesetauthz.ProvenanceObserved}
	cs := changesetauthz.ChangeSet{
		Namespace: "stacks-1",
		Changes: []changesetauthz.Change{
			{ID: "folder", Action: changesetauthz.ActionCreate, Resource: schema.GroupResource{Group: "folder.grafana.app", Resource: "folders"}, Name: "new", To: &team},
			{ID: "dashboard", Action: changesetauthz.ActionCreate, Resource: schema.GroupResource{Group: "dashboard.grafana.app", Resource: "dashboards"}, Name: "dash", To: &team},
		},
	}

	decision, err := changesetauthz.NewAuthorizer(client, nil).Decide(t.Context(), &identity.StaticRequester{Type: authlib.TypeUser, UserID: 1, Namespace: "stacks-1"}, cs)
	require.NoError(t, err)
	require.True(t, decision.Allowed["folder"], "folders stay on RBAC")
	require.False(t, decision.Allowed["dashboard"], "dashboards go to Zanzana")
}
