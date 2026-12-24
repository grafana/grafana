//go:build !arm

package sql

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/require"
)

// A recursive CTE referenced from both the filter and an aggregate of a grouped
// query must give the same answer every time. Run with -race: the stock grouped
// iterator evaluates the two references on different goroutines.
func TestQueryFrames_RecursiveCTEInGroupedQuery(t *testing.T) {
	const ctes = `WITH RECURSIVE
		r(n, g) AS (SELECT 0, 0 UNION ALL SELECT n + 1, g FROM r WHERE n < 12),
		t(n, g) AS (SELECT 1, 1 UNION ALL SELECT n + 1, g FROM t WHERE n < 8) `
	const grouped = `SELECT AVG((SELECT COUNT(*) FROM r ci WHERE i.n <= ci.n)) AS a, COUNT(*) AS c
		FROM t i WHERE (SELECT COUNT(*) FROM r cj WHERE i.n <= cj.n) > -1
		GROUP BY i.g`

	tests := []struct {
		name  string
		query string
	}{
		{name: "top level", query: ctes + grouped},
		{name: "grouped query in a derived table", query: ctes + `SELECT x.a, x.c FROM (` + grouped + `) x`},
		{name: "grouped query in a scalar subquery", query: ctes + `SELECT (SELECT y.a FROM (` + grouped + `) y) AS a, (SELECT z.c FROM (` + grouped + `) z) AS c`},
		{name: "recursive CTE declared inside a derived table", query: `SELECT x.a, x.c FROM (` + ctes + grouped + `) x`},
	}

	db := DB{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for range 50 {
				frame, err := db.QueryFrames(t.Context(), &testTracer{}, "A", tt.query, nil)
				require.NoError(t, err)
				require.Equal(t, 1, frame.Rows())

				a, err := frame.Fields[0].FloatAt(0)
				require.NoError(t, err)
				require.Equal(t, 8.5, a)

				c, err := frame.Fields[1].FloatAt(0)
				require.NoError(t, err)
				require.Equal(t, float64(8), c)
			}
		})
	}
}

// The sequential grouped iterator must return what the stock one does.
func TestQueryFrames_SequentialGroupByMatchesStock(t *testing.T) {
	host := []string{"a", "b", "A", "c", "b", "a", "c", "a"}
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ts := []time.Time{t0, t0, t0.Add(time.Minute), t0.Add(time.Minute), t0, t0.Add(time.Hour), t0.Add(time.Hour), t0}
	level := []int64{1, 2, 1, -3, 2, 0, -3, 1}
	region := []*string{new("eu"), new("us"), new("eu"), nil, new("us"), new("us"), nil, new("eu")}
	value := []*float64{new(1.5), new(2.0), nil, new(4.0), new(-3.0), new(10.0), nil, new(0.5)}
	frames := []*data.Frame{
		data.NewFrame("",
			data.NewField("host", nil, host),
			data.NewField("region", nil, region),
			data.NewField("value", nil, value),
			data.NewField("ts", nil, ts),
			data.NewField("level", nil, level),
		).SetRefID("A"),
	}

	queries := []string{
		`SELECT host, COUNT(*) AS c, SUM(value) AS s, AVG(value) AS a, MIN(value) AS lo, MAX(value) AS hi FROM A GROUP BY host ORDER BY host`,
		`SELECT region, host, COUNT(value) AS c FROM A GROUP BY region, host ORDER BY region, host`,
		`SELECT region, COUNT(DISTINCT host) AS hosts, GROUP_CONCAT(host ORDER BY host) AS names FROM A GROUP BY region ORDER BY region`,
		`SELECT host, MIN(region) AS r, MAX(region) AS r2 FROM A GROUP BY host ORDER BY host`,
		`SELECT UPPER(host) AS h, SUM(value) AS s FROM A GROUP BY UPPER(host) HAVING SUM(value) > 0 ORDER BY UPPER(host)`,
		`SELECT host, COUNT(*) AS c FROM A WHERE value > 100 GROUP BY host`,
		`SELECT host, MAX((SELECT COUNT(*) FROM A i WHERE i.host = o.host)) AS n, SUM(value) AS s FROM A o GROUP BY host ORDER BY host`,
		`SELECT value, COUNT(*) AS c FROM A GROUP BY value ORDER BY value`,
		`SELECT ts, level, COUNT(*) AS c FROM A GROUP BY ts, level ORDER BY ts, level`,
		`SELECT level / 2 AS half, value IS NULL AS missing, COUNT(*) AS c FROM A GROUP BY level / 2, value IS NULL ORDER BY level / 2, value IS NULL`,
		`SELECT CONCAT(host, '-', region) AS k, COUNT(*) AS c FROM A GROUP BY CONCAT(host, '-', region) ORDER BY CONCAT(host, '-', region)`,
		`SELECT t.host, SUM(t.c) AS s FROM (SELECT host, region, COUNT(*) AS c FROM A GROUP BY host, region) t GROUP BY t.host ORDER BY t.host`,
	}

	stockDB := DB{stockGroupBy: true}
	db := DB{}
	for _, query := range queries {
		t.Run(query, func(t *testing.T) {
			stock, err := stockDB.QueryFrames(t.Context(), &testTracer{}, "B", query, frames)
			require.NoError(t, err)

			sequential, err := db.QueryFrames(t.Context(), &testTracer{}, "B", query, frames)
			require.NoError(t, err)

			if diff := cmp.Diff(stock, sequential, data.FrameTestCompareOptions()...); diff != "" {
				require.FailNowf(t, "result mismatch", "(-stock +sequential):%s", diff)
			}
		})
	}
}

// Expressions that warn on both sides of a grouped query append to the session's
// warning list from the filter and from the aggregates. Run with -race.
func TestQueryFrames_WarningsInGroupedQuery(t *testing.T) {
	const rows = 2000
	i := make([]int64, rows)
	g := make([]int64, rows)
	for n := range rows {
		i[n] = int64(n)
		g[n] = int64(n % 3)
	}
	frames := []*data.Frame{
		data.NewFrame("", data.NewField("i", nil, i), data.NewField("g", nil, g)).SetRefID("A"),
	}

	db := DB{}
	frame, err := db.QueryFrames(t.Context(), &testTracer{}, "B",
		`SELECT g, COUNT(i / 0) AS s, COUNT(*) AS n FROM A WHERE (i / 0) IS NULL GROUP BY g`, frames)
	require.NoError(t, err)
	require.Equal(t, 3, frame.Rows())
}
