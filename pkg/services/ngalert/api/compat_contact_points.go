package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	alertingModels "github.com/grafana/alerting/models"
	"github.com/grafana/alerting/receivers/schema"

	"github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
)

// ContactPointFromContactPointExport parses the database model of the contact point (group of integrations) where settings are represented in JSON,
// to strongly typed ContactPoint.
func ContactPointFromContactPointExport(rawContactPoint definitions.ContactPointExport) (definitions.ContactPoint, error) {
	contactPoint := definitions.ContactPoint{
		Name: rawContactPoint.Name,
	}
	var errs []error
	for _, rawIntegration := range rawContactPoint.Receivers {
		err := parseIntegration(&contactPoint, rawIntegration.Type, rawIntegration.DisableResolveMessage, json.RawMessage(rawIntegration.Settings))
		if err != nil {
			// accumulate errors to report all at once.
			errs = append(errs, fmt.Errorf("failed to parse %s integration (uid:%s): %w", rawIntegration.Type, rawIntegration.UID, err))
		}
	}
	return contactPoint, errors.Join(errs...)
}

// ContactPointToContactPointExport converts definitions.ContactPoint to alertingModels.ReceiverConfig.
// Legacy settings conversions stay local so the API models keep their normal JSON representation.
//
//nolint:gocyclo
func ContactPointToContactPointExport(cp definitions.ContactPoint) (alertingModels.ReceiverConfig, error) {
	contactPointsLength := len(cp.Alertmanager) + len(cp.Dingding) + len(cp.Discord) + len(cp.Email) +
		len(cp.Googlechat) + len(cp.Jira) + len(cp.Kafka) + len(cp.Line) + len(cp.Opsgenie) +
		len(cp.Pagerduty) + len(cp.OnCall) + len(cp.Pushover) + len(cp.Sensugo) +
		len(cp.Sns) + len(cp.Slack) + len(cp.Teams) + len(cp.Telegram) +
		len(cp.Threema) + len(cp.Victorops) + len(cp.Webhook) + len(cp.Wecom) +
		len(cp.Webex) + len(cp.Mqtt)

	integration := make([]*alertingModels.IntegrationConfig, 0, contactPointsLength)

	var errs []error
	for index := range cp.Alertmanager {
		i := &cp.Alertmanager[index]
		el, err := marshallIntegration("prometheus-alertmanager", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Dingding {
		i := &cp.Dingding[index]
		el, err := marshallIntegration("dingding", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Discord {
		i := &cp.Discord[index]
		el, err := marshallIntegration("discord", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Email {
		i := &cp.Email[index]
		el, err := marshallIntegration("email", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Googlechat {
		i := &cp.Googlechat[index]
		el, err := marshallIntegration("googlechat", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Jira {
		i := &cp.Jira[index]
		el, err := marshallIntegration("jira", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Kafka {
		i := &cp.Kafka[index]
		el, err := marshallIntegration("kafka", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Line {
		i := &cp.Line[index]
		el, err := marshallIntegration("line", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Mqtt {
		i := &cp.Mqtt[index]
		el, err := marshallIntegration("mqtt", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Opsgenie {
		i := &cp.Opsgenie[index]
		el, err := marshallIntegration("opsgenie", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Pagerduty {
		i := &cp.Pagerduty[index]
		el, err := marshallIntegration("pagerduty", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.OnCall {
		i := &cp.OnCall[index]
		el, err := marshallIntegration("oncall", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Pushover {
		i := &cp.Pushover[index]
		el, err := marshallIntegration("pushover", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Sensugo {
		i := &cp.Sensugo[index]
		el, err := marshallIntegration("sensugo", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Sns {
		i := &cp.Sns[index]
		el, err := marshallIntegration("sns", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Slack {
		i := &cp.Slack[index]
		el, err := marshallIntegration("slack", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Teams {
		i := &cp.Teams[index]
		el, err := marshallIntegration("teams", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Telegram {
		i := &cp.Telegram[index]
		el, err := marshallIntegration("telegram", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Threema {
		i := &cp.Threema[index]
		el, err := marshallIntegration("threema", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Victorops {
		i := &cp.Victorops[index]
		el, err := marshallIntegration("victorops", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Webhook {
		i := &cp.Webhook[index]
		el, err := marshallIntegration("webhook", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Wecom {
		i := &cp.Wecom[index]
		el, err := marshallIntegration("wecom", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}
	for index := range cp.Webex {
		i := &cp.Webex[index]
		el, err := marshallIntegration("webex", i, i.DisableResolveMessage)
		if err != nil {
			errs = append(errs, err)
		}
		integration = append(integration, el)
	}

	if len(errs) > 0 {
		return alertingModels.ReceiverConfig{}, errors.Join(errs...)
	}
	contactPoint := alertingModels.ReceiverConfig{
		Name:         cp.Name,
		Integrations: integration,
	}
	return contactPoint, nil
}

// marshallIntegration converts the API model integration to the storage model that contains settings in the JSON format.
// The secret fields are not encrypted.
func marshallIntegration(integrationType schema.IntegrationType, integration interface{}, disableResolveMessage *bool) (*alertingModels.IntegrationConfig, error) {
	data, err := marshalContactPointSettings(integration)
	if err != nil {
		return nil, fmt.Errorf("failed to marshall integration '%s' to JSON: %w", integrationType, err)
	}
	e := &alertingModels.IntegrationConfig{
		Type:     integrationType,
		Version:  schema.V1,
		Settings: data,
	}
	if disableResolveMessage != nil {
		e.DisableResolveMessage = *disableResolveMessage
	}
	return e, nil
}

//nolint:gocyclo
func parseIntegration(result *definitions.ContactPoint, receiverType string, disableResolveMessage bool, data json.RawMessage) error {
	var disable *bool
	if disableResolveMessage { // populate only if true
		disable = new(disableResolveMessage)
	}
	switch strings.ToLower(receiverType) {
	case "prometheus-alertmanager":
		return appendContactPointIntegration(data, &result.Alertmanager, definitions.AlertmanagerIntegration{DisableResolveMessage: disable})
	case "dingding":
		return appendContactPointIntegration(data, &result.Dingding, definitions.DingdingIntegration{DisableResolveMessage: disable})
	case "discord":
		return appendContactPointIntegration(data, &result.Discord, definitions.DiscordIntegration{DisableResolveMessage: disable})
	case "email":
		return appendContactPointIntegration(data, &result.Email, definitions.EmailIntegration{DisableResolveMessage: disable})
	case "googlechat":
		return appendContactPointIntegration(data, &result.Googlechat, definitions.GooglechatIntegration{DisableResolveMessage: disable})
	case "jira":
		return appendContactPointIntegration(data, &result.Jira, definitions.JiraIntegration{DisableResolveMessage: disable})
	case "kafka":
		return appendContactPointIntegration(data, &result.Kafka, definitions.KafkaIntegration{DisableResolveMessage: disable})
	case "line":
		return appendContactPointIntegration(data, &result.Line, definitions.LineIntegration{DisableResolveMessage: disable})
	case "mqtt":
		return appendContactPointIntegration(data, &result.Mqtt, definitions.MqttIntegration{DisableResolveMessage: disable})
	case "opsgenie":
		return appendContactPointIntegration(data, &result.Opsgenie, definitions.OpsgenieIntegration{DisableResolveMessage: disable})
	case "pagerduty":
		return appendContactPointIntegration(data, &result.Pagerduty, definitions.PagerdutyIntegration{DisableResolveMessage: disable})
	case "oncall":
		return appendContactPointIntegration(data, &result.OnCall, definitions.OnCallIntegration{DisableResolveMessage: disable})
	case "pushover":
		return appendContactPointIntegration(data, &result.Pushover, definitions.PushoverIntegration{DisableResolveMessage: disable})
	case "sensugo":
		return appendContactPointIntegration(data, &result.Sensugo, definitions.SensugoIntegration{DisableResolveMessage: disable})
	case "sns":
		return appendContactPointIntegration(data, &result.Sns, definitions.SnsIntegration{DisableResolveMessage: disable})
	case "slack":
		return appendContactPointIntegration(data, &result.Slack, definitions.SlackIntegration{DisableResolveMessage: disable})
	case "teams":
		return appendContactPointIntegration(data, &result.Teams, definitions.TeamsIntegration{DisableResolveMessage: disable})
	case "telegram":
		return appendContactPointIntegration(data, &result.Telegram, definitions.TelegramIntegration{DisableResolveMessage: disable})
	case "threema":
		return appendContactPointIntegration(data, &result.Threema, definitions.ThreemaIntegration{DisableResolveMessage: disable})
	case "victorops":
		return appendContactPointIntegration(data, &result.Victorops, definitions.VictoropsIntegration{DisableResolveMessage: disable})
	case "webhook":
		return appendContactPointIntegration(data, &result.Webhook, definitions.WebhookIntegration{DisableResolveMessage: disable})
	case "wecom":
		return appendContactPointIntegration(data, &result.Wecom, definitions.WecomIntegration{DisableResolveMessage: disable})
	case "webex":
		return appendContactPointIntegration(data, &result.Webex, definitions.WebexIntegration{DisableResolveMessage: disable})
	default:
		return fmt.Errorf("integration %s is not supported", receiverType)
	}
}

// Decode into the destination slice to avoid allocating a temporary integration.
// Failed decodes must not append a partial value or retain its settings.
func appendContactPointIntegration[T any](data []byte, destination *[]T, initial T) error {
	values := append(*destination, initial)
	index := len(values) - 1
	if err := unmarshalContactPointSettings(data, &values[index]); err != nil {
		var zero T
		values[index] = zero
		return err
	}
	*destination = values
	return nil
}
