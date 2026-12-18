package plugins

import (
	"net/http"

	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

func (h *Handler) authorizeSettingsWrite(r *http.Request, namespace, pluginID string) error {
	caller, err := identity.GetRequester(r.Context())
	if err != nil {
		return &apiError{Status: http.StatusUnauthorized, Message: "Missing request identity"}
	}
	if h.SettingsWriteChecker == nil || h.SettingsWriteAPI == nil {
		return &apiError{Status: http.StatusServiceUnavailable, Message: "Settings writes are not configured"}
	}
	// Enabling and disabling are both settings updates in the legacy API.
	ctx := request.WithNamespace(r.Context(), namespace)
	ctx = request.WithRequestInfo(ctx, &request.RequestInfo{
		IsResourceRequest: true, Verb: "update", APIGroup: "plugins.grafana.app", APIVersion: settingsVersion,
		Resource: settingsResource, Name: pluginID, Namespace: namespace,
	})
	decision, _, err := h.SettingsWriteChecker(ctx, caller, pluginID)
	if err != nil {
		return &apiError{Status: http.StatusInternalServerError, Message: "Failed to authorize plugin settings"}
	}
	if decision != authorizer.DecisionAllow {
		return &apiError{Status: http.StatusForbidden, Message: "Access denied"}
	}
	return nil
}
