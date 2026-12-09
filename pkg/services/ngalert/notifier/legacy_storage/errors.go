package legacy_storage

import "github.com/grafana/grafana/pkg/apimachinery/errutil"

var (
	ErrNoAlertmanagerConfiguration    = errutil.Internal("alerting.notification.configMissing", errutil.WithPublicMessage("No alertmanager configuration present in this organization"))
	ErrBadAlertmanagerConfiguration   = errutil.Internal("alerting.notification.configCorrupted").MustTemplate("Failed to unmarshal the Alertmanager configuration", errutil.WithPublic("Current Alertmanager configuration in the storage is corrupted. Reset the configuration or rollback to a recent valid one."))
	configSizeExceededMsg             = "Alertmanager configuration is too large ({{ .Public.Size }} bytes, limit {{ .Public.Limit }} bytes). Remove unused receivers, templates or routes and try again."
	ErrAlertmanagerConfigSizeExceeded = errutil.BadRequest("alerting.notification.configTooLarge").MustTemplate(
		configSizeExceededMsg, errutil.WithPublic(configSizeExceededMsg),
	)
)

// CheckConfigSize returns ErrAlertmanagerConfigSizeExceeded if the serialized configuration is larger than limit bytes. A limit of 0 disables the check.
func CheckConfigSize(serialized []byte, limit int64) error {
	size := int64(len(serialized))
	if limit <= 0 || size <= limit {
		return nil
	}
	return makeErrAlertmanagerConfigSizeExceeded(size, limit)
}

func makeErrAlertmanagerConfigSizeExceeded(size, limit int64) error {
	return ErrAlertmanagerConfigSizeExceeded.Build(errutil.TemplateData{
		Public: map[string]interface{}{
			"Size":  size,
			"Limit": limit,
		},
	})
}

func makeErrBadAlertmanagerConfiguration(err error) error {
	data := errutil.TemplateData{
		Public: map[string]interface{}{
			"Error": err.Error(),
		},
		Error: err,
	}
	return ErrBadAlertmanagerConfiguration.Build(data)
}
