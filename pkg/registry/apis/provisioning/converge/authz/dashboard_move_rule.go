package authz

import (
	"context"
	"fmt"

	authlib "github.com/grafana/authlib/types"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/folder"
)

// DashboardMoveRule repeats the check the dashboard API adds to a dashboard
// move. It should be deduplicated in the future, so that this check runs exactly
// the same code as the dashboard API. It applies when a dashboard moves to a
// folder that is not the root, and allows the move when the requester may
// create dashboards, without a name, in the destination folder.
type DashboardMoveRule struct{}

const dashboardMoveCheckDestination = "destination"

var dashboardResource = dashv1.DashboardResourceInfo.GroupResource()

func (DashboardMoveRule) Checks(_ context.Context, _ authlib.AuthInfo, c Change) ([]authlib.BatchCheckItem, bool, error) {
	if err := validate(c); err != nil {
		return nil, false, err
	}
	if !isDashboardMoveToFolder(c) {
		return nil, false, nil
	}
	return []authlib.BatchCheckItem{
		checkItem(dashboardMoveCheckDestination, utils.VerbCreate, dashboardResource, "", c.To.Folder),
	}, true, nil
}

func (DashboardMoveRule) Allowed(_ authlib.AuthInfo, c Change, results map[string]bool) (bool, error) {
	if err := validate(c); err != nil {
		return false, err
	}
	if !isDashboardMoveToFolder(c) {
		return false, fmt.Errorf("%w: not a dashboard move to a folder", ErrInvalidChange)
	}
	return resultOf(results, dashboardMoveCheckDestination)
}

func isDashboardMoveToFolder(c Change) bool {
	return c.Resource == dashboardResource && c.isMove() && !folder.IsRootFolderUID(c.To.Folder)
}
