package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"k8s.io/apiserver/pkg/authorization/authorizer"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/legacyapi/internal/upstream"
)

// Handler answers legacy app plugin calls from the app settings API.
type Handler struct {
	// API serves app settings API requests. Handler passes it copies of the
	// legacy request with their path changed, so it must authenticate them as
	// the caller of the legacy endpoint: from the request's context or its
	// headers.
	API http.Handler
	// SettingsWriteChecker checks the caller's scoped plugins:write permission.
	// The host supplies its local permission evaluator or an AuthZ client.
	SettingsWriteChecker func(context.Context, identity.Requester, string) (authorizer.Decision, string, error)
	// SettingsWriteAPI uses service credentials (such as an access token) for
	// the read/create/update/delete sequence after SettingsWriteChecker allows it.
	// It must replace the caller's credentials before forwarding over HTTP.
	SettingsWriteAPI http.Handler
	// MetadataAPI can use a service identity to read public plugin metadata.
	// When nil, metadata is read through API as the caller.
	MetadataAPI http.Handler
	// MetadataFallback can supply local metadata before a Plugin record is synced.
	// It is used only when the metadata API returns not found.
	MetadataFallback http.Handler
}

// Serve checks legacy settings writes and forwards other calls as the caller.
func (h *Handler) Serve(w http.ResponseWriter, r *http.Request, namespace string, call Call) {
	if err := call.validate(); err != nil || namespace == "" {
		upstream.WriteError(w, http.StatusBadRequest, "Invalid plugin request")
		return
	}
	switch call.Subresource {
	case Health:
		h.health(w, r, namespace, call)
	case Resources, Proxy:
		h.API.ServeHTTP(w, resourceRequest(r, namespace, call))
	case Settings:
		h.serveSettings(w, r, namespace, call.PluginID)
	}
}

// healthCheckResult is the settings health subresource's response.
type healthCheckResult struct {
	Kind    string          `json:"kind"`
	Status  string          `json:"status"`
	Message string          `json:"message"`
	Details json.RawMessage `json:"details,omitempty"`
}

// health answers in the legacy shape: the plugin's status, message and
// details, with 400 when the plugin is not healthy.
func (h *Handler) health(w http.ResponseWriter, r *http.Request, namespace string, call Call) {
	rsp, err := upstream.Do(h.API, r, http.MethodGet, call.apiPath(namespace), nil, nil)
	if err != nil {
		upstream.WriteError(w, http.StatusInternalServerError, "Failed to check plugin health")
		return
	}
	var result healthCheckResult
	if (rsp.Status != http.StatusOK && rsp.Status != http.StatusBadRequest) ||
		json.Unmarshal(rsp.Body, &result) != nil || result.Kind != "HealthCheckResult" {
		if rsp.Status < http.StatusBadRequest {
			upstream.WriteError(w, http.StatusInternalServerError, "Invalid plugin health response")
			return
		}
		upstream.WriteUpstreamError(w, rsp)
		return
	}
	payload := map[string]any{
		"status":  result.Status,
		"message": result.Message,
	}
	if len(result.Details) > 0 {
		payload["details"] = result.Details
	}
	upstream.WriteJSON(w, rsp.Status, payload)
}

// resourceRequest copies the legacy request to its API path. Unlike upstream.Do, it
// keeps the method, body and query, since the plugin resource call passes
// them on, and the response is streamed to the caller.
func resourceRequest(r *http.Request, namespace string, call Call) *http.Request {
	req := r.Clone(r.Context())
	u := *r.URL
	u.Path = call.apiPath(namespace)
	u.RawPath = ""
	// Encoded slashes can be part of a route parameter rather than separators.
	if call.Path != "" {
		original := r.URL
		if parsed, err := url.ParseRequestURI(r.RequestURI); err == nil {
			original = parsed
		}
		rawPath := original.EscapedPath()
		if start := legacyPathStart(rawPath); start >= 0 {
			rawCall, _ := ParsePath(rawPath[start:])
			if decoded, err := url.PathUnescape(rawCall.Path); err == nil && decoded == call.Path {
				prefix := &url.URL{Path: strings.TrimSuffix(u.Path, call.Path)}
				u.RawPath = prefix.EscapedPath() + rawCall.Path
			}
		}
	}
	req.URL = &u
	req.RequestURI = u.RequestURI()
	return req
}
