package dashboard

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/log/logtest"
)

func TestReadDashboardInvalidJSON(t *testing.T) {
	for name, input := range map[string]string{
		"empty":                     "",
		"non-object":                `[]`,
		"null":                      `null`,
		"missing colon":             `{"title" "dashboard"}`,
		"missing comma":             `{"title":"dashboard" "id":1}`,
		"trailing comma":            `{"title":"dashboard",}`,
		"invalid escape":            `{"title":"\x"}`,
		"invalid UTF-8":             "{\"title\":\"\xff\"}",
		"invalid skipped value":     `{"unknown":{"value":invalid}}`,
		"invalid skipped number":    `{"unknown":01}`,
		"invalid typed value":       `{"panels":[{"datasource":{"uid":1}}]}`,
		"invalid spec":              `{"spec":[]}`,
		"unclosed wrapper":          `{"spec":{"title":"dashboard"}`,
		"invalid wrapper suffix":    `{"spec":{},"metadata":invalid}`,
		"invalid ignored duplicate": `{"spec":{},"spec":invalid}`,
		"trailing value":            `{} {}`,
		"trailing garbage":          `{} invalid`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ReadDashboard(strings.NewReader(input), dsLookupForTests())
			require.Error(t, err)
		})
	}
}

func TestReadDashboardTruncatedJSON(t *testing.T) {
	input := `{"spec":{"title":"test","id":42,"tags":["tag"],"time":{"from":"now-1h"},"panels":[{"id":1,"datasource":{"uid":"sqlite-1"},"targets":[{"datasource":null}],"transformations":[{"id":"reduce"}]}],"templating":{"list":[{"name":"ds","current":{"value":["sqlite-1"]}}]}},"metadata":{}}`
	lookup := dsLookupForTests()
	for end := 0; end < len(input); end++ {
		_, err := ReadDashboard(strings.NewReader(input[:end]), lookup)
		require.Error(t, err, "accepted truncated JSON at byte %d", end)
	}
	_, err := ReadDashboard(strings.NewReader(input), lookup)
	require.NoError(t, err)
}

func TestReadDashboardStreaming(t *testing.T) {
	input := `{"id":9223372036854775807,"title":"한글 \u263a \"title\"","panels":[{"id":-9223372036854775808,"title":"first"},{"id":"9007199254740993","title":"second"}]}`
	dash, err := ReadDashboard(iotest.OneByteReader(strings.NewReader(input)), dsLookupForTests())
	require.NoError(t, err)
	assert.Equal(t, int64(9223372036854775807), dash.ID)
	assert.Equal(t, "한글 ☺ \"title\"", dash.Title)
	require.Len(t, dash.Panels, 2)
	assert.Equal(t, int64(-9223372036854775808), dash.Panels[0].ID)
	assert.Equal(t, int64(9007199254740993), dash.Panels[1].ID)
	assert.Equal(t, "first", dash.Panels[0].Title)
	assert.Equal(t, "second", dash.Panels[1].Title)
}

func TestReadDashboardUnicode(t *testing.T) {
	for _, tc := range []struct {
		name    string
		input   string
		title   string
		wantErr bool
	}{
		{"high surrogate", `{"title":"\uD800"}`, "\uFFFD", false},
		{"low surrogate", `{"title":"\uDC00"}`, "\uFFFD", false},
		{"surrogate pair", `{"title":"\uD83D\uDE00"}`, "😀", false},
		{"unpaired then paired", `{"title":"\uD800\uD83D\uDE00"}`, "\uFFFD😀", false},
		{"literal escape", `{"title":"\\uD800"}`, `\uD800`, false},
		{"skipped surrogate", `{"ignored":{"\uD800":"\uDC00"},"title":"ok"}`, "ok", false},
		{"typed surrogate", `{"title":"ok","panels":[{"datasource":{"uid":"\uD800"}}]}`, "ok", false},
		{"raw Unicode", `{"title":"¢한😀�"}`, "¢한😀�", false},
		{"invalid byte", "{\"title\":\"\xff\"}", "", true},
		{"invalid skipped byte", "{\"ignored\":\"\xff\"}", "", true},
		{"raw surrogate", "{\"title\":\"\xed\xa0\x80\"}", "", true},
		{"overlong encoding", "{\"title\":\"\xc0\xaf\"}", "", true},
		{"invalid continuation", "{\"title\":\"\xe2x\xa1\"}", "", true},
		{"truncated rune", "{\"title\":\"\xf0\x9f", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(reader io.Reader) {
				t.Helper()
				dash, err := ReadDashboard(reader, dsLookupForTests())
				if tc.wantErr {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
					assert.Equal(t, tc.title, dash.Title)
				}
			}
			for split := 0; split <= len(tc.input); split++ {
				check(io.MultiReader(strings.NewReader(tc.input[:split]), strings.NewReader(tc.input[split:])))
			}
			check(iotest.OneByteReader(strings.NewReader(tc.input)))
			check(iotest.DataErrReader(strings.NewReader(tc.input)))
		})
	}
}

func TestReadDashboardEmptyNames(t *testing.T) {
	input := `{"":{"ignored":true},"title":"dashboard","panels":[{"":[],"title":"panel","targets":{"":{"datasource":"sqlite-1"}},"transformations":[{"":null,"id":"reduce"}]}],"templating":{"":0,"list":[{"":false,"name":"ds","type":"datasource","query":"sqlite-datasource","current":{"":"ignored","value":"sqlite-2"}}]}}`
	dash, err := ReadDashboard(strings.NewReader(input), dsLookupForTests())
	require.NoError(t, err)
	assert.Equal(t, "dashboard", dash.Title)
	require.Len(t, dash.Panels, 1)
	assert.Equal(t, "panel", dash.Panels[0].Title)
	assert.Equal(t, []DataSourceRef{{UID: "sqlite-1", Type: "sqlite-datasource"}}, dash.Panels[0].Datasource)
	assert.Equal(t, []string{"reduce"}, dash.Panels[0].Transformer)
	assert.Equal(t, []string{"ds"}, dash.TemplateVars)
}

func TestReadDashboardLegacyJSON(t *testing.T) {
	t.Run("datasource field delimiters are significant", func(t *testing.T) {
		for _, field := range []string{"u_id", "u-id", "t_ype", "t-ype"} {
			for _, value := range []string{`42`, `"other"`, `null`} {
				t.Run(field+"="+value, func(t *testing.T) {
					input := fmt.Sprintf(`{"panels":[{"datasource":{"UID":"sqlite-1","TYPE":"sqlite-datasource",%q:%s}}]}`, field, value)
					dash, err := ReadDashboard(strings.NewReader(input), &directLookup{})
					require.NoError(t, err)
					require.Len(t, dash.Panels, 1)
					assert.Equal(t, []DataSourceRef{{UID: "sqlite-1", Type: "sqlite-datasource"}}, dash.Panels[0].Datasource)
				})
			}
		}
	})

	input := `{"title":"old","title":"new","schemaVersion":"42","editable":false,"refresh":false,"tags":[null,1,"tag"],"panels":[{"id":"7","datasource":{"UID":"sqlite-1","TYPE":"sqlite-datasource"}}]}`
	dash, err := ReadDashboard(strings.NewReader(input), dsLookupForTests())
	require.NoError(t, err)
	assert.Equal(t, "new", dash.Title)
	assert.Equal(t, int64(42), dash.SchemaVersion)
	assert.True(t, dash.ReadOnly)
	assert.Empty(t, dash.Refresh)
	assert.Equal(t, []string{"tag"}, dash.Tags)
	require.Len(t, dash.Panels, 1)
	assert.Equal(t, int64(7), dash.Panels[0].ID)
	assert.Equal(t, []DataSourceRef{{UID: "sqlite-1", Type: "sqlite-datasource"}}, dash.Panels[0].Datasource)

	for _, input := range []string{
		`{"editable":true,"refresh":true}`,
		`{"editable":"true","refresh":null}`,
		`{"editable":null,"refresh":null}`,
	} {
		dash, err := ReadDashboard(strings.NewReader(input), dsLookupForTests())
		require.NoError(t, err)
		assert.False(t, dash.ReadOnly)
		assert.Empty(t, dash.Refresh)
	}
}

func TestReadDashboardWrapper(t *testing.T) {
	input := `{"title":"before","spec":{"title":"dashboard"},"title":"after","metadata":{"ignored":[1,2,3]}} `
	dash, err := ReadDashboard(strings.NewReader(input), dsLookupForTests())
	require.NoError(t, err)
	assert.Equal(t, "dashboard", dash.Title)
}

func TestReadDashboardProjectedFields(t *testing.T) {
	input := `{
		"time":{"from":"first","to":"now"},
		"time":{"from":null,"to":42},
		"panels":[{"libraryPanel":{"uid":"library"},"libraryPanel":{"uid":false}}],
		"elements":{"panel":{"kind":"Panel","spec":{
			"vizConfig":{"kind":"timeseries","group":123,"spec":{"ignored":[1,2,3]}},
			"data":{"spec":{
				"transformations":[null,1,{"id":"reduce","id":"merge"},{"id":""},{"id":42}],
				"queries":[
					{"spec":{"query":{"group":"ignored","group":"sqlite-datasource","datasource":{"name":"sqlite-1"}}}},
					{"spec":{"query":{"datasource":{"name":42},"group":"ignored"}}},
					{"spec":{"datasource":{"uid":"sqlite-1"},"datasource":{"uid":"sqlite-2","type":null}}},
					{"spec":{"datasource":{"uid":"discarded"},"datasource":false}}
				]
			}}
		}}}
	}`
	dash, err := ReadDashboard(strings.NewReader(input), &directLookup{})
	require.NoError(t, err)
	assert.Equal(t, "first", dash.TimeFrom)
	assert.Equal(t, "now", dash.TimeTo)
	require.Len(t, dash.Panels, 2)
	assert.Equal(t, "library", dash.Panels[0].LibraryPanel)
	assert.Equal(t, "timeseries", dash.Panels[1].Type)
	assert.Equal(t, []string{"merge", ""}, dash.Panels[1].Transformer)
	assert.ElementsMatch(t, []DataSourceRef{
		{UID: "sqlite-1", Type: "sqlite-datasource"},
		{Type: "ignored"},
		{UID: "sqlite-2"},
	}, dash.Panels[1].Datasource)
}

func TestReadDashboardProjectedDuplicateFields(t *testing.T) {
	const queries = `"queries":[{"spec":{"datasource":{"uid":"old"}}}]`
	for _, data := range []string{
		`{"spec":{"transformations":[{"id":"old"}],` + queries + `},"spec":{}}`,
		`{"spec":{"transformations":[{"id":"old"}],` + queries + `},"spec":null}`,
		`{"spec":{"transformations":[{"id":"old"}],"transformations":[],` + queries + `,"queries":[]}}`,
		`{"spec":{"transformations":[{"id":"old"}],"transformations":false,` + queries + `,"queries":false}}`,
	} {
		input := `{"elements":{"panel":{"kind":"Panel","spec":{"data":` + data + `}}}}`
		dash, err := ReadDashboard(strings.NewReader(input), &directLookup{})
		require.NoError(t, err)
		require.Len(t, dash.Panels, 1)
		assert.Empty(t, dash.Panels[0].Transformer)
		assert.Empty(t, dash.Panels[0].Datasource)
	}
}

func TestReadDashboardConcurrent(t *testing.T) {
	for range 16 {
		t.Run("reader", func(t *testing.T) {
			t.Parallel()
			lookup := dsLookupForTests()
			for range 10 {
				_, err := ReadDashboard(strings.NewReader(`{"spec":`), lookup)
				require.Error(t, err)
				dash, err := ReadDashboard(strings.NewReader(`{"title":"dashboard"}`), lookup)
				require.NoError(t, err)
				assert.Equal(t, "dashboard", dash.Title)
			}
		})
	}
}

type failingDashboardReader struct {
	err error
}

func (r failingDashboardReader) Read([]byte) (int, error) {
	return 0, r.err
}

type finalErrorDashboardReader struct {
	*strings.Reader
	err error
}

func (r finalErrorDashboardReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 && r.Len() == 0 {
		return n, r.err
	}
	return n, err
}

func TestReadDashboardReaderErrors(t *testing.T) {
	want := errors.New("reader failed")
	for _, prefix := range []string{"", `{"title":`, `{"spec":{}}`} {
		reader := io.MultiReader(strings.NewReader(prefix), failingDashboardReader{err: want})
		_, err := ReadDashboard(reader, dsLookupForTests())
		require.ErrorIs(t, err, want)
	}
	for _, input := range []string{`{}`, `{"spec":{}}`, `{"title":"done"} `} {
		for _, split := range []int{0, len(input) - 1} {
			for _, readErr := range []error{want, io.EOF} {
				t.Run(fmt.Sprintf("%s/split=%d/error=%v", input, split, readErr), func(t *testing.T) {
					reader := io.MultiReader(strings.NewReader(input[:split]), finalErrorDashboardReader{
						Reader: strings.NewReader(input[split:]),
						err:    readErr,
					})
					_, err := ReadDashboard(reader, dsLookupForTests())
					if errors.Is(readErr, io.EOF) {
						require.NoError(t, err)
					} else {
						require.ErrorIs(t, err, readErr)
					}
				})
			}
		}
	}
}

func TestReadDashboardDiagnosticPointers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		input   string
		pointer string
		field   string
		wantErr bool
	}{
		{"scalar", `{"spec":{"panels":[{"id":false}]}}`, "/spec/panels/0/id", "", false},
		{"skipped object", `{"spec":{"panels":[{"id":{"nested":[1,2]}}]}}`, "/spec/panels/0/id", "", false},
		{"skipped array", `{"elements":{"a/b~c":{"kind":"Panel","spec":{"title":[1,{}]}}}}`, "/elements/a~1b~0c/spec/title", "", false},
		{"empty key", `{"panels":[{"targets":{"":{"datasource":false}}}]}`, "/panels/0/targets//datasource", "", false},
		{"root", `[]`, "", "", true},
		{"spec depth", `{"spec":{"spec":{"spec":{"title":"ignored"}}}}`, "/spec/spec", "spec", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := logger
			fake := &logtest.Fake{}
			logger = fake
			t.Cleanup(func() { logger = original })

			_, err := ReadDashboardWithLogContext(strings.NewReader(tc.input), dsLookupForTests(), map[string]any{"dashboardUID": "test"})
			if tc.wantErr {
				require.ErrorContains(t, err, `JSON pointer ""`)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, 0, fake.ErrorLogs.Calls)
			require.Equal(t, 1, fake.WarnLogs.Calls)
			context := logContext(fake.WarnLogs)
			assert.Equal(t, tc.pointer, context["jsonPointer"])
			assert.Equal(t, "test", context["dashboardUID"])
			assert.NotContains(t, context, "jsonPath")
			if tc.field != "" {
				assert.Equal(t, tc.field, context["field"])
				assert.Equal(t, "Dashboard JSON nesting exceeds maximum depth", fake.WarnLogs.Message)
			} else {
				assert.Equal(t, "Unexpected element in Dashboard JSON", fake.WarnLogs.Message)
			}
		})
	}
}

func TestReadDashboardInvalidIntegers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		input   string
		pointer string
		got     string
	}{
		{"panel fraction", `{"spec":{"panels":[{"id":0.40908599555333924,"title":"p"}]}}`, "/spec/panels/0/id", "number"},
		{"panel integral float", `{"spec":{"panels":[{"id":2.0,"title":"p"}]}}`, "/spec/panels/0/id", "number"},
		{"panel exponent", `{"spec":{"panels":[{"id":1e3,"title":"p"}]}}`, "/spec/panels/0/id", "number"},
		{"panel overflow", `{"spec":{"panels":[{"id":18446744073709552000,"title":"p"}]}}`, "/spec/panels/0/id", "number"},
		{"panel underflow", `{"spec":{"panels":[{"id":-9223372036854775809,"title":"p"}]}}`, "/spec/panels/0/id", "number"},
		{"panel non-numeric string", `{"spec":{"panels":[{"id":"secret-text","title":"p"}]}}`, "/spec/panels/0/id", "string"},
		{"panel fractional string", `{"spec":{"panels":[{"id":"1.5","title":"p"}]}}`, "/spec/panels/0/id", "string"},
		{"nested panel", `{"spec":{"panels":[{"type":"row","title":"p","panels":[{"id":1.5}]}]}}`, "/spec/panels/0/panels/0/id", "number"},
		{"dashboard id", `{"spec":{"id":1.5,"panels":[{"title":"p"}]}}`, "/spec/id", "number"},
		{"schemaVersion number", `{"spec":{"schemaVersion":41.5,"panels":[{"title":"p"}]}}`, "/spec/schemaVersion", "number"},
		{"schemaVersion string", `{"spec":{"schemaVersion":"secret-text","panels":[{"title":"p"}]}}`, "/spec/schemaVersion", "string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := logger
			fake := &logtest.Fake{}
			logger = fake
			t.Cleanup(func() { logger = original })

			dash, err := ReadDashboardWithLogContext(strings.NewReader(tc.input), dsLookupForTests(), map[string]any{"dashboardUID": "test"})
			require.NoError(t, err)
			assert.Zero(t, dash.ID)
			assert.Zero(t, dash.SchemaVersion)
			require.Len(t, dash.Panels, 1)
			assert.Equal(t, "p", dash.Panels[0].Title, "fields after the invalid value are still read")
			for p := range dash.PanelIterator() {
				assert.Zero(t, p.ID)
			}

			require.Equal(t, 0, fake.ErrorLogs.Calls)
			require.Equal(t, 1, fake.WarnLogs.Calls)
			assert.Equal(t, "Invalid integer in Dashboard JSON", fake.WarnLogs.Message)
			context := logContext(fake.WarnLogs)
			assert.Equal(t, tc.pointer, context["jsonPointer"])
			assert.Equal(t, tc.got, context["got"])
			assert.Equal(t, "integer", context["expected"])
			assert.Equal(t, "test", context["dashboardUID"])
			for _, v := range fake.WarnLogs.Ctx {
				assert.NotContains(t, fmt.Sprint(v), "secret-text", "the value is user content and must not be logged")
			}
		})
	}
}

func TestReadDashboardInvalidIntegerKeepsEarlierDuplicate(t *testing.T) {
	dash, err := ReadDashboard(strings.NewReader(`{"panels":[{"id":7,"id":0.5}]}`), dsLookupForTests())
	require.NoError(t, err)
	require.Len(t, dash.Panels, 1)
	assert.Equal(t, int64(7), dash.Panels[0].ID)
}

func logContext(logs logtest.Logs) map[string]any {
	context := make(map[string]any, len(logs.Ctx)/2)
	for i := 0; i < len(logs.Ctx); i += 2 {
		context[logs.Ctx[i].(string)] = logs.Ctx[i+1]
	}
	return context
}
