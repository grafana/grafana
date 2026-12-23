package notifier

import (
	"context"
	"strconv"

	"github.com/go-kit/log"
	"github.com/grafana/alerting/definition"
	alertingModels "github.com/grafana/alerting/models"
	alertingNotify "github.com/grafana/alerting/notify"
	"github.com/grafana/alerting/templates"
	amv2 "github.com/prometheus/alertmanager/api/v2/models"
	prometheusModel "github.com/prometheus/common/model"

	apimodels "github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
)

type TestTemplatesResults = alertingNotify.TestTemplatesResults

var (
	DefaultLabels = map[string]string{
		prometheusModel.AlertNameLabel:  `TestAlert`,
		alertingModels.FolderTitleLabel: `Test Folder`,
	}
	DefaultAnnotations = map[string]string{
		alertingModels.ValuesAnnotation:       `{"B":22,"C":1}`,
		alertingModels.ValueStringAnnotation:  `[ var='B' labels={__name__=go_threads, instance=host.docker.internal:3000, job=grafana} type='reduce' value=22 ], [ var='C' labels={__name__=go_threads, instance=host.docker.internal:3000, job=grafana} type='threshold' value=1 ]`,
		alertingModels.OrgIDAnnotation:        `1`,
		alertingModels.DashboardUIDAnnotation: `dashboard_uid`,
		alertingModels.PanelIDAnnotation:      `1`,
	}
)

// TestTemplate tests the given template string against the given alerts. Existing templates are used to provide context for the test.
// If an existing template of the same filename as the one being tested is found, it will not be used as context.
func (am *alertmanager) TestTemplate(ctx context.Context, c apimodels.TestTemplatesConfigBodyParams) (*TestTemplatesResults, error) {
	for _, alert := range c.Alerts {
		AddDefaultLabelsAndAnnotations(alert)
	}

	kind := templates.GrafanaKind
	if c.Kind == definition.MimirTemplateKind {
		kind = templates.MimirKind
	}

	return am.Base.TestTemplate(ctx, alertingNotify.TestTemplatesConfigBodyParams{
		Alerts:   c.Alerts,
		Template: c.Template,
		Name:     c.Name,
		Kind:     kind,
	})
}

// AddDefaultLabelsAndAnnotations is a slimmed down version of state.StateToPostableAlert and state.GetRuleExtraLabels using default values.
func AddDefaultLabelsAndAnnotations(alert *amv2.PostableAlert) {
	if alert.Labels == nil {
		alert.Labels = make(map[string]string)
	}
	for k, v := range DefaultLabels {
		if _, ok := alert.Labels[k]; !ok {
			alert.Labels[k] = v
		}
	}

	if alert.Annotations == nil {
		alert.Annotations = make(map[string]string)
	}
	for k, v := range DefaultAnnotations {
		if _, ok := alert.Annotations[k]; !ok {
			alert.Annotations[k] = v
		}
	}
}

// NewExternalURLRenderer returns a function that renders a template with the given templates as context and
// returns the messages of the double-slash warnings after ExternalURL. It does not use the templates loaded
// in the org's alertmanager, so it can check a config revision that has not been applied yet.
func NewExternalURLRenderer(appURL, appVersion string) func(ctx context.Context, orgID int64, name string, tmpls []v1.TemplateGroup) ([]string, error) {
	logger := log.NewNopLogger()
	return func(ctx context.Context, orgID int64, name string, tmpls []v1.TemplateGroup) ([]string, error) {
		var content string
		others := make([]v1.TemplateGroup, 0, len(tmpls))
		for _, t := range tmpls {
			if t.Title == name {
				content = t.Content
				continue
			}
			others = append(others, t)
		}
		cfg, err := templates.NewConfig(strconv.FormatInt(orgID, 10), appURL, appVersion, templates.DefaultLimits)
		if err != nil {
			return nil, err
		}
		factory, err := templates.NewFactory(ModelToTemplateDefinitions(others), cfg, logger)
		if err != nil {
			return nil, err
		}
		alert := &amv2.PostableAlert{Alert: amv2.Alert{Labels: amv2.LabelSet{}}}
		AddDefaultLabelsAndAnnotations(alert)
		res, err := alertingNotify.TestTemplate(ctx, alertingNotify.TestTemplatesConfigBodyParams{
			Alerts:   []*amv2.PostableAlert{alert},
			Template: content,
			Name:     name,
			Kind:     templates.GrafanaKind,
		}, factory, logger)
		if err != nil {
			return nil, err
		}
		warnings := make([]string, 0, len(res.Warnings))
		for _, w := range res.Warnings {
			warnings = append(warnings, w.Message)
		}
		return warnings, nil
	}
}
