package playlist

import "encoding/json"

// Playlist model
type Playlist struct {
	Id       int64  `json:"id,omitempty" db:"id"`
	UID      string `json:"uid" xorm:"uid" db:"uid"`
	Name     string `json:"name" db:"name"`
	Interval string `json:"interval" db:"interval"`
	OrgId    int64  `json:"-" db:"org_id"`

	// Added for kubernetes migration + synchronization
	// Hidden from json because this is used for openapi generation
	// Using int64 rather than time.Time to avoid database issues with time support
	CreatedAt int64 `json:"-" db:"created_at"`
	UpdatedAt int64 `json:"-" db:"updated_at"`
}

type PlaylistDTO struct {
	// Unique playlist identifier. Generated on creation, either by the
	// creator of the playlist of by the application.
	Uid string `json:"uid" db:"uid"`

	// Name of the playlist.
	Name string `json:"name"`

	// Interval sets the time between switching views in a playlist.
	Interval string `json:"interval"`

	// The ordered list of items that the playlist will iterate over.
	Items []PlaylistItemDTO `json:"items"`

	// Returned for k8s
	CreatedAt int64 `json:"-" db:"created_at"`

	// Returned for k8s
	UpdatedAt int64 `json:"-" db:"updated_at"`

	// Returned for k8s
	OrgID int64 `json:"-" db:"org_id"`

	// Returned for k8s and added as an annotation
	Id int64 `json:"-" db:"id"`
}

type PlaylistItemDTO struct {
	// Title is an unused property -- it will be removed in the future
	Title *string `json:"title,omitempty"`

	// Type of the item.
	Type string `json:"type"`

	// Value depends on type and describes the playlist item.
	//
	//  - dashboard_by_id: The value is an internal numerical identifier set by Grafana. This
	//  is not portable as the numerical identifier is non-deterministic between different instances.
	//  Will be replaced by dashboard_by_uid in the future. (deprecated)
	//  - dashboard_by_tag: The value is a tag which is set on any number of dashboards. All
	//  dashboards behind the tag will be added to the playlist.
	//  - dashboard_by_uid: The value is the dashboard UID
	Value string `json:"value"`

	// Interval optionally overrides the playlist interval for this item.
	Interval *string `json:"interval,omitempty"`

	// DashboardView contains dashboard state applied during playback.
	DashboardView *DashboardView `json:"dashboardView,omitempty"`
}

// DashboardView contains serialized dashboard view state.
type DashboardView struct {
	QueryString string `json:"queryString"`
}

type PlaylistItem struct {
	Id            int64          `db:"id"`
	PlaylistId    int64          `db:"playlist_id"`
	Type          string         `json:"type" db:"type"`
	Value         string         `json:"value" db:"value"`
	Order         int            `json:"order" db:"order"`
	Title         string         `json:"title" db:"title"`
	Interval      *string        `json:"interval,omitempty" db:"-" xorm:"-"`
	DashboardView *DashboardView `json:"dashboardView,omitempty" db:"-" xorm:"-"`
	// Distinguish omitted fields from explicit nulls in legacy update payloads.
	intervalSet      bool `db:"-" xorm:"-"`
	dashboardViewSet bool `db:"-" xorm:"-"`
}

func (item *PlaylistItem) UnmarshalJSON(data []byte) error {
	type playlistItem PlaylistItem
	var decoded playlistItem
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*item = PlaylistItem(decoded)

	var fields struct {
		Interval      json.RawMessage `json:"interval"`
		DashboardView json.RawMessage `json:"dashboardView"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	item.intervalSet = fields.Interval != nil
	item.dashboardViewSet = fields.DashboardView != nil
	return nil
}

type Playlists []*Playlist

//
// COMMANDS
//

type UpdatePlaylistCommand struct {
	OrgId    int64          `json:"-"`
	UID      string         `json:"uid"`
	Name     string         `json:"name" binding:"Required"`
	Interval string         `json:"interval"`
	Items    []PlaylistItem `json:"items"`
}

type CreatePlaylistCommand struct {
	Name     string         `json:"name" binding:"Required"`
	Interval string         `json:"interval"`
	Items    []PlaylistItem `json:"items"`
	OrgId    int64          `json:"-"`
	// Used to create playlists from kubectl with a known uid/name
	UID string `json:"-"`
}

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
