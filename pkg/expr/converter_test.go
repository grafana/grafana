package expr

import (
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/expr/mathexp"
	"github.com/grafana/grafana/pkg/expr/metrics"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

func TestConvertDataFramesToResults(t *testing.T) {
	s := &Service{
		cfg:      setting.NewCfg(),
		features: featuremgmt.WithFeatures(),
		tracer:   tracing.InitializeTracerForTest(),
		metrics:  metrics.NewSSEMetrics(nil),
	}
	converter := &ResultConverter{Features: s.features, Tracer: s.tracer}

	t.Run("should add name label if no labels and specific data source", func(t *testing.T) {
		supported := []string{datasources.DS_GRAPHITE, datasources.DS_TESTDATA}
		t.Run("when only field name is specified", func(t *testing.T) {
			t.Run("use value field names if one frame - many series", func(t *testing.T) {
				supported := []string{datasources.DS_GRAPHITE, datasources.DS_TESTDATA}

				frames := []*data.Frame{
					data.NewFrame("test",
						data.NewField("time", nil, []time.Time{time.Unix(1, 0)}),
						data.NewField("test-value1", nil, []*float64{new(2.0)}),
						data.NewField("test-value2", nil, []*float64{new(2.0)})),
				}

				for _, dtype := range supported {
					t.Run(dtype, func(t *testing.T) {
						resultType, res, err := converter.Convert(t.Context(), dtype, frames)
						require.NoError(t, err)
						assert.Equal(t, "single frame series", resultType)
						require.Len(t, res.Values, 2)

						var names []string
						for _, value := range res.Values {
							require.IsType(t, mathexp.Series{}, value)
							lbls := value.GetLabels()
							require.Contains(t, lbls, nameLabelName)
							names = append(names, lbls[nameLabelName])
						}
						require.EqualValues(t, []string{"test-value1", "test-value2"}, names)
					})
				}
			})
			t.Run("should use frame name if one frame - one series", func(t *testing.T) {
				frames := []*data.Frame{
					data.NewFrame("test-frame1",
						data.NewField("time", nil, []time.Time{time.Unix(1, 0)}),
						data.NewField("test-value1", nil, []*float64{new(2.0)})),
					data.NewFrame("test-frame2",
						data.NewField("time", nil, []time.Time{time.Unix(1, 0)}),
						data.NewField("test-value2", nil, []*float64{new(2.0)})),
				}

				for _, dtype := range supported {
					t.Run(dtype, func(t *testing.T) {
						resultType, res, err := converter.Convert(t.Context(), dtype, frames)
						require.NoError(t, err)
						assert.Equal(t, "multi frame series", resultType)
						require.Len(t, res.Values, 2)

						var names []string
						for _, value := range res.Values {
							require.IsType(t, mathexp.Series{}, value)
							lbls := value.GetLabels()
							require.Contains(t, lbls, nameLabelName)
							names = append(names, lbls[nameLabelName])
						}
						require.EqualValues(t, []string{"test-frame1", "test-frame2"}, names)
					})
				}
			})
		})
		t.Run("should use fields DisplayNameFromDS when it is unique", func(t *testing.T) {
			f1 := data.NewField("test-value1", nil, []*float64{new(2.0)})
			f1.Config = &data.FieldConfig{DisplayNameFromDS: "test-value1"}
			f2 := data.NewField("test-value2", nil, []*float64{new(2.0)})
			f2.Config = &data.FieldConfig{DisplayNameFromDS: "test-value2"}
			frames := []*data.Frame{
				data.NewFrame("test-frame1",
					data.NewField("time", nil, []time.Time{time.Unix(1, 0)}),
					f1),
				data.NewFrame("test-frame2",
					data.NewField("time", nil, []time.Time{time.Unix(1, 0)}),
					f2),
			}

			for _, dtype := range supported {
				t.Run(dtype, func(t *testing.T) {
					resultType, res, err := converter.Convert(t.Context(), dtype, frames)
					require.NoError(t, err)
					assert.Equal(t, "multi frame series", resultType)
					require.Len(t, res.Values, 2)

					var names []string
					for _, value := range res.Values {
						require.IsType(t, mathexp.Series{}, value)
						lbls := value.GetLabels()
						require.Contains(t, lbls, nameLabelName)
						names = append(names, lbls[nameLabelName])
					}
					require.EqualValues(t, []string{"test-value1", "test-value2"}, names)
				})
			}
		})
	})
}

func TestConvertNumericWideSnapshot(t *testing.T) {
	converter := &ResultConverter{
		Features: featuremgmt.WithFeatures(),
		Tracer:   tracing.InitializeTracerForTest(),
	}

	t.Run("grouped stats frame becomes one labelled number per field", func(t *testing.T) {
		// The shape a ServiceNow Stats + Group By query returns: one row,
		// one numeric field per group, group value on the field labels,
		// and no time field. This used to fail conversion with
		// "input data must be a wide series but got type not" (#131800).
		frames := []*data.Frame{
			data.NewFrame("",
				data.NewField("count", data.Labels{"state": "New"}, []float64{12}),
				data.NewField("count", data.Labels{"state": "In Progress"}, []*float64{nil}),
			),
		}

		resultType, res, err := converter.Convert(t.Context(), "grafana-servicenow-datasource", frames)
		require.NoError(t, err)
		assert.Equal(t, "number set", resultType)
		require.Len(t, res.Values, 2)

		first, ok := res.Values[0].(mathexp.Number)
		require.True(t, ok)
		assert.Equal(t, data.Labels{"state": "New"}, first.GetLabels())
		require.NotNil(t, first.Frame.Fields[0].At(0))
		assert.Equal(t, 12.0, *first.Frame.Fields[0].At(0).(*float64))

		second, ok := res.Values[1].(mathexp.Number)
		require.True(t, ok)
		assert.Equal(t, data.Labels{"state": "In Progress"}, second.GetLabels())
		assert.Nil(t, second.Frame.Fields[0].At(0))
	})

	t.Run("multi-row numeric frame without time is still rejected", func(t *testing.T) {
		frames := []*data.Frame{
			data.NewFrame("",
				data.NewField("a", nil, []float64{1, 2}),
				data.NewField("b", nil, []float64{3, 4}),
			),
		}

		_, _, err := converter.Convert(t.Context(), "grafana-servicenow-datasource", frames)
		require.ErrorIs(t, err, ErrSeriesMustBeWide)
	})

	t.Run("ragged numeric frame is still rejected", func(t *testing.T) {
		// frame.Rows() only reflects the first field; a later field with
		// more values must not be silently truncated to its first value.
		frames := []*data.Frame{
			data.NewFrame("",
				data.NewField("a", nil, []float64{1}),
				data.NewField("b", nil, []float64{3, 4}),
			),
		}

		_, _, err := converter.Convert(t.Context(), "grafana-servicenow-datasource", frames)
		require.ErrorIs(t, err, ErrSeriesMustBeWide)
	})

	t.Run("number table with null label and value cells does not panic or zero-fill", func(t *testing.T) {
		frames := []*data.Frame{
			data.NewFrame("",
				data.NewField("state", nil, []*string{nil, new("New")}),
				data.NewField("count", nil, []*float64{nil, new(3.0)}),
			),
		}

		resultType, res, err := converter.Convert(t.Context(), "grafana-servicenow-datasource", frames)
		require.NoError(t, err)
		assert.Equal(t, "number set", resultType)
		require.Len(t, res.Values, 2)

		first, ok := res.Values[0].(mathexp.Number)
		require.True(t, ok)
		assert.Empty(t, first.GetLabels())
		assert.Nil(t, first.Frame.Fields[0].At(0))

		second, ok := res.Values[1].(mathexp.Number)
		require.True(t, ok)
		assert.Equal(t, data.Labels{"state": "New"}, second.GetLabels())
		assert.Equal(t, 3.0, *second.Frame.Fields[0].At(0).(*float64))
	})

	t.Run("single remaining group keeps its field labels", func(t *testing.T) {
		// The two-group frame above, after the "In Progress" group
		// disappears: one labelled numeric field, no string columns.
		// The label must survive so the alert instance does not merge
		// into an unlabelled one.
		frames := []*data.Frame{
			data.NewFrame("",
				data.NewField("count", data.Labels{"state": "New"}, []float64{12}),
			),
		}

		resultType, res, err := converter.Convert(t.Context(), "grafana-servicenow-datasource", frames)
		require.NoError(t, err)
		assert.Equal(t, "number set", resultType)
		require.Len(t, res.Values, 1)

		only, ok := res.Values[0].(mathexp.Number)
		require.True(t, ok)
		assert.Equal(t, data.Labels{"state": "New"}, only.GetLabels())
		require.NotNil(t, only.Frame.Fields[0].At(0))
		assert.Equal(t, 12.0, *only.Frame.Fields[0].At(0).(*float64))
	})
}
