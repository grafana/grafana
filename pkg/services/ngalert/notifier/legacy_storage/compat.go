package legacy_storage

import (
	"encoding/json"
	"fmt"
	"maps"

	alertingNotify "github.com/grafana/alerting/notify"
	"github.com/grafana/alerting/receivers/schema"
	"github.com/prometheus/common/model"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
)

func IntegrationToPostableGrafanaReceiver(integration *models.Integration) (*v1.PostableGrafanaReceiver, error) {
	postable := &v1.PostableGrafanaReceiver{
		UID:                   integration.UID,
		Name:                  integration.Name,
		Type:                  string(integration.Config.Type()),
		Version:               string(integration.Config.Version),
		DisableResolveMessage: integration.DisableResolveMessage,
		SecureSettings:        maps.Clone(integration.SecureSettings),
	}

	// Alertmanager will fail validation with nil Settings , so ensure we always have at least an empty map.
	settings := integration.Settings
	if settings == nil {
		settings = make(map[string]any)
	}

	jsonBytes, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	postable.Settings = jsonBytes
	return postable, nil
}

func ReceiverToPostableApiReceiver(r *models.Receiver) (v1.PostableApiReceiver, error) {
	integrations := make([]*v1.PostableGrafanaReceiver, 0, len(r.Integrations))
	for _, cfg := range r.Integrations {
		postable, err := IntegrationToPostableGrafanaReceiver(cfg)
		if err != nil {
			return v1.PostableApiReceiver{}, err
		}
		integrations = append(integrations, postable)
	}

	return v1.PostableApiReceiver{
		ResourceMetadata: v1.ResourceMetadata{
			UID:     v1.ResourceUID(r.UID),
			Version: r.Version,
			Manager: r.Manager,
		},
		Name:                    r.Name,
		GrafanaManagedReceivers: integrations,
	}, nil
}

func PostableApiReceiverToReceiver(postable v1.PostableApiReceiver, origin models.ResourceOrigin) (*models.Receiver, error) {
	integrations, err := PostableGrafanaReceiversToIntegrations(postable.GrafanaManagedReceivers)
	if err != nil {
		return nil, err
	}
	r := &models.Receiver{
		UID:          string(postable.UID),
		Version:      postable.Version,
		Name:         postable.GetName(),
		Integrations: integrations,
		Manager:      postable.Manager,
		Origin:       origin,
	}
	return r, nil
}

// GetReceiverManager determines the ManagerProperties of a v1.PostableApiReceiver from those of its
// integrations.
func GetReceiverManager(storedManagers map[string]utils.ManagerProperties, r *v1.PostableApiReceiver, origin models.ResourceOrigin) utils.ManagerProperties {
	if origin == models.ResourceOriginImported {
		return models.ProvenanceToManagerProperties(models.ProvenanceConvertedPrometheus)
	}
	// Provisioning works on the integration level, and integrations of one receiver can have different managers,
	// e.g. when file provisioning adds an integration to a receiver created through the k8s API. The receiver's
	// provenance gates who may edit all of its integrations, so an integration with a provenance must win over
	// managers that map to none (plugin, grafana, ...); otherwise a provisioned integration becomes editable
	// without provisioning permissions. This keeps the receiver's provenance what it was before managers existed.
	var firstKnown utils.ManagerProperties
	for _, integration := range r.GrafanaManagedReceivers {
		m, exists := storedManagers[integration.UID]
		if !exists || m.Kind == utils.ManagerKindUnknown {
			continue
		}
		if models.ManagerPropertiesToProvenance(m) != models.ProvenanceNone {
			return m
		}
		if firstKnown.Kind == utils.ManagerKindUnknown {
			firstKnown = m
		}
	}
	return firstKnown
}

func PostableGrafanaReceiversToIntegrations(postables []*v1.PostableGrafanaReceiver) ([]*models.Integration, error) {
	integrations := make([]*models.Integration, 0, len(postables))
	for _, cfg := range postables {
		integration, err := PostableGrafanaReceiverToIntegration(cfg)
		if err != nil {
			return nil, err
		}
		integrations = append(integrations, integration)
	}

	return integrations, nil
}

func PostableGrafanaReceiverToIntegration(p *v1.PostableGrafanaReceiver) (*models.Integration, error) {
	integrationType, err := alertingNotify.IntegrationTypeFromString(p.Type)
	if err != nil {
		return nil, err
	}
	v := schema.V1
	if p.Version != "" {
		v = schema.Version(p.Version)
	}
	config, ok := alertingNotify.GetSchemaVersionForIntegration(integrationType, v)
	if !ok {
		return nil, fmt.Errorf("integration type [%s] does not have schema of version %s", integrationType, v)
	}
	integration := &models.Integration{
		UID:                   p.UID,
		Name:                  p.Name,
		Config:                config,
		DisableResolveMessage: p.DisableResolveMessage,
		Settings:              make(map[string]any, len(p.Settings)),
		SecureSettings:        make(map[string]string, len(p.SecureSettings)),
	}

	if p.Settings != nil {
		if err := json.Unmarshal(p.Settings, &integration.Settings); err != nil {
			return nil, fmt.Errorf("integration '%s' of receiver '%s' has settings that cannot be parsed as JSON: %w", integration.Config.Type(), p.Name, err)
		}
	}

	for k, v := range p.SecureSettings {
		if v != "" {
			integration.SecureSettings[k] = v
		}
	}

	return integration, nil
}

func ManagedRouteToRoute(r *v1.ManagedRoute) v1.Route {
	groupByAll, groupBy := ToGroupBy(r.GroupBy...)

	// Only need to copy the fields that are valid for a root route.
	return v1.Route{
		Receiver:       r.Receiver,
		GroupByStr:     r.GroupBy,
		GroupWait:      r.GroupWait,
		GroupInterval:  r.GroupInterval,
		RepeatInterval: r.RepeatInterval,
		Routes:         r.Routes,
		Provenance:     v1.Provenance(r.Provenance()),

		// These are deceptively necessary since they are normally generated during unmarshalling and assumed to be
		// present in upstream alertmanager code. We can't assume we'll be unmarshalling the route again, so we need to
		// set them here.
		GroupBy:    groupBy,
		GroupByAll: groupByAll,
	}
}

// ToGroupBy converts the given label strings to (groupByAll, []model.LabelName) where groupByAll is true if the input
// contains models.GroupByAll. This logic is in accordance with upstream Route.ValidateChild().
func ToGroupBy(groupByStr ...string) (groupByAll bool, groupBy []model.LabelName) {
	for _, l := range groupByStr {
		if l == models.GroupByAll {
			return true, nil
		} else {
			groupBy = append(groupBy, model.LabelName(l))
		}
	}
	return false, groupBy
}
