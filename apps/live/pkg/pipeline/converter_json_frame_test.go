package pipeline

import (
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/require"
)

func TestJsonFrameConverterConvert(t *testing.T) {
	const body = `{"schema":{"name":"readings","refId":"A","fields":[
		{"name":"Time","type":"time","typeInfo":{"frame":"time.Time"}},
		{"name":"Value","type":"number","typeInfo":{"frame":"float64","nullable":true},"labels":{"sensor":"one"},"config":{"unit":"ms"}}
	]},"data":{"values":[[1000,2000],[1.5,null]]}}`
	converter := NewJsonFrameConverter(JsonFrameConverterConfig{})

	t.Run("preserves frame schema and nullable values", func(t *testing.T) {
		frames, err := converter.Convert(t.Context(), Vars{}, []byte(body))
		require.NoError(t, err)
		require.Len(t, frames, 1)
		require.Empty(t, frames[0].Channel)
		value := data.NewField("Value", data.Labels{"sensor": "one"}, []*float64{new(1.5), nil})
		value.Config = &data.FieldConfig{Unit: "ms"}
		want := data.NewFrame("readings",
			data.NewField("Time", nil, []time.Time{time.UnixMilli(1000).UTC(), time.UnixMilli(2000).UTC()}), value,
		)
		want.RefID = "A"
		require.Equal(t, want, frames[0].Frame)
	})

	for _, tc := range []struct {
		name string
		body string
	}{
		{"truncated frame", body[:len(body)-1]},
		{"trailing JSON", body + `{}`},
		{"trailing garbage", body + `invalid`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames, err := converter.Convert(t.Context(), Vars{}, []byte(tc.body))
			require.Error(t, err)
			require.Nil(t, frames)
		})
	}
}
