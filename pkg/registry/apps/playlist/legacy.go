package playlist

import legacyplaylists "github.com/grafana/grafana/pkg/legacyapi/playlists"

// The legacy API types live in pkg/legacyapi/playlists, which hosts other than
// Grafana import. The aliases keep their names, and so their swagger
// definitions.
type (
	Playlist              = legacyplaylists.Playlist
	PlaylistDTO           = legacyplaylists.PlaylistDTO
	PlaylistItemDTO       = legacyplaylists.PlaylistItemDTO
	PlaylistItem          = legacyplaylists.PlaylistItem
	Playlists             = legacyplaylists.Playlists
	UpdatePlaylistCommand = legacyplaylists.UpdatePlaylistCommand
	CreatePlaylistCommand = legacyplaylists.CreatePlaylistCommand
)

type DeletePlaylistCommand struct {
	UID   string
	OrgId int64
}

//
// QUERIES
//

type GetPlaylistsQuery struct {
	// NOTE: the frontend never sends this query
	Name  string
	Limit int
	OrgId int64
}

type GetPlaylistByUidQuery struct {
	UID   string
	OrgId int64
}

type GetPlaylistItemsByUidQuery struct {
	PlaylistUID string
	OrgId       int64
}
