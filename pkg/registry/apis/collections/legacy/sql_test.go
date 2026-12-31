package legacy

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDashboardStarsAdd(t *testing.T) {
	earlier := time.UnixMilli(1000)
	later := time.UnixMilli(2000)

	t.Run("null updated still records the dashboard", func(t *testing.T) {
		stars := &dashboardStars{OrgID: 1, UserUID: "abc"}
		stars.add("dash-a", sql.NullTime{})
		stars.add("dash-b", sql.NullTime{Time: later, Valid: true})
		stars.add("dash-c", sql.NullTime{Time: earlier, Valid: true})

		require.Equal(t, []string{"dash-a", "dash-b", "dash-c"}, stars.Dashboards)
		require.Equal(t, earlier.UnixMilli(), stars.First)
		require.Equal(t, later.UnixMilli(), stars.Last)
	})

	t.Run("all null updated leaves times unset", func(t *testing.T) {
		stars := &dashboardStars{OrgID: 1, UserUID: "abc"}
		stars.add("dash-a", sql.NullTime{})
		stars.add("dash-b", sql.NullTime{})

		require.Equal(t, []string{"dash-a", "dash-b"}, stars.Dashboards)
		require.Zero(t, stars.First)
		require.Zero(t, stars.Last)
	})
}
