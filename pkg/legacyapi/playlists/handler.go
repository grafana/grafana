package playlists

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/legacyapi/internal/upstream"
)

const (
	apiVersion = "playlist.grafana.app/v1"
	kind       = "Playlist"

	// maxBodyBytes matches the request body limit of the legacy endpoints.
	maxBodyBytes = 100 << 20
)

// Route is one legacy playlist endpoint.
type Route struct {
	Method string
	// Pattern is the endpoint's net/http pattern, such as /api/playlists/{uid}.
	// Handlers read the uid with r.PathValue.
	Pattern string
	// OperationID is the endpoint's swagger operationId.
	OperationID string
	Handler     http.HandlerFunc
}

// Handler answers legacy playlist calls from the playlist.grafana.app API.
type Handler struct {
	// API serves playlist.grafana.app requests. Handler sends it requests made
	// with the legacy request's context and headers, so it must authenticate
	// them as the caller of the legacy endpoint.
	API http.Handler
	// Namespace is the namespace of the caller's playlists.
	Namespace func(r *http.Request) string
	// NewUID names a playlist created without a UID. A random name is used
	// when it is nil.
	NewUID func() string
}

// Routes are the legacy playlist endpoints.
func (h *Handler) Routes() []Route {
	return []Route{
		{http.MethodGet, "/api/playlists", "searchPlaylists", h.search},
		{http.MethodGet, "/api/playlists/{uid}", "getPlaylist", h.get},
		{http.MethodGet, "/api/playlists/{uid}/items", "getPlaylistItems", h.getItems},
		{http.MethodDelete, "/api/playlists/{uid}", "deletePlaylist", h.delete},
		{http.MethodPut, "/api/playlists/{uid}", "updatePlaylist", h.update},
		{http.MethodPost, "/api/playlists", "createPlaylist", h.create},
	}
}

func (h *Handler) search(w http.ResponseWriter, r *http.Request) {
	query := strings.ToUpper(r.URL.Query().Get("query"))
	playlists := []Playlist{}
	params := url.Values{"limit": {"100"}}
	for {
		rsp, ok := h.call(w, r, http.MethodGet, "", params, nil)
		if !ok {
			return
		}
		var list unstructured.UnstructuredList
		if err := list.UnmarshalJSON(rsp.Body); err != nil {
			writeInternalError(w)
			return
		}
		for _, item := range list.Items {
			p := UnstructuredToLegacyPlaylist(item)
			if p != nil && (query == "" || strings.Contains(strings.ToUpper(p.Name), query)) {
				playlists = append(playlists, *p)
			}
		}
		next := list.GetContinue()
		if next == "" {
			break
		}
		if next == params.Get("continue") {
			writeInternalError(w)
			return
		}
		params.Set("continue", next)
	}
	upstream.WriteJSON(w, http.StatusOK, playlists)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	if obj, ok := h.getPlaylist(w, r); ok {
		upstream.WriteJSON(w, http.StatusOK, UnstructuredToLegacyPlaylistDTO(*obj))
	}
}

func (h *Handler) getItems(w http.ResponseWriter, r *http.Request) {
	if obj, ok := h.getPlaylist(w, r); ok {
		upstream.WriteJSON(w, http.StatusOK, UnstructuredToLegacyPlaylistDTO(*obj).Items)
	}
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	uid, ok := pathUID(w, r)
	if !ok {
		return
	}
	if _, ok := h.call(w, r, http.MethodDelete, uid, nil, nil); ok {
		upstream.WriteJSON(w, http.StatusOK, "")
	}
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	uid, ok := pathUID(w, r)
	if !ok {
		return
	}
	cmd, ok := bindCommand(w, r)
	if !ok {
		return
	}
	existing, ok := h.getPlaylist(w, r)
	if !ok {
		return
	}
	cmd.UID = uid
	obj := LegacyUpdateCommandToUnstructured(cmd)
	obj.SetResourceVersion(existing.GetResourceVersion())
	h.write(w, r, http.MethodPut, uid, obj)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	cmd, ok := bindCommand(w, r)
	if !ok {
		return
	}
	if cmd.UID == "" {
		cmd.UID = h.newUID()
	}
	h.write(w, r, http.MethodPost, "", LegacyUpdateCommandToUnstructured(cmd))
}

// write sends obj to the API, and answers with the playlist it returns.
func (h *Handler) write(w http.ResponseWriter, r *http.Request, method, uid string, obj unstructured.Unstructured) {
	obj.SetAPIVersion(apiVersion)
	obj.SetKind(kind)
	body, err := obj.MarshalJSON()
	if err != nil {
		writeInternalError(w)
		return
	}
	rsp, ok := h.call(w, r, method, uid, nil, body)
	if !ok {
		return
	}
	var out unstructured.Unstructured
	if err := out.UnmarshalJSON(rsp.Body); err != nil {
		writeInternalError(w)
		return
	}
	upstream.WriteJSON(w, http.StatusOK, UnstructuredToLegacyPlaylistDTO(out))
}

func (h *Handler) getPlaylist(w http.ResponseWriter, r *http.Request) (*unstructured.Unstructured, bool) {
	uid, ok := pathUID(w, r)
	if !ok {
		return nil, false
	}
	rsp, ok := h.call(w, r, http.MethodGet, uid, nil, nil)
	if !ok {
		return nil, false
	}
	var obj unstructured.Unstructured
	if err := obj.UnmarshalJSON(rsp.Body); err != nil {
		writeInternalError(w)
		return nil, false
	}
	return &obj, true
}

// call makes a request for the caller's playlists, or the playlist named uid,
// and writes the error response when the API does not answer with success.
func (h *Handler) call(w http.ResponseWriter, r *http.Request, method, uid string, query url.Values, body []byte) (*upstream.Response, bool) {
	namespace := h.Namespace(r)
	if namespace == "" {
		upstream.WriteError(w, http.StatusUnauthorized, "Unauthorized")
		return nil, false
	}
	path := "/apis/" + apiVersion + "/namespaces/" + namespace + "/playlists"
	if uid != "" {
		path += "/" + uid
	}
	rsp, err := upstream.Do(h.API, r, method, path, query, body)
	if err != nil {
		writeInternalError(w)
		return nil, false
	}
	if !rsp.OK() {
		upstream.WriteUpstreamError(w, rsp)
		return nil, false
	}
	return rsp, true
}

func (h *Handler) newUID() string {
	if h.NewUID != nil {
		return h.NewUID()
	}
	return randomUID()
}

// The decoded UID must remain one Kubernetes resource name across proxy hops.
func pathUID(w http.ResponseWriter, r *http.Request) (string, bool) {
	uid := r.PathValue("uid")
	if uid == "" || uid == "." || uid == ".." || strings.ContainsAny(uid, `/%\`) {
		upstream.WriteError(w, http.StatusBadRequest, "invalid playlist uid")
		return "", false
	}
	return uid, true
}

var errBadContentType = errors.New("bad content type")

// bindCommand reads the request body as the legacy endpoints do: it must be
// JSON, and the playlist must have a name.
func bindCommand(w http.ResponseWriter, r *http.Request) (UpdatePlaylistCommand, bool) {
	cmd := UpdatePlaylistCommand{}
	if err := decodeJSON(r, &cmd); err != nil || cmd.Name == "" {
		upstream.WriteError(w, http.StatusBadRequest, "bad request data")
		return cmd, false
	}
	return cmd, true
}

func decodeJSON(r *http.Request, v any) error {
	if r.Body == nil || r.Body == http.NoBody {
		return nil
	}
	m, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return err
	}
	if m != "application/json" {
		return errBadContentType
	}
	err = json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBodyBytes)).Decode(v)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func writeInternalError(w http.ResponseWriter) {
	upstream.WriteError(w, http.StatusInternalServerError, "Internal Server Error")
}

const (
	uidLetters = "abcdefghijklmnopqrstuvwxyz"
	uidChars   = uidLetters + "0123456789"
	uidLength  = 14
)

// randomUID is a name that starts with a letter, as Grafana's own UIDs do.
func randomUID() string {
	b := make([]byte, uidLength)
	_, _ = rand.Read(b)
	for i := range b {
		chars := uidChars
		if i == 0 {
			chars = uidLetters
		}
		b[i] = chars[int(b[i])%len(chars)]
	}
	return string(b)
}
