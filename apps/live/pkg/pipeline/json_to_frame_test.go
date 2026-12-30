package pipeline

import (
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/require"
)

func TestJSONDocToFrameCompatibility(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		body   string
		fields []*data.Field
	}{
		{"nested values in input order", `{"z":1,"nested":{"text":"hello","array":[true,-2.5,{"value":3e2}]},"a":false}`, []*data.Field{
			data.NewField("z", nil, []*float64{new(1.0)}),
			data.NewField("nested.text", nil, []*string{new("hello")}),
			data.NewField("nested.array[0]", nil, []*bool{new(true)}),
			data.NewField("nested.array[1]", nil, []*float64{new(-2.5)}),
			data.NewField("nested.array[2].value", nil, []*float64{new(300.0)}),
			data.NewField("a", nil, []*bool{new(false)}),
		}},
		{"duplicate names", `{"x":1,"x":2}`, []*data.Field{
			data.NewField("x", nil, []*float64{new(1.0)}),
			data.NewField("x", nil, []*float64{new(2.0)}),
		}},
		{"root array", `[1,["two"]]`, []*data.Field{
			data.NewField("[0]", nil, []*float64{new(1.0)}),
			data.NewField("[1][0]", nil, []*string{new("two")}),
		}},
		{"root scalar", `true`, []*data.Field{data.NewField("", nil, []*bool{new(true)})}},
		{"empty containers and untyped null are skipped", `{"array":[],"object":{},"nil":null,"x":1}`, []*data.Field{data.NewField("x", nil, []*float64{new(1.0)})}},
		{"escaped names and values", `{"a\"b":"line\n\t\"\\","unicode":"\ud83d\ude00","surrogate":"\ud800"}`, []*data.Field{
			data.NewField("a\"b", nil, []*string{new("line\n\t\"\\")}),
			data.NewField("unicode", nil, []*string{new("😀")}),
			data.NewField("surrogate", nil, []*string{new("\ufffd")}),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame, err := jsonDocToFrame("channel", []byte(tc.body), nil, func() time.Time { return now })
			require.NoError(t, err)
			fields := append([]*data.Field{data.NewField("Time", nil, []time.Time{now})}, tc.fields...)
			require.Equal(t, data.NewFrame("channel", fields...), frame)
		})
	}
}

func TestJSONDocToFrameFieldTips(t *testing.T) {
	config := &data.FieldConfig{Unit: "ms"}
	frame, err := jsonDocToFrame("channel", []byte(`{"present":null,"value":1}`), map[string]Field{
		"present": {Type: data.FieldTypeNullableString},
		"missing": {Type: data.FieldTypeNullableFloat64, Config: config},
	}, func() time.Time { return time.Time{} })
	require.NoError(t, err)
	require.Len(t, frame.Fields, 4)
	require.Equal(t, data.NewField("present", nil, []*string{nil}), frame.Fields[1])
	missing := data.NewField("missing", nil, []*float64{nil})
	missing.Config = config
	require.Equal(t, missing, frame.Fields[3])
}

func TestJSONDocToFrameEmptyNames(t *testing.T) {
	frame, err := jsonDocToFrame("channel", []byte(`{"":1,"nested":{"":2},"after":3}`), nil, func() time.Time { return time.Time{} })
	require.NoError(t, err)
	require.Equal(t, data.NewFrame("channel",
		data.NewField("Time", nil, []time.Time{{}}),
		data.NewField("", nil, []*float64{new(1.0)}),
		data.NewField("nested.", nil, []*float64{new(2.0)}),
		data.NewField("after", nil, []*float64{new(3.0)}),
	), frame)
}

func TestJSONDocToFrameInvalidInput(t *testing.T) {
	for _, body := range []string{
		``, `{"x":1`, `{"x":`, `{"x":1,}`, `{"x":1 "y":2}`, `{"x":[1,]}`,
		`{"x":"unterminated}`, `{"x":"\q"}`, `{"x":tru}`, `{"x":01}`, `{"x":1e999}`,
		`{"x":1} {}`, `{"x":1} trailing`, `{"x":1}]`, `{"x":[1}}`,
	} {
		t.Run(body, func(t *testing.T) {
			frame, err := jsonDocToFrame("channel", []byte(body), nil, func() time.Time { return time.Time{} })
			require.Error(t, err)
			require.Nil(t, frame)
		})
	}
}

func TestJSONDocToFrameNoFields(t *testing.T) {
	for _, body := range []string{`{}`, `[]`, `null`, `{"x":null}`} {
		t.Run(body, func(t *testing.T) {
			frame, err := jsonDocToFrame("channel", []byte(body), nil, func() time.Time { return time.Time{} })
			require.ErrorContains(t, err, "no fields found")
			require.Nil(t, frame)
		})
	}
}
