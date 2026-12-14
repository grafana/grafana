package playlist

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	_ "github.com/grafana/grafana/pkg/util/sqlite"
	"github.com/grafana/grafana/pkg/util/xorm"
)

func TestInsertLegacyPlaylistItems(t *testing.T) {
	engine, err := xorm.NewEngine("sqlite3", filepath.Join(t.TempDir(), "playlist.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, engine.Close()) })
	_, err = engine.Exec(`CREATE TABLE playlist_item (
		id INTEGER PRIMARY KEY, playlist_id INTEGER NOT NULL, type TEXT NOT NULL,
		value TEXT NOT NULL, title TEXT NOT NULL, "order" INTEGER NOT NULL
	)`)
	require.NoError(t, err)

	var items []PlaylistItem
	require.NoError(t, json.Unmarshal([]byte(`[{
		"type":"dashboard_by_uid","value":"dashboard","order":1,"interval":null,"dashboardView":null
	}]`), &items))
	items[0].PlaylistId = 3

	count, err := engine.Table("playlist_item").Insert(&items)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)

	var saved []PlaylistItem
	require.NoError(t, engine.Table("playlist_item").Find(&saved))
	require.Len(t, saved, 1)
	require.Equal(t, PlaylistItem{
		Id: saved[0].Id, PlaylistId: 3, Type: "dashboard_by_uid", Value: "dashboard", Order: 1,
	}, saved[0])
}
