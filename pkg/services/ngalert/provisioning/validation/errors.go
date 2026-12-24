package validation

import (
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

var (
	ErrProvenanceChangeNotAllowed = errutil.Forbidden("alerting.notifications.invalidProvenance").MustTemplate(
		"Resource with provenance status '{{ .Public.SourceProvenance }}' cannot be changed to '{{ .Public.TargetProvenance }}. Reason: {{ .Public.Reason }}'",
		errutil.WithPublic("Resource with provenance status '{{ .Public.SourceProvenance }}' cannot be changed to '{{ .Public.TargetProvenance }}'. You must use appropriate API and permissions to manage this resource"),
	)
)

func MakeErrProvenanceChangeNotAllowed(from, to models.Provenance) error {
	if to == "" {
		to = "none"
	}
	if from == "" {
		from = "none"
	}
	data := errutil.TemplateData{
		Public: map[string]interface{}{
			"TargetProvenance": to,
			"SourceProvenance": from,
			"Reason":           "-",
		},
	}
	return ErrProvenanceChangeNotAllowed.Build(data)
}

func MakeErrProvenanceChangeNotAllowedWithReason(from, to models.Provenance, reason string) error {
	if to == "" {
		to = "none"
	}
	if from == "" {
		from = "none"
	}
	data := errutil.TemplateData{
		Public: map[string]interface{}{
			"TargetProvenance": to,
			"SourceProvenance": from,
			"Reason":           reason,
		},
	}
	return ErrProvenanceChangeNotAllowed.Build(data)
}

var ErrRuleProvenanceMismatch = errutil.NewBase(errutil.StatusConflict, "alerting.provenanceMismatch").MustTemplate(
	"cannot {{ .Public.Operation }} with provided provenance '{{ .Public.ProvidedProvenance }}' (manager '{{ .Public.ProvidedManager }}'), needs '{{ .Public.StoredProvenance }}' (manager '{{ .Public.StoredManager }}')",
	errutil.WithPublic("cannot {{ .Public.Operation }} with provided provenance '{{ .Public.ProvidedProvenance }}' (manager '{{ .Public.ProvidedManager }}'), needs '{{ .Public.StoredProvenance }}' (manager '{{ .Public.StoredManager }}')"),
)

// MakeErrRuleProvenanceMismatch names both the provenance and the manager kind, because several manager kinds share a
// provenance: a rule written by Terraform and a request from kubectl would otherwise read "provided 'api', needs 'api'".
func MakeErrRuleProvenanceMismatch(operation string, stored, provided utils.ManagerProperties) error {
	return ErrRuleProvenanceMismatch.Build(errutil.TemplateData{
		Public: map[string]any{
			"Operation":          operation,
			"ProvidedProvenance": models.ManagerPropertiesToProvenance(provided),
			"ProvidedManager":    ManagerKindName(provided.Kind),
			"StoredProvenance":   models.ManagerPropertiesToProvenance(stored),
			"StoredManager":      ManagerKindName(stored.Kind),
		},
	})
}

// ManagerKindName returns the manager kind for error messages, with "none" for unmanaged.
func ManagerKindName(k utils.ManagerKind) string {
	if k == utils.ManagerKindUnknown {
		return "none"
	}
	return string(k)
}
