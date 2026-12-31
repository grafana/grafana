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

func TestConvertLabelsValueFieldsThatShareLabels(t *testing.T) {
	converter := &ResultConverter{Features: featuremgmt.WithFeatures(), Tracer: tracing.InitializeTracerForTest()}
	value := func(name string, labels data.Labels) *data.Field {
		return data.NewField(name, labels, []*float64{new(2.0)})
	}
	dataplaneWide := &data.FrameMeta{Type: data.FrameTypeTimeSeriesWide, TypeVersion: data.FrameTypeVersion{0, 1}}

	tests := []struct {
		name   string
		meta   *data.FrameMeta
		values []*data.Field
		want   []string
	}{
		{
			name:   "value fields without labels get a field label",
			values: []*data.Field{value("cpu", nil), value("mem", nil)},
			want:   []string{"field=cpu", "field=mem"},
		},
		{
			name: "value fields that share labels keep them and get a field label",
			values: []*data.Field{
				value("cpu", data.Labels{"host": "a"}),
				value("mem", data.Labels{"host": "a"}),
				value("cpu", data.Labels{"host": "b"}),
				value("mem", data.Labels{"host": "b"}),
			},
			want: []string{"field=cpu, host=a", "field=mem, host=a", "field=cpu, host=b", "field=mem, host=b"},
		},
		{
			name:   "value fields with distinct labels are unchanged",
			values: []*data.Field{value("cpu", data.Labels{"host": "a"}), value("cpu", data.Labels{"host": "b"})},
			want:   []string{"host=a", "host=b"},
		},
		{
			name:   "one value field is unchanged",
			values: []*data.Field{value("cpu", nil)},
			want:   []string{""},
		},
		{
			name:   "value fields that already share a field label are unchanged",
			values: []*data.Field{value("cpu", data.Labels{"field": "x"}), value("mem", data.Labels{"field": "x"})},
			want:   []string{"field=x", "field=x"},
		},
		{
			name: "dataplane value fields that share labels keep them and get a field label",
			meta: dataplaneWide,
			values: []*data.Field{
				value("cpu", data.Labels{"host": "a"}),
				value("cpu", data.Labels{"host": "b"}),
				value("mem", data.Labels{"host": "a"}),
				value("mem", data.Labels{"host": "b"}),
			},
			want: []string{"field=cpu, host=a", "field=cpu, host=b", "field=mem, host=a", "field=mem, host=b"},
		},
		{
			name:   "dataplane value fields with distinct labels are unchanged",
			meta:   dataplaneWide,
			values: []*data.Field{value("cpu", data.Labels{"host": "a"}), value("cpu", data.Labels{"host": "b"})},
			want:   []string{"host=a", "host=b"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame := data.NewFrame("A", append([]*data.Field{data.NewField("time", nil, []time.Time{time.Unix(1, 0)})}, tt.values...)...).SetMeta(tt.meta)

			_, res, err := converter.Convert(t.Context(), datasources.DS_MYSQL, []*data.Frame{frame})
			require.NoError(t, err)

			got := make([]string, 0, len(res.Values))
			for _, v := range res.Values {
				got = append(got, v.GetLabels().String())
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
