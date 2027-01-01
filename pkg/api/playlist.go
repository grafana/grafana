package api

import (
	"net/http"
	"strings"

	"github.com/grafana/grafana/pkg/api/dtos"
	"github.com/grafana/grafana/pkg/api/routing"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	legacyplaylists "github.com/grafana/grafana/pkg/legacyapi/playlists"
	"github.com/grafana/grafana/pkg/registry/apps/playlist"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/util"
	"github.com/grafana/grafana/pkg/web"
)

// registerPlaylistAPI serves the legacy playlist endpoints from the playlist
// API, with the handlers a gateway can also serve them with.
//
// Deprecated: use /apis/playlist.grafana.app/ instead
func (hs *HTTPServer) registerPlaylistAPI(apiRoute routing.RouteRegister) {
	handler := &legacyplaylists.Handler{
		// The API server serves the requests through the router, so the
		// playlist API is reached wherever it is served. It is called per
		// request, as servers without an API server register routes too.
		API: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hs.clientConfigProvider.DirectlyServeHTTP(w, r)
		}),
		Namespace: func(r *http.Request) string {
			requester, err := identity.GetRequester(r.Context())
			if err != nil {
				return ""
			}
			return hs.namespacer(requester.GetOrgID())
		},
		NewUID: util.GenerateShortUID,
	}
	apiRoute.Group("/playlists", func(playlistRoute routing.RouteRegister) {
		for _, route := range handler.Routes() {
			register := map[string]func(string, ...web.Handler){
				http.MethodGet:    playlistRoute.Get,
				http.MethodPost:   playlistRoute.Post,
				http.MethodPut:    playlistRoute.Put,
				http.MethodDelete: playlistRoute.Delete,
			}[route.Method]
			register(legacyPlaylistPath(route.Pattern), legacyPlaylistHandler(route.Handler))
		}
	})
}

// legacyPlaylistPath turns a route pattern, such as /api/playlists/{uid}, into
// its path in the /playlists route group, such as /:uid.
func legacyPlaylistPath(pattern string) string {
	path := strings.TrimPrefix(pattern, "/api/playlists")
	path = strings.ReplaceAll(path, "{uid}", ":uid")
	if path == "" {
		return "/"
	}
	return path
}

// legacyPlaylistHandler passes the route's path values to the handler, which
// reads them as net/http path values.
func legacyPlaylistHandler(handler http.HandlerFunc) web.Handler {
	return func(c *contextmodel.ReqContext) {
		if uid, ok := web.Params(c.Req)[":uid"]; ok {
			c.Req.SetPathValue("uid", uid)
		}
		handler(c.Resp, c.Req)
	}
}

// swagger:parameters searchPlaylists
type SearchPlaylistsParams struct {
	// in:query
	// required:false
	Query string `json:"query"`
	// in:limit
	// required:false
	Limit int `json:"limit"`
}

// swagger:parameters getPlaylist
type GetPlaylistParams struct {
	// in:path
	// required:true
	UID string `json:"uid"`
}

// swagger:parameters getPlaylistItems
type GetPlaylistItemsParams struct {
	// in:path
	// required:true
	UID string `json:"uid"`
}

// swagger:parameters getPlaylistDashboards
type GetPlaylistDashboardsParams struct {
	// in:path
	// required:true
	UID string `json:"uid"`
}

// swagger:parameters deletePlaylist
type DeletePlaylistParams struct {
	// in:path
	// required:true
	UID string `json:"uid"`
}

// swagger:parameters updatePlaylist
type UpdatePlaylistParams struct {
	// in:body
	// required:true
	Body playlist.UpdatePlaylistCommand
	// in:path
	// required:true
	UID string `json:"uid"`
}

// swagger:parameters createPlaylist
type CreatePlaylistParams struct {
	// in:body
	// required:true
	Body playlist.CreatePlaylistCommand
}

// swagger:response searchPlaylistsResponse
type SearchPlaylistsResponse struct {
	// The response message
	// in: body
	Body playlist.Playlists `json:"body"`
}

// swagger:response getPlaylistResponse
type GetPlaylistResponse struct {
	// The response message
	// in: body
	Body *playlist.PlaylistDTO `json:"body"`
}

// swagger:response getPlaylistItemsResponse
type GetPlaylistItemsResponse struct {
	// The response message
	// in: body
	Body []playlist.PlaylistItemDTO `json:"body"`
}

// swagger:response getPlaylistDashboardsResponse
type GetPlaylistDashboardsResponse struct {
	// The response message
	// in: body
	Body dtos.PlaylistDashboardsSlice `json:"body"`
}

// swagger:response updatePlaylistResponse
type UpdatePlaylistResponse struct {
	// The response message
	// in: body
	Body *playlist.PlaylistDTO `json:"body"`
}

// swagger:response createPlaylistResponse
type CreatePlaylistResponse struct {
	// The response message
	// in: body
	Body *playlist.Playlist `json:"body"`
}

// The legacy endpoints are served by pkg/legacyapi/playlists. Their swagger
// routes are documented here, with their parameters and responses above.

// swagger:route GET /playlists playlists searchPlaylists
//
// Get playlists.
//
// Please refer to [new API](?api=playlist.grafana.app-v1).
//
// Deprecated: true
//
// Responses:
// 200: searchPlaylistsResponse
// 500: internalServerError

// swagger:route GET /playlists/{uid} playlists getPlaylist
//
// Get playlist.
//
// Please refer to [new API](?api=playlist.grafana.app-v1).
//
// Deprecated: true
//
// Responses:
// 200: getPlaylistResponse
// 401: unauthorisedError
// 403: forbiddenError
// 404: notFoundError
// 500: internalServerError

// swagger:route GET /playlists/{uid}/items playlists getPlaylistItems
//
// Get playlist items.
//
// Please refer to [new API](?api=playlist.grafana.app-v1) instead (items are included in the playlist spec).
//
// Deprecated: true
//
// Responses:
// 200: getPlaylistItemsResponse
// 401: unauthorisedError
// 403: forbiddenError
// 404: notFoundError
// 500: internalServerError

// swagger:route DELETE /playlists/{uid} playlists deletePlaylist
//
// Delete playlist.
//
// Please refer to [new API](?api=playlist.grafana.app-v1).
//
// Deprecated: true
//
// Responses:
// 200: okResponse
// 401: unauthorisedError
// 403: forbiddenError
// 404: notFoundError
// 500: internalServerError

// swagger:route PUT /playlists/{uid} playlists updatePlaylist
//
// Update playlist.
//
// Please refer to [new API](?api=playlist.grafana.app-v1).
//
// Deprecated: true
//
// Responses:
// 200: updatePlaylistResponse
// 401: unauthorisedError
// 403: forbiddenError
// 404: notFoundError
// 500: internalServerError

// swagger:route POST /playlists playlists createPlaylist
//
// Create playlist.
//
// Please refer to [new API](?api=playlist.grafana.app-v1).
//
// Deprecated: true
//
// Responses:
// 200: createPlaylistResponse
// 401: unauthorisedError
// 403: forbiddenError
// 404: notFoundError
// 500: internalServerError
