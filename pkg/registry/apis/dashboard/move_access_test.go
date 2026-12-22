package dashboard

import (
	"context"
	"errors"
	"testing"

	authlib "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

var (
	viewerVerbs = []string{utils.VerbGet}
	editorVerbs = []string{utils.VerbGet, utils.VerbUpdate, utils.VerbDelete}
	adminVerbs  = []string{utils.VerbGet, utils.VerbUpdate, utils.VerbDelete, utils.VerbSetPermissions}
)

type folderTierAccessClient struct {
	authlib.AccessClient
	byFolder  map[string][]string
	callErr   error
	resultErr error
	drop      string
	got       []authlib.BatchCheckItem
}

func (c *folderTierAccessClient) BatchCheck(_ context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	c.got = req.Checks
	if c.callErr != nil {
		return authlib.BatchCheckResponse{}, c.callErr
	}
	results := make(map[string]authlib.BatchCheckResult, len(req.Checks))
	for _, item := range req.Checks {
		if item.CorrelationID == c.drop {
			continue
		}
		allowed := false
		for _, verb := range c.byFolder[item.Folder] {
			allowed = allowed || verb == item.Verb
		}
		results[item.CorrelationID] = authlib.BatchCheckResult{Allowed: allowed, Error: c.resultErr}
	}
	return authlib.BatchCheckResponse{Results: results}, nil
}

func TestCheckMoveAccess(t *testing.T) {
	ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: authlib.TypeUser, UserUID: "editor", OrgID: 1})
	const authzDiagnostic = "dial tcp 10.0.0.7:10000: connect: connection refused"

	tests := []struct {
		name           string
		byFolder       map[string][]string
		from, to       string
		callErr        error
		resultErr      error
		drop           string
		wantEscalation bool
		wantAnErr      bool
		wantInternal   bool
	}{
		{
			name:     "editor moving into a folder they administer",
			byFolder: map[string][]string{"team": editorVerbs, "own": adminVerbs},
			from:     "team", to: "own",
			wantEscalation: true,
		},
		{
			name:     "editor moving a root dashboard into a folder they administer",
			byFolder: map[string][]string{"": editorVerbs, "own": adminVerbs},
			from:     "", to: "own",
			wantEscalation: true,
		},
		{
			name:     "viewer tier moving into an editor folder",
			byFolder: map[string][]string{"team": viewerVerbs, "other": editorVerbs},
			from:     "team", to: "other",
			wantEscalation: true,
		},
		{
			name:     "editor moving between folders they edit",
			byFolder: map[string][]string{"team": editorVerbs, "team2": editorVerbs},
			from:     "team", to: "team2",
		},
		{
			name:     "admin moving into a folder where they are editor",
			byFolder: map[string][]string{"own": adminVerbs, "team": editorVerbs},
			from:     "own", to: "team",
		},
		{
			name:     "admin of the dashboard itself moving into a folder they administer",
			byFolder: map[string][]string{"team": adminVerbs, "own": adminVerbs},
			from:     "team", to: "own",
		},
		{
			name:     "missing result fails closed",
			byFolder: map[string][]string{"team": editorVerbs, "team2": editorVerbs},
			from:     "team", to: "team2",
			drop:      "newFolder-setperms",
			wantAnErr: true,
		},
		{
			name:     "result error fails closed without its message",
			byFolder: map[string][]string{"team": editorVerbs, "team2": editorVerbs},
			from:     "team", to: "team2",
			resultErr:    errors.New(authzDiagnostic),
			wantInternal: true,
		},
		{
			name:     "call error fails closed without its message",
			byFolder: map[string][]string{"team": editorVerbs, "team2": editorVerbs},
			from:     "team", to: "team2",
			callErr:      errors.New(authzDiagnostic),
			wantInternal: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &folderTierAccessClient{byFolder: tt.byFolder, callErr: tt.callErr, resultErr: tt.resultErr, drop: tt.drop}
			b := &DashboardsAPIBuilder{accessClient: client}

			err := b.checkMoveAccess(ctx, "default", "target", tt.from, tt.to)

			switch {
			case tt.wantEscalation:
				require.True(t, apierrors.IsForbidden(err), err)
				require.ErrorContains(t, err, errMoveAccessEscalation.Error())
			case tt.wantInternal:
				require.True(t, apierrors.IsInternalError(err), err)
				require.NotContains(t, err.Error(), authzDiagnostic)
			case tt.wantAnErr:
				require.Error(t, err)
				require.False(t, apierrors.IsForbidden(err), err)
			default:
				require.NoError(t, err)
			}
		})
	}

	t.Run("refuses the move without an access client", func(t *testing.T) {
		b := &DashboardsAPIBuilder{}

		err := b.checkMoveAccess(ctx, "default", "target", "team", "own")

		require.True(t, apierrors.IsForbidden(err), err)
	})

	t.Run("checks the dashboard in both folders with fresh data", func(t *testing.T) {
		client := &folderTierAccessClient{byFolder: map[string][]string{}}
		b := &DashboardsAPIBuilder{accessClient: client}

		require.NoError(t, b.checkMoveAccess(ctx, "default", "target", "team", "own"))

		gvr := dashv1.DashboardResourceInfo.GroupVersionResource()
		folders := map[string]int{}
		for _, item := range client.got {
			require.Equal(t, gvr.Group, item.Group)
			require.Equal(t, gvr.Resource, item.Resource)
			require.Equal(t, "target", item.Name)
			require.False(t, item.FreshnessTimestamp.IsZero(), item.CorrelationID)
			folders[item.Folder]++
		}
		require.Equal(t, map[string]int{"team": len(dashboardTierProbes), "own": len(dashboardTierProbes)}, folders)
	})
}
