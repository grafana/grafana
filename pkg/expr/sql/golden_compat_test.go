//go:build !arm

package sql

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// TestGoldenCompat runs a corpus of SQL expressions through QueryFrames and
// compares a deterministic serialisation of each result against
// testdata/gms_golden.txt. It exists to detect user-visible behaviour changes
// when the underlying go-mysql-server version changes.
// Regenerate with GOLDEN_UPDATE=1. testdata/gms_golden_fork.txt is the same
// corpus run on Grafana's fork of the engine (v0.20.2-grafana-4), kept so the
// behaviour changes from moving to upstream can be reviewed with diff.
func TestGoldenCompat(t *testing.T) {
	// Date functions without an explicit zone depend on time.Local.
	origLocal := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = origLocal })

	frames := goldenFrames()
	db := DB{}

	got := make(map[string]string, len(goldenCorpus))
	ids := make([]string, 0, len(goldenCorpus))
	for i, q := range goldenCorpus {
		id := fmt.Sprintf("Q%03d", i+1)
		ids = append(ids, id)
		got[id] = runGoldenQuery(t, &db, q, frames)
	}

	path := filepath.Join("testdata", "gms_golden.txt")
	if os.Getenv("GOLDEN_UPDATE") == "1" {
		var sb strings.Builder
		for _, id := range ids {
			sb.WriteString(got[id])
		}
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %d golden entries to %s", len(ids), path)
		return
	}

	want, err := readGolden(path)
	if err != nil {
		t.Fatalf("reading golden file: %v (run with GOLDEN_UPDATE=1 to create it)", err)
	}

	diffs := 0
	for _, id := range ids {
		w, ok := want[id]
		if !ok {
			t.Errorf("%s: missing from golden file\nNEW:\n%s", id, got[id])
			diffs++
			continue
		}
		if w != got[id] {
			diffs++
			t.Errorf("%s differs\n--- OLD\n%s+++ NEW\n%s", id, w, got[id])
		}
	}
	t.Logf("golden compat: %d queries, %d differ", len(ids), diffs)
}

func runGoldenQuery(t *testing.T, db *DB, q string, frames []*data.Frame) (out string) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "### %s\n", strings.Join(strings.Fields(q), " "))
	defer func() {
		if r := recover(); r != nil {
			sb.WriteString(fmt.Sprintf("PANIC: %v\n", r))
			out = sb.String()
		}
	}()
	f, err := db.QueryFrames(t.Context(), &testTracer{}, "out", q, frames)
	if err != nil {
		fmt.Fprintf(&sb, "ERROR: %s\n", oneLine(err.Error()))
		return sb.String()
	}
	sb.WriteString(serialiseFrame(f))
	return sb.String()
}

func serialiseFrame(f *data.Frame) string {
	var sb strings.Builder
	cols := make([]string, len(f.Fields))
	for i, fld := range f.Fields {
		cols[i] = fmt.Sprintf("%s:%s", fld.Name, fld.Type().ItemTypeString())
		if fld.Type().Nullable() {
			cols[i] += "?"
		}
	}
	fmt.Fprintf(&sb, "COLS: %s\n", strings.Join(cols, " | "))
	rows := 0
	if len(f.Fields) > 0 {
		rows = f.Fields[0].Len()
	}
	for r := 0; r < rows; r++ {
		vals := make([]string, len(f.Fields))
		for c, fld := range f.Fields {
			vals[c] = serialiseValue(fld.At(r))
		}
		fmt.Fprintf(&sb, "ROW: %s\n", strings.Join(vals, " | "))
	}
	if f.Meta != nil {
		for _, n := range f.Meta.Notices {
			fmt.Fprintf(&sb, "NOTICE: %s\n", oneLine(n.Text))
		}
	}
	return sb.String()
}

func serialiseValue(v any) string {
	if v == nil {
		return "<nil>"
	}
	rv := reflect.ValueOf(v)
	typ := rv.Type().String()
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return "NULL(" + typ + ")"
		}
		v = rv.Elem().Interface()
	}
	switch x := v.(type) {
	case time.Time:
		return fmt.Sprintf("%s(%s)", x.UTC().Format(time.RFC3339Nano), typ)
	case json.RawMessage:
		return fmt.Sprintf("%s(%s)", string(x), typ)
	case string:
		return fmt.Sprintf("%q(%s)", x, typ)
	}
	return fmt.Sprintf("%v(%s)", v, typ)
}

func oneLine(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", `\r`), "\n", `\n`)
}

func readGolden(path string) (map[string]string, error) {
	fh, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = fh.Close() }()
	res := map[string]string{}
	var cur strings.Builder
	n := 0
	flush := func() {
		if n > 0 {
			res[fmt.Sprintf("Q%03d", n)] = cur.String()
		}
		cur.Reset()
	}
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "### ") {
			flush()
			n++
		}
		cur.WriteString(line)
		cur.WriteString("\n")
	}
	flush()
	return res, sc.Err()
}

func goldenFrames() []*data.Frame {
	base := time.Date(2025, 3, 30, 23, 58, 30, 0, time.UTC)
	ts := make([]time.Time, 6)
	for i := range ts {
		ts[i] = base.Add(time.Duration(i) * 45 * time.Second)
	}
	f := func(v float64) *float64 { return &v }
	s := func(v string) *string { return &v }
	i64 := func(v int64) *int64 { return &v }

	// Time series (wide-ish, with labels as columns as produced by long frames).
	A := data.NewFrame("A",
		data.NewField("time", nil, ts),
		data.NewField("value", nil, []float64{1.5, 2.25, -0.5, 10, 3.333333333, 7}),
		data.NewField("value_n", nil, []*float64{f(1), nil, f(3.5), nil, f(-2), f(0)}),
		data.NewField("count", nil, []int64{10, 20, 0, 7, 3, 1}),
		data.NewField("count_n", nil, []*int64{i64(5), nil, i64(0), i64(-3), nil, i64(9)}),
		data.NewField("small", nil, []int32{1, 2, 3, 4, 5, 6}),
		data.NewField("host", nil, []string{"web-1", "web-2", "web-1", "db-1", "web-2", "db-1"}),
		data.NewField("region", nil, []*string{s("eu"), s("us"), nil, s("eu"), s("ap"), nil}),
		data.NewField("up", nil, []bool{true, true, false, true, false, true}),
	).SetRefID("A")

	// Table frame with money-like values, unicode, JSON strings and nulls.
	B := data.NewFrame("B",
		data.NewField("name", nil, []string{"café", "日本語", "Ünïcödé", "emoji 🚀", "plain", ""}),
		data.NewField("price", nil, []float64{19.99, 0.1, 2.675, -3.5, 1e10, 0}),
		data.NewField("price32", nil, []float32{19.99, 0.1, 2.675, -3.5, 1e10, 0}),
		data.NewField("qty", nil, []int64{3, 7, 0, -2, 1, 9223372036854775807}),
		data.NewField("uqty", nil, []uint64{3, 7, 0, 2, 1, 18446744073709551615}),
		data.NewField("discount", nil, []*float64{f(0.15), nil, f(0), f(1), nil, f(0.333)}),
		data.NewField("attrs", nil, []string{
			`{"a":1,"b":{"c":"x"},"arr":[1,2,3]}`,
			`{"a":2.5,"b":{"c":"日本"},"arr":[]}`,
			`{"a":null}`,
			`{"a":"str","flag":true}`,
			`[1,2,3]`,
			`not json`,
		}),
		data.NewField("host", nil, []string{"web-1", "web-2", "db-1", "web-1", "nope", "web-2"}),
		data.NewField("dt", nil, []string{"2025-03-30 01:30:00", "31/12/2024", "2024-02-29", "garbage", "1970-01-01 00:00:00", "2038-01-19 03:14:08"}),
	).SetRefID("B")

	// Lookup table for joins.
	C := data.NewFrame("C",
		data.NewField("host", nil, []string{"web-1", "web-2", "db-1", "db-1"}),
		data.NewField("dc", nil, []string{"fra", "iad", "fra", "ams"}),
		data.NewField("weight", nil, []*float64{f(1), f(2), nil, f(0.5)}),
	).SetRefID("C")

	return []*data.Frame{A, B, C}
}

var goldenCorpus = []string{
	// --- literals, arithmetic, division ---
	`SELECT 1 + 1 AS x`,
	`SELECT 7 / 2 AS x`,
	`SELECT 7 DIV 2 AS x`,
	`SELECT 7 % 3 AS x, MOD(-7, 3) AS y`,
	`SELECT 1 / 3 AS x`,
	`SELECT 10 / 4 * 4 AS x`,
	`SELECT 1.0 / 3 AS x`,
	`SELECT 0.1 + 0.2 AS x`,
	`SELECT 1e0 / 3 AS x`,
	`SELECT 2.675 * 100 AS x`,
	`SELECT 9223372036854775807 + 0 AS x`,
	`SELECT 18446744073709551615 AS x`,
	`SELECT -5 DIV 2 AS x`,
	`SELECT value / count AS r FROM A ORDER BY time`,
	`SELECT count / small AS r FROM A ORDER BY time`,
	`SELECT count DIV small AS r FROM A ORDER BY time`,
	`SELECT qty * 2 AS r FROM B ORDER BY name`,
	`SELECT uqty + 1 AS r FROM B ORDER BY name`,
	`SELECT price * qty AS r FROM B ORDER BY name`,
	`SELECT POW(2, 10) AS p, SQRT(2) AS s, EXP(1) AS e, LN(10) AS l, LOG10(1000) AS l10, LOG2(8) AS l2`,
	`SELECT ABS(-3) AS a, SIGN(-2.5) AS s, PI() AS pi`,
	`SELECT CONV('ff', 16, 10) AS c, DEGREES(PI()) AS d, RADIANS(180) AS r`,
	// --- division by zero ---
	`SELECT 1 / 0 AS x`,
	`SELECT 1 DIV 0 AS x`,
	`SELECT 5 % 0 AS x`,
	`SELECT value / 0 AS x FROM A ORDER BY time LIMIT 2`,
	`SELECT count / (count - count) AS x FROM A ORDER BY time LIMIT 2`,
	// --- rounding ---
	`SELECT ROUND(2.5) AS a, ROUND(3.5) AS b, ROUND(-2.5) AS c`,
	`SELECT ROUND(2.675, 2) AS a, ROUND(1.005, 2) AS b`,
	`SELECT ROUND(price, 1) AS r FROM B ORDER BY name`,
	`SELECT ROUND(price32, 2) AS r FROM B ORDER BY name`,
	`SELECT ROUND(value) AS r, ROUND(value, 2) AS r2 FROM A ORDER BY time`,
	`SELECT ROUND(1234.5678, -2) AS r`,
	`SELECT TRUNCATE(2.675, 2) AS a, TRUNCATE(-1.999, 0) AS b, TRUNCATE(1234.5, -2) AS c`,
	`SELECT FLOOR(-1.5) AS a, CEIL(-1.5) AS b, CEILING(1.2) AS c, FLOOR(value) AS d FROM A ORDER BY time LIMIT 3`,
	`SELECT FLOOR(count / 3) AS f FROM A ORDER BY time`,
	// --- aggregates ---
	`SELECT SUM(count) AS s, AVG(count) AS a, COUNT(*) AS c, MIN(count) AS mn, MAX(count) AS mx FROM A`,
	`SELECT SUM(value) AS s, AVG(value) AS a FROM A`,
	`SELECT SUM(value_n) AS s, AVG(value_n) AS a, COUNT(value_n) AS c FROM A`,
	`SELECT SUM(count_n) AS s, AVG(count_n) AS a, COUNT(count_n) AS c FROM A`,
	`SELECT SUM(small) AS s, AVG(small) AS a FROM A`,
	`SELECT SUM(up) AS s, AVG(up) AS a FROM A`,
	`SELECT SUM(qty) AS s FROM B`,
	`SELECT SUM(uqty) AS s FROM B`,
	`SELECT AVG(price) AS a, STDDEV(price) AS sd, VARIANCE(price) AS v FROM B`,
	`SELECT STD(value) AS a, STDDEV_POP(value) AS b, VAR_POP(value) AS c, VAR_SAMP(value) AS d FROM A`,
	`SELECT SUM(value) AS s FROM A WHERE 1 = 0`,
	`SELECT COUNT(*) AS c FROM A WHERE 1 = 0`,
	`SELECT COUNT(DISTINCT host) AS c FROM A`,
	`SELECT GROUP_CONCAT(host ORDER BY host SEPARATOR ',') AS g FROM A`,
	`SELECT GROUP_CONCAT(DISTINCT region) AS g FROM A`,
	`SELECT SUM(1.5) AS s, AVG(2) AS a`,
	// --- cast/convert ---
	`SELECT CAST('42' AS SIGNED) AS a, CAST('42.7' AS SIGNED) AS b, CAST('abc' AS SIGNED) AS c`,
	`SELECT CAST(42.7 AS SIGNED) AS a, CAST(-1 AS UNSIGNED) AS b`,
	`SELECT CAST('3.14159' AS DECIMAL(10,2)) AS a, CAST(2.675 AS DECIMAL(10,2)) AS b`,
	`SELECT CAST(value AS DECIMAL(10,1)) AS d FROM A ORDER BY time`,
	`SELECT CAST(value AS SIGNED) AS i FROM A ORDER BY time`,
	`SELECT CAST(count AS CHAR) AS s FROM A ORDER BY time LIMIT 2`,
	`SELECT CAST(price AS CHAR) AS s FROM B ORDER BY name`,
	`SELECT CAST(price32 AS CHAR) AS s FROM B ORDER BY name`,
	`SELECT CAST('2025-01-02 03:04:05' AS DATETIME) AS d, CAST('2025-01-02' AS DATE) AS d2`,
	`SELECT CAST(time AS DATE) AS d FROM A ORDER BY time`,
	`SELECT CAST(1.5 AS DOUBLE) AS d, CAST('1e3' AS DOUBLE) AS e, CAST('1.5' AS FLOAT) AS f`,
	`SELECT CONVERT('123', SIGNED) AS a, CONVERT(3.9, SIGNED) AS b`,
	`SELECT CONVERT('abc' USING utf8mb4) AS a`,
	`SELECT CAST(time AS SIGNED) AS t FROM A ORDER BY time LIMIT 1`,
	`SELECT CAST(up AS CHAR) AS u FROM A ORDER BY time LIMIT 2`,
	// --- strings ---
	`SELECT CONCAT(host, '-', region) AS c FROM A ORDER BY time`,
	`SELECT CONCAT(host, count) AS c, CONCAT(value, '') AS v FROM A ORDER BY time`,
	`SELECT CONCAT('a', NULL) AS c`,
	`SELECT SUBSTRING(name, 2, 3) AS s, LENGTH(name) AS l, CHAR_LENGTH(name) AS cl FROM B ORDER BY name`,
	`SELECT SUBSTRING('hello', -3) AS a, SUBSTRING('hello' FROM 2) AS b, MID('hello', 2, 2) AS c`,
	`SELECT SUBSTRING_INDEX('a.b.c', '.', 2) AS a, SUBSTRING_INDEX('a.b.c', '.', -1) AS b`,
	`SELECT LPAD(host, 8, '*') AS p FROM A LIMIT 1`,
	`SELECT UPPER(name) AS u, LOWER(name) AS l FROM B ORDER BY name`,
	`SELECT UCASE('abc') AS u, LCASE('ÀÉ') AS l`,
	`SELECT REPLACE(host, 'web', 'www') AS r FROM A ORDER BY time`,
	`SELECT LOCATE('-', host) AS a, INSTR(host, 'b') AS b, POSITION('1' IN host) AS c FROM A ORDER BY time LIMIT 3`,
	`SELECT LOCATE('語', name) AS l FROM B ORDER BY name`,
	`SELECT LEFT(name, 2) AS l, RIGHT(name, 2) AS r, REVERSE(name) AS rv FROM B ORDER BY name`,
	`SELECT LTRIM('  x ') AS a, RTRIM(' x  ') AS b, TRIM('  x  ') AS c, TRIM(BOTH 'x' FROM 'xxaxx') AS d`,
	`SELECT REPEAT('ab', 3) AS r, ASCII('A') AS a, ORD('é') AS o, CHAR(72, 105) AS c`,
	`SELECT ELT(2, 'a', 'b', 'c') AS e, QUOTE('it''s') AS q, FROM_BASE64('aGVsbG8=') AS b`,
	`SELECT FORMAT(1234567.891, 2) AS f, FORMAT(0.5, 0) AS g`,
	`SELECT name FROM B WHERE name LIKE '%é%' ORDER BY name`,
	`SELECT name FROM B WHERE name = 'CAFÉ'`,
	`SELECT name FROM B ORDER BY name COLLATE utf8mb4_bin`,
	`SELECT 'abc' < 'abd' AS a, 'a' = 'A' AS b, 'a ' = 'a' AS c`,
	`SELECT LEAST(3, 1, 2) AS l, LEAST('b', 'a') AS s`,
	// --- regex ---
	`SELECT host FROM A WHERE host REGEXP '^web-[0-9]$' ORDER BY time`,
	`SELECT REGEXP_LIKE(host, 'WEB') AS ci, REGEXP_LIKE(host, 'WEB', 'c') AS cs FROM A ORDER BY time LIMIT 2`,
	`SELECT REGEXP_REPLACE(host, '[0-9]+', 'N') AS r FROM A ORDER BY time`,
	`SELECT REGEXP_REPLACE('a1b22c333', '[0-9]+', '#', 1, 2) AS r`,
	`SELECT REGEXP_SUBSTR(host, '[a-z]+') AS s FROM A ORDER BY time LIMIT 2`,
	`SELECT REGEXP_SUBSTR('abc123def456', '[0-9]+', 1, 2) AS s`,
	`SELECT REGEXP_INSTR('abc123', '[0-9]') AS i`,
	`SELECT REGEXP_LIKE(name, '^\\p{L}+$') AS l FROM B ORDER BY name`,
	`SELECT REGEXP_LIKE('abc', '(?i)ABC') AS l`,
	`SELECT REGEXP_LIKE('abc', '[') AS l`,
	`SELECT REGEXP_REPLACE('foo bar', '(\\w+) (\\w+)', '$2 $1') AS r`,
	`SELECT REGEXP_LIKE('aaa', 'a{2,}') AS l, REGEXP_LIKE('x', '\\bx\\b') AS b`,
	`SELECT host NOT REGEXP 'db' AS r FROM A ORDER BY time LIMIT 4`,
	// --- date / time ---
	`SELECT time FROM A ORDER BY time`,
	`SELECT DATE_FORMAT(time, '%Y-%m-%d %H:%i:%s') AS f FROM A ORDER BY time`,
	`SELECT DATE_FORMAT(time, '%a %b %e %W %M %j %U %u %p %f') AS f FROM A ORDER BY time LIMIT 1`,
	`SELECT STR_TO_DATE('2025-01-02 03:04:05', '%Y-%m-%d %H:%i:%s') AS d`,
	`SELECT STR_TO_DATE(dt, '%Y-%m-%d %H:%i:%s') AS d FROM B ORDER BY name`,
	`SELECT STR_TO_DATE(dt, '%d/%m/%Y') AS d FROM B ORDER BY name`,
	`SELECT STR_TO_DATE('2025-02-30', '%Y-%m-%d') AS d`,
	`SELECT UNIX_TIMESTAMP(time) AS u FROM A ORDER BY time`,
	`SELECT UNIX_TIMESTAMP('2025-01-01 00:00:00') AS u, UNIX_TIMESTAMP('2025-01-01 00:00:00.123') AS u2`,
	`SELECT FROM_UNIXTIME(1735689600) AS f, FROM_UNIXTIME(1735689600.5) AS g, FROM_UNIXTIME(1735689600, '%Y %H') AS h`,
	`SELECT FROM_UNIXTIME(UNIX_TIMESTAMP(time) - MOD(UNIX_TIMESTAMP(time), 60)) AS bucket, COUNT(*) AS c FROM A GROUP BY bucket ORDER BY bucket`,
	`SELECT FROM_UNIXTIME(FLOOR(UNIX_TIMESTAMP(time) / 120) * 120) AS bucket, AVG(value) AS v FROM A GROUP BY bucket ORDER BY bucket`,
	`SELECT DATE_FORMAT(time, '%Y-%m-%d %H:%i:00') AS m, SUM(count) AS s FROM A GROUP BY m ORDER BY m`,
	`SELECT DATE_ADD(time, INTERVAL 1 DAY) AS d, DATE_SUB(time, INTERVAL 90 MINUTE) AS s FROM A ORDER BY time LIMIT 2`,
	`SELECT DATE_ADD('2025-01-31', INTERVAL 1 MONTH) AS d, ADDDATE('2024-02-29', INTERVAL 1 YEAR) AS e, SUBDATE('2025-03-01', 1) AS f`,
	`SELECT time + INTERVAL 30 SECOND AS t FROM A ORDER BY time LIMIT 1`,
	`SELECT TIMESTAMPDIFF(SECOND, MIN(time), MAX(time)) AS s, TIMESTAMPDIFF(MINUTE, MIN(time), MAX(time)) AS m FROM A`,
	`SELECT TIMESTAMPDIFF(MONTH, '2025-01-31', '2025-02-28') AS m, TIMESTAMPDIFF(DAY, '2025-01-01', '2024-12-01') AS d`,
	`SELECT TIMESTAMPADD(HOUR, 2, '2025-01-01 23:00:00') AS t`,
	`SELECT DATEDIFF('2025-03-01', '2025-02-01') AS d, TIMEDIFF('10:00:00', '08:30:15') AS t`,
	`SELECT YEAR(time) AS y, MONTH(time) AS m, DAY(time) AS d, HOUR(time) AS h, MINUTE(time) AS mi, SECOND(time) AS s FROM A ORDER BY time LIMIT 3`,
	`SELECT WEEKDAY(time) AS wd, DAYNAME(time) AS dn, MONTHNAME(time) AS mn, DAYOFWEEK(time) AS dw, DAYOFYEAR(time) AS dy, QUARTER(time) AS q FROM A ORDER BY time LIMIT 1`,
	`SELECT WEEK('2025-12-31') AS w, WEEK('2025-12-31', 3) AS w3, YEARWEEK('2025-12-31') AS yw, WEEKOFYEAR('2025-12-31') AS woy`,
	`SELECT LAST_DAY('2024-02-10') AS l, TO_DAYS('2025-01-01') AS t, FROM_DAYS(739617) AS f`,
	`SELECT EXTRACT(YEAR_MONTH FROM time) AS ym, EXTRACT(EPOCH FROM time) AS e FROM A LIMIT 1`,
	`SELECT EXTRACT(HOUR FROM time) AS h FROM A ORDER BY time LIMIT 1`,
	`SELECT TIME_TO_SEC('01:00:01') AS a, SEC_TO_TIME(3661) AS b, TIME_FORMAT('13:05:00', '%h:%i %p') AS c, TIME('2025-01-01 12:34:56.789') AS d`,
	`SELECT MICROSECOND('2025-01-01 00:00:00.123456') AS m`,
	`SELECT GET_FORMAT(DATE, 'ISO') AS g`,
	`SELECT time FROM A WHERE time >= '2025-03-31 00:00:00' ORDER BY time`,
	`SELECT time FROM A WHERE time BETWEEN '2025-03-30 23:59:00' AND '2025-03-31 00:01:00' ORDER BY time`,
	`SELECT MAX(time) AS mx, MIN(time) AS mn FROM A`,
	`SELECT DATE_FORMAT('2025-13-45', '%Y') AS bad`,
	`SELECT '2025-01-02' + INTERVAL 1 DAY AS d`,
	// --- JSON ---
	`SELECT JSON_EXTRACT(attrs, '$.a') AS a FROM B ORDER BY name`,
	`SELECT JSON_EXTRACT(attrs, '$.b.c') AS c FROM B WHERE JSON_VALID(attrs) ORDER BY name`,
	`SELECT attrs->>'$.b.c' AS c FROM B WHERE JSON_VALID(attrs) ORDER BY name`,
	`SELECT attrs->'$.arr' AS arr FROM B WHERE JSON_VALID(attrs) ORDER BY name`,
	`SELECT JSON_OBJECT('host', host, 'v', value, 'n', value_n) AS o FROM A ORDER BY time LIMIT 3`,
	`SELECT JSON_ARRAY(1, 'a', NULL, 2.5, TRUE) AS a`,
	`SELECT JSON_LENGTH(attrs) AS l, JSON_TYPE(attrs) AS t, JSON_DEPTH(attrs) AS d FROM B WHERE JSON_VALID(attrs) ORDER BY name`,
	`SELECT JSON_KEYS(attrs) AS k FROM B WHERE JSON_VALID(attrs) ORDER BY name`,
	`SELECT JSON_UNQUOTE(JSON_EXTRACT(attrs, '$.a')) AS a FROM B WHERE JSON_VALID(attrs) ORDER BY name`,
	`SELECT JSON_VALUE(attrs, '$.a') AS a FROM B WHERE JSON_VALID(attrs) ORDER BY name`,
	`SELECT JSON_EXTRACT(attrs, '$.a') + 1 AS a FROM B WHERE JSON_VALID(attrs) ORDER BY name`,
	`SELECT JSON_EXTRACT('not json', '$.a') AS bad`,
	`SELECT JSON_SET('{"a":1}', '$.b', 2) AS s, JSON_REMOVE('{"a":1,"b":2}', '$.a') AS r, JSON_MERGE_PATCH('{"a":1}', '{"a":null,"c":3}') AS m`,
	`SELECT JSON_CONTAINS('[1,2,3]', '2') AS c, JSON_CONTAINS_PATH('{"a":1}', 'one', '$.a', '$.z') AS p, JSON_SEARCH('{"a":"x"}', 'one', 'x') AS s`,
	`SELECT JSON_ARRAYAGG(host) AS a, JSON_OBJECTAGG(host, count) AS o FROM A WHERE region = 'eu'`,
	`SELECT JSON_PRETTY('{"a":[1,2]}') AS p, JSON_QUOTE('a"b') AS q, JSON_OVERLAPS('[1,2]', '[2,3]') AS o`,
	`SELECT JSON_ARRAY_APPEND('[1]', '$', 2) AS a, JSON_ARRAY_INSERT('[1,3]', '$[1]', 2) AS b, JSON_INSERT('{}', '$.x', 'y') AS c, JSON_REPLACE('{"x":1}', '$.x', 2) AS d`,
	`SELECT * FROM JSON_TABLE('[{"x":1},{"x":2}]', '$[*]' COLUMNS (x INT PATH '$.x')) AS jt`,
	// --- window functions ---
	`SELECT time, ROW_NUMBER() OVER (ORDER BY time) AS rn FROM A ORDER BY time`,
	`SELECT host, value, ROW_NUMBER() OVER (PARTITION BY host ORDER BY time) AS rn FROM A ORDER BY host, time`,
	`SELECT time, LAG(value) OVER (ORDER BY time) AS prev, LEAD(value, 1, 0) OVER (ORDER BY time) AS nxt FROM A ORDER BY time`,
	`SELECT time, value - LAG(value) OVER (ORDER BY time) AS delta FROM A ORDER BY time`,
	`SELECT time, AVG(value) OVER (ORDER BY time ROWS BETWEEN 2 PRECEDING AND CURRENT ROW) AS ma FROM A ORDER BY time`,
	`SELECT time, SUM(count) OVER (ORDER BY time) AS running FROM A ORDER BY time`,
	`SELECT host, RANK() OVER (ORDER BY host) AS r, DENSE_RANK() OVER (ORDER BY host) AS dr, PERCENT_RANK() OVER (ORDER BY host) AS pr FROM A ORDER BY host, time`,
	`SELECT time, FIRST_VALUE(value) OVER w AS fv, LAST_VALUE(value) OVER w AS lv, NTILE(2) OVER w AS nt FROM A WINDOW w AS (ORDER BY time) ORDER BY time`,
	`SELECT time, COUNT(*) OVER (PARTITION BY host) AS c FROM A ORDER BY time`,
	// --- group by / having / order by ---
	`SELECT host, COUNT(*) AS c, SUM(value) AS s FROM A GROUP BY host ORDER BY host`,
	`SELECT host, AVG(count) AS a FROM A GROUP BY host HAVING AVG(count) > 4 ORDER BY a DESC`,
	`SELECT region, COUNT(*) AS c FROM A GROUP BY region ORDER BY region`,
	`SELECT region, COUNT(*) AS c FROM A GROUP BY region ORDER BY region DESC`,
	`SELECT value_n FROM A ORDER BY value_n`,
	`SELECT host, value FROM A ORDER BY 2 DESC LIMIT 3`,
	`SELECT host, value FROM A GROUP BY host`,
	`SELECT DISTINCT host FROM A ORDER BY host`,
	`SELECT host, MAX(value) AS m FROM A GROUP BY 1 ORDER BY 1 LIMIT 2 OFFSET 1`,
	// --- CTEs / UNION / subqueries ---
	`WITH x AS (SELECT host, SUM(count) AS s FROM A GROUP BY host) SELECT * FROM x ORDER BY s DESC`,
	`WITH RECURSIVE n AS (SELECT 1 AS i UNION ALL SELECT i + 1 FROM n WHERE i < 5) SELECT * FROM n`,
	`SELECT 1 AS a UNION ALL SELECT 2.5 UNION ALL SELECT 'x'`,
	`SELECT count AS v FROM A UNION ALL SELECT qty FROM B UNION ALL SELECT value FROM A ORDER BY v LIMIT 5`,
	`SELECT host FROM A UNION SELECT host FROM C ORDER BY host`,
	`SELECT NULL AS a UNION ALL SELECT 1`,
	`SELECT * FROM (SELECT host, value FROM A WHERE up) AS t ORDER BY value`,
	`SELECT host FROM C WHERE host IN (SELECT host FROM A WHERE count > 5) ORDER BY host, dc`,
	`SELECT (SELECT MAX(count) FROM A) AS m`,
	`SELECT host, (SELECT COUNT(*) FROM C WHERE C.host = A.host) AS n FROM A ORDER BY time`,
	// --- joins ---
	`SELECT A.time, A.host, C.dc FROM A JOIN C ON A.host = C.host ORDER BY A.time, C.dc`,
	`SELECT B.name, C.dc FROM B LEFT JOIN C ON B.host = C.host ORDER BY B.name, C.dc`,
	`SELECT C.host, C.dc, SUM(A.value * C.weight) AS w FROM A INNER JOIN C ON A.host = C.host GROUP BY C.host, C.dc ORDER BY C.host, C.dc`,
	`SELECT a1.time, a2.time AS t2 FROM A a1 JOIN A a2 ON a2.time > a1.time AND a2.host = a1.host ORDER BY a1.time, a2.time`,
	`SELECT COUNT(*) AS c FROM A, C`,
	`SELECT host FROM A JOIN C USING (host) ORDER BY host, dc`,
	`SELECT A.host, C.dc FROM A RIGHT JOIN C ON A.host = C.host AND A.count > 100 ORDER BY C.host, C.dc`,
	// --- CASE / COALESCE / NULL ---
	`SELECT CASE WHEN value > 5 THEN 'high' WHEN value > 1 THEN 'mid' ELSE 'low' END AS b FROM A ORDER BY time`,
	`SELECT CASE WHEN up THEN 1 ELSE 0.5 END AS c FROM A ORDER BY time`,
	`SELECT CASE host WHEN 'web-1' THEN count ELSE NULL END AS c FROM A ORDER BY time`,
	`SELECT COALESCE(value_n, 0) AS c, IFNULL(count_n, -1) AS i, NULLIF(count, 0) AS n FROM A ORDER BY time`,
	`SELECT COALESCE(region, 'unknown') AS r FROM A ORDER BY time`,
	`SELECT IF(value_n IS NULL, 'missing', 'present') AS p FROM A ORDER BY time`,
	`SELECT value_n + 1 AS x, value_n = NULL AS eq, value_n <=> NULL AS ns FROM A ORDER BY time`,
	`SELECT NULL + 1 AS a, NULL = NULL AS b, NULL IS NULL AS c`,
	`SELECT COUNT(*) AS c FROM A WHERE region IS NULL`,
	`SELECT COUNT(*) AS c FROM A WHERE region != 'eu'`,
	`SELECT up, NOT up AS n, up AND TRUE AS a FROM A ORDER BY time LIMIT 2`,
	`SELECT TRUE AS t, FALSE AS f, 1 = 1 AS e`,
	`SELECT value_n FROM A WHERE value_n > 0 OR value_n IS NULL ORDER BY time`,
	// --- comparisons / implicit conversions ---
	`SELECT '10' > 9 AS a, '10' > '9' AS b, '1e2' = 100 AS c, 'abc' = 0 AS d`,
	`SELECT host FROM A WHERE count = '10'`,
	`SELECT count FROM A WHERE count BETWEEN 3 AND 10 ORDER BY count`,
	`SELECT 0.1 + 0.2 = 0.3 AS a, 1e0 * 0.1 + 0.2 = 0.3 AS b`,
	`SELECT -0.0 AS z, 1e308 * 10 AS big`,
	// --- errors ---
	`SELECT nope FROM A`,
	`SELECT * FROM missing_table`,
	`SELECT NOT_A_FUNCTION(1)`,
	`SELECT SLEEP(1)`,
	`SELECT @@version`,
	`SELECT host, COUNT(*) FROM A GROUP BY`,
	`SELECT 1 FROM A WHERE value = (SELECT value FROM A)`,
	`SELECT CAST('2025-99-99' AS DATETIME) AS d`,
	`SELECT DATE_ADD('not a date', INTERVAL 1 DAY) AS d`,
	`SELECT 'a' + 1 AS x`,
	`SELECT 18446744073709551615 + 1 AS x`,
	`SELECT 9223372036854775807 * 2 AS x`,
	`SELECT ROW_NUMBER() AS x`,
	`SELECT host FROM A JOIN C ON A.host = C.host`,
	`INSERT INTO A VALUES (1)`,
	`SHOW TABLES`,
	`SELECT CONCAT_WS(',', 'a', 'b') AS c`,
	`SELECT NOW() IS NOT NULL AS n`,
	`SELECT USER()`,
	`SELECT value FROM A LIMIT 0`,
	`SELECT * FROM A WHERE time > NOW() - INTERVAL 100 YEAR LIMIT 1`,
	// --- variants that avoid output types Grafana cannot map (date, datetime(6), time, blob) ---
	`SELECT SUBSTRING('hello', -3) AS a, SUBSTRING('hello', 2) AS b`,
	`SELECT CAST(CAST('2025-01-02' AS DATE) AS CHAR) AS d`,
	`SELECT CAST(CAST(time AS DATE) AS CHAR) AS d FROM A ORDER BY time`,
	`SELECT CAST(STR_TO_DATE(dt, '%d/%m/%Y') AS CHAR) AS d FROM B ORDER BY name`,
	`SELECT CAST(STR_TO_DATE('2025-02-30', '%Y-%m-%d') AS CHAR) AS d`,
	`SELECT CAST(FROM_UNIXTIME(1735689600) AS CHAR) AS f, CAST(FROM_UNIXTIME(1735689600.5) AS CHAR) AS g, FROM_UNIXTIME(1735689600, '%Y %H') AS h`,
	`SELECT CAST(FROM_UNIXTIME(1735689600) AS DATETIME) AS f`,
	`SELECT DATE_FORMAT(FROM_UNIXTIME(FLOOR(UNIX_TIMESTAMP(time) / 120) * 120), '%Y-%m-%d %H:%i:%s') AS bucket, AVG(value) AS v FROM A GROUP BY bucket ORDER BY bucket`,
	`SELECT CAST(FROM_UNIXTIME(UNIX_TIMESTAMP(time) - MOD(UNIX_TIMESTAMP(time), 60)) AS DATETIME) AS bucket, COUNT(*) AS c FROM A GROUP BY bucket ORDER BY bucket`,
	`SELECT CAST(DATE_ADD(time, INTERVAL 1 DAY) AS DATETIME) AS d, CAST(DATE_SUB(time, INTERVAL 90 MINUTE) AS CHAR) AS s FROM A ORDER BY time LIMIT 2`,
	`SELECT DATEDIFF('2025-03-01', '2025-02-01') AS d, CAST(TIMEDIFF('10:00:00', '08:30:15') AS CHAR) AS t`,
	`SELECT CAST(LAST_DAY('2024-02-10') AS CHAR) AS l, TO_DAYS('2025-01-01') AS t, CAST(FROM_DAYS(739617) AS CHAR) AS f`,
	`SELECT EXTRACT(YEAR_MONTH FROM time) AS ym FROM A LIMIT 1`,
	`SELECT TIME_TO_SEC('01:00:01') AS a, TIME_FORMAT('13:05:00', '%h:%i %p') AS c, CAST(TIME('2025-01-01 12:34:56.789') AS CHAR) AS d`,
	`SELECT CAST(SEC_TO_TIME(3661) AS CHAR) AS b`,
	`SELECT REPEAT('ab', 3) AS r, ASCII('A') AS a, ORD('é') AS o`,
	`SELECT CAST(CHAR(72, 105) AS CHAR) AS c, CAST(FROM_BASE64('aGVsbG8=') AS CHAR) AS b`,
	`SELECT ELT(2, 'a', 'b', 'c') AS e, QUOTE('it''s') AS q`,
	`SELECT JSON_EXTRACT(attrs, '$.a') AS a FROM B WHERE JSON_VALID(attrs) ORDER BY name`,
	`SELECT CAST('2025-01-02 03:04:05' AS DATETIME) AS d`,
	`SELECT -0.0 AS z`,
	`SELECT 2.675 * 10 AS x, 1.5 * 2 AS y`,
	`SELECT time, value FROM A WHERE time > '2025-03-31' ORDER BY time`,
	`SELECT UNIX_TIMESTAMP(time) * 1000 AS ms, value FROM A ORDER BY time LIMIT 2`,
	`SELECT host, ROUND(AVG(value), 2) AS a, MAX(time) AS last FROM A GROUP BY host ORDER BY host`,
}
