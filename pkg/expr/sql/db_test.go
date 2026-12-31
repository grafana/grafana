//go:build !arm

package sql

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"

	mysql "github.com/dolthub/go-mysql-server/sql"
	"github.com/dolthub/go-mysql-server/sql/plan"
	"github.com/dolthub/go-mysql-server/sql/types"
	"github.com/google/go-cmp/cmp"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

func TestQueryFrames(t *testing.T) {
	db := DB{}

	tests := []struct {
		name         string
		query        string
		input_frames []*data.Frame
		expected     *data.Frame
	}{
		{
			name:         "valid query with no input frames, one row one column",
			query:        `SELECT '1' AS 'n';`,
			input_frames: []*data.Frame{},
			expected: data.NewFrame(
				"sqlExpressionRefId",
				data.NewField("n", nil, []string{"1"}),
			).SetRefID("sqlExpressionRefId"),
		},
		{
			name:         "valid query with no input frames, one row two columns",
			query:        `SELECT 'sam' AS 'name', 40 AS 'age';`,
			input_frames: []*data.Frame{},
			expected: data.NewFrame(
				"sqlExpressionRefId",
				data.NewField("name", nil, []string{"sam"}),
				data.NewField("age", nil, []int8{40}),
			).SetRefID("sqlExpressionRefId"),
		},
		{
			// TODO: Also ORDER BY to ensure the order is preserved
			name:  "query all rows from single input frame",
			query: `SELECT * FROM inputFrameRefId LIMIT 1;`,
			input_frames: []*data.Frame{
				data.NewFrame(
					"",
					//nolint:misspell
					data.NewField("OSS Projects with Typos", nil, []string{"Garfana", "Pormetheus"}),
				).SetRefID("inputFrameRefId"),
			},
			expected: data.NewFrame(
				"sqlExpressionRefId",
				data.NewField("OSS Projects with Typos", nil, []string{"Garfana"}),
			).SetRefID("sqlExpressionRefId"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame, err := db.QueryFrames(t.Context(), &testTracer{}, "sqlExpressionRefId", tt.query, tt.input_frames)
			require.NoError(t, err)

			if diff := cmp.Diff(tt.expected, frame, data.FrameTestCompareOptions()...); diff != "" {
				require.FailNowf(t, "Result mismatch (-want +got):%s\n", diff)
			}
		})
	}
}

func TestQueryFramesInOut(t *testing.T) {
	frameA := &data.Frame{
		RefID: "a",
		Name:  "a",
		Fields: []*data.Field{
			data.NewField("time", nil, []time.Time{time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC), time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)}),
			data.NewField("time_nullable", nil, []*time.Time{new(time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)), nil}),

			data.NewField("string", nil, []string{"cat", "dog"}),
			data.NewField("null_nullable", nil, []*string{new("cat"), nil}),

			data.NewField("bool", nil, []bool{true, false}),
			data.NewField("bool_nullable", nil, []*bool{new(true), nil}),

			// Floats
			data.NewField("float32", nil, []float32{1, 3}),
			data.NewField("float32_nullable", nil, []*float32{new(float32(2.0)), nil}),

			data.NewField("float64", nil, []float64{1, 3}),
			data.NewField("float64_nullable", nil, []*float64{new(float64(2.0)), nil}),

			// Ints
			data.NewField("int8", nil, []int8{1, 3}),
			data.NewField("int8_nullable", nil, []*int8{new(int8(2)), nil}),

			data.NewField("int16", nil, []int16{1, 3}),
			data.NewField("int16_nullable", nil, []*int16{new(int16(2)), nil}),

			data.NewField("int32", nil, []int32{1, 3}),
			data.NewField("int32_nullable", nil, []*int32{new(int32(2)), nil}),

			data.NewField("int64", nil, []int64{1, 3}),
			data.NewField("int64_nullable", nil, []*int64{new(int64(2)), nil}),

			// Unsigned Ints
			data.NewField("uint8", nil, []uint8{1, 3}),
			data.NewField("uint8_nullable", nil, []*uint8{new(uint8(2)), nil}),

			data.NewField("uint16", nil, []uint16{1, 3}),
			data.NewField("uint16_nullable", nil, []*uint16{new(uint16(2)), nil}),

			data.NewField("uint32", nil, []uint32{1, 3}),
			data.NewField("uint32_nullable", nil, []*uint32{new(uint32(2)), nil}),

			data.NewField("uint64", nil, []uint64{1, 3}),
			data.NewField("uint64_nullable", nil, []*uint64{new(uint64(2)), nil}),
		},
	}

	// Same as input but float32/64 fields always become nullable so NaN/Inf can be mapped to null
	expected := &data.Frame{
		RefID: "b",
		Name:  "b",
		Fields: []*data.Field{
			data.NewField("time", nil, []time.Time{time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC), time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)}),
			data.NewField("time_nullable", nil, []*time.Time{new(time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)), nil}),

			data.NewField("string", nil, []string{"cat", "dog"}),
			data.NewField("null_nullable", nil, []*string{new("cat"), nil}),

			data.NewField("bool", nil, []bool{true, false}),
			data.NewField("bool_nullable", nil, []*bool{new(true), nil}),

			// Floats
			data.NewField("float32", nil, []*float32{new(float32(1)), new(float32(3))}),
			data.NewField("float32_nullable", nil, []*float32{new(float32(2.0)), nil}),

			data.NewField("float64", nil, []*float64{new(float64(1)), new(float64(3))}),
			data.NewField("float64_nullable", nil, []*float64{new(float64(2.0)), nil}),

			// Ints
			data.NewField("int8", nil, []int8{1, 3}),
			data.NewField("int8_nullable", nil, []*int8{new(int8(2)), nil}),

			data.NewField("int16", nil, []int16{1, 3}),
			data.NewField("int16_nullable", nil, []*int16{new(int16(2)), nil}),

			data.NewField("int32", nil, []int32{1, 3}),
			data.NewField("int32_nullable", nil, []*int32{new(int32(2)), nil}),

			data.NewField("int64", nil, []int64{1, 3}),
			data.NewField("int64_nullable", nil, []*int64{new(int64(2)), nil}),

			// Unsigned Ints
			data.NewField("uint8", nil, []uint8{1, 3}),
			data.NewField("uint8_nullable", nil, []*uint8{new(uint8(2)), nil}),

			data.NewField("uint16", nil, []uint16{1, 3}),
			data.NewField("uint16_nullable", nil, []*uint16{new(uint16(2)), nil}),

			data.NewField("uint32", nil, []uint32{1, 3}),
			data.NewField("uint32_nullable", nil, []*uint32{new(uint32(2)), nil}),

			data.NewField("uint64", nil, []uint64{1, 3}),
			data.NewField("uint64_nullable", nil, []*uint64{new(uint64(2)), nil}),
		},
	}

	db := DB{}
	qry := `SELECT * from a`

	resultFrame, err := db.QueryFrames(t.Context(), &testTracer{}, "b", qry, []*data.Frame{frameA})
	require.NoError(t, err)

	if diff := cmp.Diff(expected, resultFrame, data.FrameTestCompareOptions()...); diff != "" {
		require.FailNowf(t, "Result mismatch (-want +got):%s\n", diff)
	}
}

func TestQueryFramesNumericSelect(t *testing.T) {
	expectedFrame := &data.Frame{
		RefID: "a",
		Name:  "a",
		Fields: []*data.Field{
			data.NewField("decimal", nil, []*float64{new(2.35)}),
			data.NewField("tinySigned", nil, []int8{-128}),
			data.NewField("smallSigned", nil, []int16{-32768}),
			data.NewField("mediumSigned", nil, []int32{-8388608}),
			data.NewField("intSigned", nil, []int32{-2147483648}),
			data.NewField("bigSigned", nil, []int64{-9223372036854775808}),
			data.NewField("tinyUnsigned", nil, []uint8{255}),
			data.NewField("smallUnsigned", nil, []uint16{65535}),
			data.NewField("mediumUnsigned", nil, []int32{16777215}),
			data.NewField("intUnsigned", nil, []uint32{4294967295}),
			data.NewField("bigUnsigned", nil, []uint64{18446744073709551615}),
		},
	}

	db := DB{}
	qry := `SELECT 2.35 AS 'decimal', 
	-128 AS 'tinySigned', 
	-32768 AS 'smallSigned', 
	-8388608 AS 'mediumSigned', 
	-2147483648 AS 'intSigned',
	-9223372036854775808 AS 'bigSigned',
	255 AS 'tinyUnsigned', 
	65535 AS 'smallUnsigned', 
	16777215 AS 'mediumUnsigned', 
	4294967295 AS 'intUnsigned',
	18446744073709551615 AS 'bigUnsigned'`

	resultFrame, err := db.QueryFrames(t.Context(), &testTracer{}, "a", qry, []*data.Frame{})
	require.NoError(t, err)

	if diff := cmp.Diff(expectedFrame, resultFrame, data.FrameTestCompareOptions()...); diff != "" {
		require.FailNowf(t, "Result mismatch (-want +got):%s\n", diff)
	}
}

func TestQueryFramesSampleAggregates(t *testing.T) {
	input := data.NewFrame("a", data.NewField("v", nil, []float64{1, 2, 3, 4}))
	input.RefID = "a"

	db := DB{}
	qry := `SELECT STDDEV_SAMP(v) AS sd, VAR_SAMP(v) AS vr FROM a`

	resultFrame, err := db.QueryFrames(t.Context(), &testTracer{}, "b", qry, []*data.Frame{input})
	require.NoError(t, err)
	require.Len(t, resultFrame.Fields, 2)

	stddev, ok := resultFrame.Fields[0].ConcreteAt(0)
	require.True(t, ok)
	require.InDelta(t, 1.2909944487358056, stddev, 1e-12)

	variance, ok := resultFrame.Fields[1].ConcreteAt(0)
	require.True(t, ok)
	require.InDelta(t, 1.6666666666666667, variance, 1e-12)
}

func TestQueryFramesDateTimeSelect(t *testing.T) {
	expectedFrame := &data.Frame{
		RefID: "a",
		Name:  "a",
		Fields: []*data.Field{
			data.NewField("ts", nil, []*time.Time{
				new(time.Date(2025, 2, 3, 3, 0, 0, 0, time.UTC)),
			}),
		},
	}

	db := DB{}

	qry := `SELECT str_to_date('2025-02-03T03:00:00','%Y-%m-%dT%H:%i:%s') as ts`

	f, err := db.QueryFrames(t.Context(), &testTracer{}, "a", qry, nil)
	require.NoError(t, err)

	if diff := cmp.Diff(expectedFrame, f, data.FrameTestCompareOptions()...); diff != "" {
		require.FailNowf(t, "Result mismatch (-want +got):%s\n", diff)
	}
}

func TestMySQLColToFieldType_TimeTypes(t *testing.T) {
	supported := []struct {
		name    string
		colType mysql.Type
	}{
		{name: "date", colType: types.Date},
		{name: "datetime(0)", colType: types.Datetime},
		{name: "datetime(3)", colType: types.Datetime3},
		{name: "datetime(6)", colType: types.DatetimeMaxPrecision},
		{name: "timestamp(0)", colType: types.Timestamp},
		{name: "timestamp(6)", colType: types.TimestampMaxPrecision},
	}

	for _, tt := range supported {
		t.Run(tt.name, func(t *testing.T) {
			fT, err := MySQLColToFieldType(&mysql.Column{Name: "t", Type: tt.colType, Nullable: false})
			require.NoError(t, err)
			require.Equal(t, data.FieldTypeTime, fT)

			nullableFT, err := MySQLColToFieldType(&mysql.Column{Name: "t", Type: tt.colType, Nullable: true})
			require.NoError(t, err)
			require.Equal(t, data.FieldTypeNullableTime, nullableFT)
		})
	}

	unsupported := []struct {
		name    string
		colType mysql.Type
	}{
		{name: "time timespan", colType: types.Time},
		{name: "year", colType: types.Year},
	}

	for _, tt := range unsupported {
		t.Run("unsupported "+tt.name, func(t *testing.T) {
			_, err := MySQLColToFieldType(&mysql.Column{Name: "t", Type: tt.colType})
			require.Error(t, err)
			require.Contains(t, err.Error(), "unsupported type for column t")
		})
	}
}

func TestQueryFrames_DateFunctions(t *testing.T) {
	base := time.Date(2025, 1, 15, 10, 30, 0, 0, time.UTC)
	input := data.NewFrame("A",
		data.NewField("time", nil, []time.Time{base}),
		data.NewField("epoch", nil, []int64{1700000000}),
	).SetRefID("A")

	inputWithNull := data.NewFrame("A",
		data.NewField("id", nil, []int64{1, 2}),
		data.NewField("nullable_time", nil, []*time.Time{&base, nil}),
	).SetRefID("A")

	tests := []struct {
		name  string
		input *data.Frame
		query string
		want  *data.Field
	}{
		{
			name:  "DATE_ADD",
			input: input,
			query: `SELECT DATE_ADD(time, INTERVAL 1 HOUR) AS t FROM A`,
			want:  data.NewField("t", nil, []*time.Time{new(base.Add(time.Hour))}),
		},
		{
			name:  "DATE_ADD fractional microseconds",
			input: input,
			query: `SELECT DATE_ADD(time, INTERVAL 500000 MICROSECOND) AS t FROM A`,
			want:  data.NewField("t", nil, []*time.Time{new(base.Add(500 * time.Millisecond))}),
		},
		{
			name:  "DATE_SUB",
			input: input,
			query: `SELECT DATE_SUB(time, INTERVAL 30 MINUTE) AS t FROM A`,
			want:  data.NewField("t", nil, []*time.Time{new(base.Add(-30 * time.Minute))}),
		},
		{
			name:  "TIMESTAMPADD",
			input: input,
			query: `SELECT TIMESTAMPADD(MINUTE, 15, time) AS t FROM A`,
			want:  data.NewField("t", nil, []*time.Time{new(base.Add(15 * time.Minute))}),
		},
		{
			name:  "FROM_UNIXTIME",
			input: input,
			query: `SELECT FROM_UNIXTIME(epoch) AS t FROM A`,
			want:  data.NewField("t", nil, []*time.Time{new(time.Unix(1700000000, 0).UTC())}),
		},
		{
			name:  "CAST AS DATETIME(3)",
			input: input,
			query: `SELECT CAST('2025-01-15 10:30:00.123' AS DATETIME(3)) AS t FROM A`,
			want:  data.NewField("t", nil, []*time.Time{new(time.Date(2025, 1, 15, 10, 30, 0, 123_000_000, time.UTC))}),
		},
		{
			name:  "CAST AS DATE",
			input: input,
			query: `SELECT CAST(time AS DATE) AS t FROM A`,
			want:  data.NewField("t", nil, []*time.Time{new(time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC))}),
		},
		{
			name:  "LAST_DAY",
			input: input,
			query: `SELECT LAST_DAY(time) AS t FROM A`,
			want:  data.NewField("t", nil, []*time.Time{new(time.Date(2025, 1, 31, 0, 0, 0, 0, time.UTC))}),
		},
		{
			name:  "DATE_ADD with NULL row",
			input: inputWithNull,
			query: `SELECT DATE_ADD(nullable_time, INTERVAL 1 HOUR) AS t FROM A ORDER BY id`,
			want:  data.NewField("t", nil, []*time.Time{new(base.Add(time.Hour)), nil}),
		},
	}

	db := DB{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame, err := db.QueryFrames(t.Context(), &testTracer{}, "B", tt.query, []*data.Frame{tt.input})
			require.NoError(t, err)
			require.Len(t, frame.Fields, 1)
			if diff := cmp.Diff(tt.want, frame.Fields[0], data.FrameTestCompareOptions()...); diff != "" {
				require.FailNowf(t, "Result mismatch (-want +got):%s\n", diff)
			}
		})
	}
}

func TestQueryFramesTimeLocation(t *testing.T) {
	instants := []time.Time{time.Unix(1700000000, 0), time.Unix(1700000015, 0), time.Unix(1700000030, 0)}
	inZone := func(loc *time.Location) []time.Time {
		out := make([]time.Time, len(instants))
		for i, ts := range instants {
			out[i] = ts.In(loc)
		}
		return out
	}
	utcFrame := data.NewFrame("", data.NewField("ts", nil, inZone(time.UTC)))
	utcFrame.RefID = "A"
	plusTwo := inZone(time.FixedZone("UTC+2", 2*60*60))
	zonedFrame := data.NewFrame("",
		data.NewField("ts", nil, plusTwo),
		data.NewField("nts", nil, []*time.Time{&plusTwo[0], nil, &plusTwo[2]}),
	)
	zonedFrame.RefID = "B"

	tests := []struct {
		name  string
		query string
		want  []any
	}{
		{
			name:  "group by matches the same instant across frames",
			query: "SELECT COUNT(*) AS v FROM (SELECT ts FROM A UNION ALL SELECT ts FROM B) t GROUP BY ts ORDER BY ts",
			want:  []any{int64(2), int64(2), int64(2)},
		},
		{
			name:  "count distinct matches the same instant across frames",
			query: "SELECT COUNT(DISTINCT ts) AS v FROM (SELECT ts FROM A UNION ALL SELECT ts FROM B) t",
			want:  []any{int64(3)},
		},
		{
			name:  "union removes the same instant across frames",
			query: "SELECT COUNT(*) AS v FROM (SELECT ts FROM A UNION SELECT ts FROM B) t",
			want:  []any{int64(3)},
		},
		{
			name:  "cast to text shows the UTC wall clock",
			query: "SELECT CAST(ts AS CHAR) AS v FROM B ORDER BY ts LIMIT 1",
			want:  []any{"2023-11-14 22:13:20"},
		},
		{
			name:  "cast of a nullable time to text shows the UTC wall clock",
			query: "SELECT CAST(nts AS CHAR) AS v FROM B WHERE nts IS NOT NULL ORDER BY nts LIMIT 1",
			want:  []any{"2023-11-14 22:13:20"},
		},
	}

	db := DB{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame, err := db.QueryFrames(t.Context(), &testTracer{}, "C", tt.query, []*data.Frame{utcFrame, zonedFrame})
			require.NoError(t, err)
			require.Len(t, frame.Fields, 1)
			got := make([]any, frame.Fields[0].Len())
			for i := range got {
				got[i], _ = frame.Fields[0].ConcreteAt(i)
			}
			require.Equal(t, tt.want, got)
		})
	}
}

func TestQueryFramesUsesUTCWhateverTheHostZone(t *testing.T) {
	hostZone := time.Local
	time.Local = time.FixedZone("UTC+5", 5*60*60)
	t.Cleanup(func() { time.Local = hostZone })

	frame := data.NewFrame("", data.NewField("ts", nil, []time.Time{time.Unix(1700000000, 0).In(time.Local)}))
	frame.RefID = "A"

	tests := []struct {
		name  string
		query string
		want  any
	}{
		{
			name:  "from_unixtime gives the UTC wall clock",
			query: "SELECT CAST(FROM_UNIXTIME(1700000000) AS CHAR) AS v",
			want:  "2023-11-14 22:13:20",
		},
		{
			name:  "a time cast to text parses back to the same instant",
			query: "SELECT CAST(UNIX_TIMESTAMP(CAST(ts AS CHAR)) AS SIGNED) AS v FROM A",
			want:  int64(1700000000),
		},
	}

	db := DB{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := db.QueryFrames(t.Context(), &testTracer{}, "C", tt.query, []*data.Frame{frame})
			require.NoError(t, err)
			require.Len(t, result.Fields, 1)
			require.Equal(t, 1, result.Fields[0].Len())
			got, _ := result.Fields[0].ConcreteAt(0)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestNaNBecomesNull(t *testing.T) {
	f := &data.Frame{
		RefID: "a",
		Name:  "a",
		Fields: []*data.Field{
			data.NewField("d", nil, []float64{2.35, math.NaN()}),
			data.NewField("e", nil, []*float64{new(3.1), new(math.NaN())}),
		},
	}

	expectedFrame := &data.Frame{
		RefID: "b",
		Name:  "b",
		Fields: []*data.Field{
			data.NewField("d", nil, []*float64{new(2.35), nil}),
			data.NewField("e", nil, []*float64{new(3.1), nil}),
		},
	}

	db := DB{}
	qry := `SELECT * FROM a`

	ret, err := db.QueryFrames(t.Context(), &testTracer{}, "b", qry, []*data.Frame{f})

	if diff := cmp.Diff(expectedFrame, ret, data.FrameTestCompareOptions()...); diff != "" {
		require.FailNowf(t, "Result mismatch (-want +got):%s\n", diff)
	}

	require.NoError(t, err)
}

func TestFrameToSQLAndBack_JSONRoundtrip(t *testing.T) {
	expectedFrame := &data.Frame{
		RefID: "json_test",
		Name:  "json_test",
		Fields: []*data.Field{
			data.NewField("id", nil, []int64{1, 2}),
			data.NewField("payload", nil, []json.RawMessage{
				json.RawMessage(`{"foo":1}`),
				json.RawMessage(`{"bar":"baz"}`),
			}),
		},
	}

	db := DB{}

	query := `SELECT * FROM json_test`

	resultFrame, err := db.QueryFrames(t.Context(), &testTracer{}, "json_test", query, data.Frames{expectedFrame})
	require.NoError(t, err)

	// Use custom compare options that ignore Name and RefID
	opts := append(
		data.FrameTestCompareOptions(),
		cmp.FilterPath(func(p cmp.Path) bool {
			return p.String() == "Name" || p.String() == "RefID"
		}, cmp.Ignore()),
	)

	if diff := cmp.Diff(expectedFrame, resultFrame, opts...); diff != "" {
		require.FailNowf(t, "Frame mismatch (-want +got):\n%s", diff)
	}
}

func TestQueryFrames_JSONFilter(t *testing.T) {
	input := &data.Frame{
		RefID: "A",
		Name:  "A",
		Fields: []*data.Field{
			data.NewField("title", nil, []string{"Bug report", "Feature request"}),
			data.NewField("labels", nil, []json.RawMessage{
				json.RawMessage(`["type/bug", "priority/high"]`),
				json.RawMessage(`["type/feature", "priority/low"]`),
			}),
		},
	}

	expected := &data.Frame{
		RefID: "B",
		Name:  "B",
		Fields: []*data.Field{
			data.NewField("title", nil, []string{"Bug report"}),
			data.NewField("labels", nil, []json.RawMessage{
				json.RawMessage(`["type/bug", "priority/high"]`),
			}),
		},
	}

	db := DB{}

	query := `SELECT title, labels FROM A WHERE json_contains(labels, '"type/bug"')`

	result, err := db.QueryFrames(t.Context(), &testTracer{}, "B", query, data.Frames{input})
	require.NoError(t, err)

	// Use custom compare options that ignore Name and RefID
	opts := append(
		data.FrameTestCompareOptions(),
		cmp.FilterPath(func(p cmp.Path) bool {
			return p.String() == "Name" || p.String() == "RefID"
		}, cmp.Ignore()),
	)

	if diff := cmp.Diff(expected, result, opts...); diff != "" {
		require.FailNowf(t, "Result mismatch (-want +got):\n%s", diff)
	}
}

func TestQueryFrames_Limits(t *testing.T) {
	tests := []struct {
		name        string
		query       string
		opts        []QueryOption
		expectRows  int
		expectError string
	}{
		{
			name:       "respects max output cells",
			query:      `SELECT 1 as x UNION ALL SELECT 2 UNION ALL SELECT 3`,
			opts:       []QueryOption{WithMaxOutputCells(2)},
			expectRows: 2,
		},
		{
			name: "timeout with large cross join",
			query: `
				SELECT a.val + b.val AS sum
				FROM (SELECT 1 AS val UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4 UNION ALL SELECT 5) a
				CROSS JOIN (SELECT 1 AS val UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4 UNION ALL SELECT 5) b
			`,
			opts:        []QueryOption{WithTimeout(1 * time.Nanosecond)},
			expectError: "timed out",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := DB{}
			frame, err := db.QueryFrames(t.Context(), &testTracer{}, "test", tt.query, nil, tt.opts...)

			if tt.expectError != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tt.expectError)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, frame)
			require.Equal(t, tt.expectRows, frame.Rows())
		})
	}
}

// TestQueryFrames_ReleasesCachedResults guards against a leak: a join against a
// subquery caches the subquery's rows in a process-wide map, and the entry
// (holding the query's memory, context and session) is only removed when the
// row iterator is closed.
func TestQueryFrames_ReleasesCachedResults(t *testing.T) {
	a := data.NewFrame("A", data.NewField("id", nil, []string{"x", "y", "z"}))
	a.RefID = "A"
	d := data.NewFrame("D",
		data.NewField("id", nil, []string{"x", "y", "y"}),
		data.NewField("v", nil, []float64{1, 2, 3}),
	)
	d.RefID = "D"

	// Cache IDs are allocated sequentially, so the IDs between these two belong to the query.
	before := plan.NewCachedResults(nil).Id
	db := DB{}
	frame, err := db.QueryFrames(t.Context(), &testTracer{}, "B",
		`SELECT a.id, m.mv FROM A a LEFT JOIN (SELECT id, MAX(v) AS mv FROM D GROUP BY id) m ON m.id = a.id`,
		data.Frames{a, d})
	require.NoError(t, err)
	require.Equal(t, 3, frame.Rows())
	after := plan.NewCachedResults(nil).Id
	require.Greater(t, after-before, uint64(1), "query no longer uses cached results; pick a query that does")

	for id := before + 1; id < after; id++ {
		// AddNewCache refuses an ID that still has an entry.
		added := plan.CachedResultsGlobalCache.AddNewCache(id, nil, func() {})
		(&plan.CachedResults{Id: id}).Dispose()
		require.True(t, added, "cached results %d were not released", id)
	}
}

// TestQueryFrames_FileReadsDisabled verifies the engine-level defense-in-depth:
// even if a file-reading query bypasses the query guard, the go-mysql-server
// context disables LOAD_FILE via WithDisableFileReads.
func TestQueryFrames_FileReadsDisabled(t *testing.T) {
	// Use a permissive guard so the query reaches the engine instead of being
	// rejected by the default AllowQuery parser guard.
	db := DB{queryGuard: func(refID, rawSQL string) (bool, error) { return true, nil }}

	_, err := db.QueryFrames(t.Context(), &testTracer{}, "a",
		`SELECT LOAD_FILE('/etc/hostname') AS v`, nil)

	require.Error(t, err)
	require.Contains(t, err.Error(), "file read operations")
}

type testTracer struct {
	trace.Tracer
}

func (t *testTracer) Start(ctx context.Context, name string, s ...trace.SpanStartOption) (context.Context, trace.Span) {
	return ctx, &testSpan{}
}
func (t *testTracer) Inject(context.Context, http.Header, trace.Span) {

}

type testSpan struct {
	trace.Span
}

func (ts *testSpan) End(opt ...trace.SpanEndOption) {
}

func (ts *testSpan) SetAttributes(attr ...attribute.KeyValue) {
}

func (ts *testSpan) IsRecording() bool {
	return true
}

func (ts *testSpan) AddEvent(name string, options ...trace.EventOption) {
}

func (ts *testSpan) RecordError(err error, options ...trace.EventOption) {
}

func TestQueryFramesRepeatedColumnNames(t *testing.T) {
	db := DB{}

	run := func(t *testing.T, query string, input *data.Frame) *data.Frame {
		t.Helper()
		frame, err := db.QueryFrames(t.Context(), &testTracer{}, "B", query, []*data.Frame{input.SetRefID("A")})
		require.NoError(t, err)
		return frame
	}

	t.Run("SELECT * suffixes the second host column", func(t *testing.T) {
		input := data.NewFrame("",
			data.NewField("host", nil, []string{"a", "b"}),
			data.NewField("host", nil, []string{"c", "d"}),
		)
		want := data.NewFrame("B",
			data.NewField("host", nil, []string{"a", "b"}),
			data.NewField("host_2", nil, []string{"c", "d"}),
		).SetRefID("B")
		if diff := cmp.Diff(want, run(t, "SELECT * FROM A", input), data.FrameTestCompareOptions()...); diff != "" {
			require.FailNowf(t, "Result mismatch (-want +got):%s\n", diff)
		}
	})

	t.Run("both host columns can be selected by name", func(t *testing.T) {
		input := data.NewFrame("",
			data.NewField("host", nil, []string{"a", "b"}),
			data.NewField("host", nil, []string{"c", "d"}),
		)
		want := data.NewFrame("B",
			data.NewField("host_2", nil, []string{"d"}),
			data.NewField("host", nil, []string{"b"}),
		).SetRefID("B")
		got := run(t, "SELECT host_2, host FROM A WHERE host_2 = 'd'", input)
		if diff := cmp.Diff(want, got, data.FrameTestCompareOptions()...); diff != "" {
			require.FailNowf(t, "Result mismatch (-want +got):%s\n", diff)
		}
	})

	t.Run("names that differ only by case are repeats", func(t *testing.T) {
		input := data.NewFrame("",
			data.NewField("host", nil, []string{"a"}),
			data.NewField("Host", nil, []string{"b"}),
		)
		want := data.NewFrame("B",
			data.NewField("host", nil, []string{"a"}),
			data.NewField("Host_2", nil, []string{"b"}),
		).SetRefID("B")
		if diff := cmp.Diff(want, run(t, "SELECT host, Host_2 FROM A", input), data.FrameTestCompareOptions()...); diff != "" {
			require.FailNowf(t, "Result mismatch (-want +got):%s\n", diff)
		}
	})

	t.Run("a suffix the frame already uses is skipped", func(t *testing.T) {
		input := data.NewFrame("",
			data.NewField("host", nil, []string{"a"}),
			data.NewField("host", nil, []string{"b"}),
			data.NewField("HOST_2", nil, []string{"c"}),
		)
		want := data.NewFrame("B",
			data.NewField("host", nil, []string{"a"}),
			data.NewField("host_3", nil, []string{"b"}),
			data.NewField("HOST_2", nil, []string{"c"}),
		).SetRefID("B")
		if diff := cmp.Diff(want, run(t, "SELECT * FROM A", input), data.FrameTestCompareOptions()...); diff != "" {
			require.FailNowf(t, "Result mismatch (-want +got):%s\n", diff)
		}
	})
}

func TestSchemaFromFrameUniqueNames(t *testing.T) {
	frame := data.NewFrame("",
		data.NewField("host", nil, []string{}),
		data.NewField("Host", nil, []string{}),
		data.NewField("host_2", nil, []string{}),
		data.NewField("value", nil, []float64{}),
		data.NewField("host", nil, []string{}),
	).SetRefID("A")

	names := make([]string, 0, len(frame.Fields))
	for _, col := range SchemaFromFrame(frame) {
		names = append(names, col.Name)
	}
	require.Equal(t, []string{"host", "Host_3", "host_2", "value", "host_4"}, names)
	require.Equal(t, "Host", frame.Fields[1].Name, "the input frame must not change")
}

func TestQueryFrames_EnumField(t *testing.T) {
	enumConfig := &data.FieldConfig{TypeConfig: &data.FieldTypeConfig{
		Enum: &data.EnumFieldConfig{Text: []string{"Unknown", "Up", "Down"}},
	}}
	one, three := data.EnumItemIndex(1), data.EnumItemIndex(3)

	input := data.NewFrame("A",
		data.NewField("id", nil, []int64{1, 2, 3, 4}),
		data.NewField("state", nil, []data.EnumItemIndex{0, 1, 2, 7}).SetConfig(enumConfig),
		data.NewField("nullableState", nil, []*data.EnumItemIndex{&one, nil, &three, nil}).SetConfig(enumConfig),
		data.NewField("noConfig", nil, []data.EnumItemIndex{0, 1, 2, 3}),
	).SetRefID("A")

	tests := []struct {
		name     string
		query    string
		expected []*data.Field
	}{
		{
			name:  "SELECT returns the enum text",
			query: `SELECT state, nullableState, noConfig FROM A ORDER BY id`,
			expected: []*data.Field{
				data.NewField("state", nil, []string{"Unknown", "Up", "Down", "7"}),
				data.NewField("nullableState", nil, []*string{new("Up"), nil, new("3"), nil}),
				data.NewField("noConfig", nil, []string{"0", "1", "2", "3"}),
			},
		},
		{
			name:  "text filter matches the enum text",
			query: `SELECT id FROM A WHERE state IN ('Up', 'Down') ORDER BY id`,
			expected: []*data.Field{
				data.NewField("id", nil, []int64{2, 3}),
			},
		},
		{
			name:  "GROUP BY groups on the enum text",
			query: `SELECT state, COUNT(*) AS n FROM A GROUP BY state ORDER BY state`,
			expected: []*data.Field{
				data.NewField("state", nil, []string{"7", "Down", "Unknown", "Up"}),
				data.NewField("n", nil, []int64{1, 1, 1, 1}),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := DB{}
			frame, err := db.QueryFrames(t.Context(), &testTracer{}, "B", tt.query, data.Frames{input})
			require.NoError(t, err)
			if diff := cmp.Diff(tt.expected, frame.Fields, data.FrameTestCompareOptions()...); diff != "" {
				require.FailNowf(t, "Result mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestQueryFrames_NullFromNonNullableColumn(t *testing.T) {
	input := data.NewFrame("A",
		data.NewField("line", nil, []string{"a", "b", "c"}),
		data.NewField("labels", nil, []json.RawMessage{
			json.RawMessage(`{"level":"info"}`),
			json.RawMessage(`{}`),
			json.RawMessage(`{"level":"error"}`),
		}),
	).SetRefID("A")

	info, errLevel := "info", "error"

	tests := []struct {
		name     string
		query    string
		expected *data.Field
	}{
		{
			name:     "JSON_UNQUOTE of a missing key after a value",
			query:    `SELECT JSON_UNQUOTE(JSON_EXTRACT(labels, '$.level')) AS level FROM A ORDER BY line`,
			expected: data.NewField("level", nil, []*string{&info, nil, &errLevel}),
		},
		{
			name:     "JSON_UNQUOTE of a missing key in the first row",
			query:    `SELECT JSON_UNQUOTE(JSON_EXTRACT(labels, '$.level')) AS level FROM A WHERE line != 'a' ORDER BY line`,
			expected: data.NewField("level", nil, []*string{nil, &errLevel}),
		},
		{
			// go-mysql-server returns NULL here; MySQL returns 0. This case
			// depends on that quirk, so an engine upgrade may change it.
			name:     "JSON_LENGTH of an empty array",
			query:    `SELECT JSON_LENGTH('[]') AS n`,
			expected: data.NewField("n", nil, []*int64{nil}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := DB{}
			frame, err := db.QueryFrames(t.Context(), &testTracer{}, "B", tt.query, data.Frames{input})
			require.NoError(t, err)
			require.Len(t, frame.Fields, 1)
			if diff := cmp.Diff(tt.expected, frame.Fields[0], data.FrameTestCompareOptions()...); diff != "" {
				require.FailNowf(t, "Result mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSampleRow_EnumField(t *testing.T) {
	enumConfig := &data.FieldConfig{TypeConfig: &data.FieldTypeConfig{
		Enum: &data.EnumFieldConfig{Text: []string{"Unknown", "Up", "Down"}},
	}}
	one := data.EnumItemIndex(1)

	frame := data.NewFrame("A",
		data.NewField("id", nil, []int64{1, 2}),
		data.NewField("state", nil, []data.EnumItemIndex{1, 7}).SetConfig(enumConfig),
		data.NewField("nullableState", nil, []*data.EnumItemIndex{&one, nil}).SetConfig(enumConfig),
	)

	require.Equal(t, []any{int64(1), "Up", new("Up")}, SampleRow(frame, 0))
	require.Equal(t, []any{int64(2), "7", (*data.EnumItemIndex)(nil)}, SampleRow(frame, 1))
}

func TestSampleRow_TimeFieldInUTC(t *testing.T) {
	local := time.Date(2026, 1, 2, 12, 0, 0, 0, time.FixedZone("UTC+2", 2*60*60))
	utc := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)

	frame := data.NewFrame("A",
		data.NewField("time", nil, []time.Time{local, local}),
		data.NewField("nullableTime", nil, []*time.Time{&local, nil}),
	)

	require.Equal(t, []any{utc, &utc}, SampleRow(frame, 0))
	require.Equal(t, []any{utc, (*time.Time)(nil)}, SampleRow(frame, 1))
}
