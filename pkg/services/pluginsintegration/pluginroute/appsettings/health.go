package appsettings

import (
	"encoding/json"
	"net/http"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/util/errhttp"
)

type healthHandler struct {
	group    string
	backend  pluginBackend
	settings SettingsReader
}

func (r *healthHandler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	settings, secure, err := r.settings(req.Context())
	if err != nil {
		_ = errhttp.Write(req.Context(), err, w)
		return
	}

	healthResponse, err := r.backend.CheckHealth(req.Context(), settings, secure)
	if err != nil {
		_ = errhttp.Write(req.Context(), err, w)
		return
	}

	rsp := &apppluginV0.HealthCheckResult{}
	rsp.APIVersion = r.group + "/" + apppluginV0.VERSION
	rsp.Kind = "HealthCheckResult"
	// The API uses the v2 status names, and the numbers are the same in v3.
	status := backend.HealthStatus(healthResponse.GetStatus())
	rsp.Code = int(status)
	rsp.Status = status.String()
	rsp.Message = healthResponse.GetMessage()

	if details := healthResponse.GetJsonDetails(); len(details) > 0 {
		err = json.Unmarshal(details, &rsp.Details)
		if err != nil {
			_ = errhttp.Write(req.Context(), err, w)
			return
		}
	}

	statusCode := http.StatusOK
	if status != backend.HealthStatusOk {
		statusCode = http.StatusBadRequest
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(rsp)
}
