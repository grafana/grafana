package dtos

import (
	"github.com/grafana/grafana/pkg/components/simplejson"
	legacydashboards "github.com/grafana/grafana/pkg/legacyapi/dashboards"
)

type DashboardMeta = legacydashboards.DashboardMeta

type DashboardFullWithMeta struct {
	Meta      DashboardMeta    `json:"meta"`
	Dashboard *simplejson.Json `json:"dashboard"`
}

type DashboardRedirect struct {
	RedirectUri string `json:"redirectUri"`
}

type RestoreDashboardVersionCommand struct {
	Version int64 `json:"version" binding:"Required"`
}
