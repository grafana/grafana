package app

import (
	"testing"

	"github.com/stretchr/testify/require"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
)

func TestConversion(t *testing.T) {
	convert := func(t *testing.T, version, kind string, objects ...string) *pluginproto.ConvertObjectsResponse {
		t.Helper()
		raw := make([][]byte, 0, len(objects))
		for _, o := range objects {
			raw = append(raw, []byte(o))
		}
		res, err := New().Conversion.ConvertObjects(t.Context(), pluginproto.ConvertObjectsRequest_builder{
			Target:  pluginproto.GroupVersionKind_builder{Group: new("playlist.grafana.app"), Version: new(version), Kind: new(kind)}.Build(),
			Uid:     new("uid-1"),
			Objects: raw,
		}.Build())
		require.NoError(t, err)
		require.Equal(t, "uid-1", res.GetUid())
		return res
	}

	t.Run("only the apiVersion changes", func(t *testing.T) {
		res := convert(t, "v1", "Playlist", `{"apiVersion":"playlist.grafana.app/v0alpha1","kind":"Playlist","metadata":{"name":"a","namespace":"default"},"spec":{"title":"A","interval":"5m","items":[{"type":"dashboard_by_uid","value":"d1"}]}}`)
		require.Nil(t, res.GetError())
		require.Len(t, res.GetConverted(), 1)
		require.JSONEq(t, `{"apiVersion":"playlist.grafana.app/v1","kind":"Playlist","metadata":{"name":"a","namespace":"default"},"spec":{"title":"A","interval":"5m","items":[{"type":"dashboard_by_uid","value":"d1"}]}}`,
			string(res.GetConverted()[0].GetRaw()))
	})

	t.Run("another kind is refused", func(t *testing.T) {
		res := convert(t, "v1", "Dashboard", `{}`)
		require.Equal(t, int32(400), res.GetError().GetCode())
		res = convert(t, "v1", "Playlist", `{"apiVersion":"playlist.grafana.app/v0alpha1","kind":"Dashboard"}`)
		require.Equal(t, int32(400), res.GetError().GetCode())
	})
}
