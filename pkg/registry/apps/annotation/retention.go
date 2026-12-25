package annotation

import (
	"context"
	"fmt"

	"gopkg.in/ini.v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/setting"
)

// RetentionSettings are a tenant's annotation retention limits.
type RetentionSettings struct {
	API       setting.AnnotationCleanupSettings
	Dashboard setting.AnnotationCleanupSettings
}

// MaxCount is the total maximum number of annotations a namespace can have, summing the API and Dashboard limits.
// Both the API and Dashboard limits must be positive for the total limit to apply.
func (s RetentionSettings) MaxCount() int64 {
	if s.API.MaxCount <= 0 || s.Dashboard.MaxCount <= 0 {
		return 0
	}
	return s.API.MaxCount + s.Dashboard.MaxCount
}

// RetentionSettingsProvider resolves a namespace's retention settings: from INI in ST,
// from the settings service in MT.
type RetentionSettingsProvider interface {
	GetRetentionSettings(ctx context.Context, namespace string) (RetentionSettings, error)
}

type staticRetentionProvider struct {
	settings RetentionSettings
}

// NewStaticRetentionProvider returns the same settings for every namespace.
func NewStaticRetentionProvider(settings RetentionSettings) RetentionSettingsProvider {
	return staticRetentionProvider{settings: settings}
}

func (p staticRetentionProvider) GetRetentionSettings(context.Context, string) (RetentionSettings, error) {
	return p.settings, nil
}

// SettingsLister is the subset of the settings service client (pkg/services/setting) this package uses.
type SettingsLister interface {
	ListAsIni(ctx context.Context, selector metav1.LabelSelector) (*ini.File, error)
}

type settingsServiceRetentionProvider struct {
	settings SettingsLister
}

// NewSettingsServiceRetentionProvider reads each namespace's settings from the settings service.
func NewSettingsServiceRetentionProvider(settings SettingsLister) RetentionSettingsProvider {
	return settingsServiceRetentionProvider{settings: settings}
}

var retentionSettingsSelector = metav1.LabelSelector{
	MatchExpressions: []metav1.LabelSelectorRequirement{{
		Key:      "section",
		Operator: metav1.LabelSelectorOpIn,
		Values:   []string{"annotations.api", "annotations.dashboard"},
	}},
}

func (p settingsServiceRetentionProvider) GetRetentionSettings(ctx context.Context, namespace string) (RetentionSettings, error) {
	file, err := p.settings.ListAsIni(request.WithNamespace(ctx, namespace), retentionSettingsSelector)
	if err != nil {
		return RetentionSettings{}, fmt.Errorf("list retention settings for %s: %w", namespace, err)
	}
	return retentionSettingsFromIni(file), nil
}

func retentionSettingsFromIni(file *ini.File) RetentionSettings {
	if file == nil {
		return RetentionSettings{}
	}
	return RetentionSettings{
		API:       setting.NewAnnotationCleanupSettings(file.Section("annotations.api"), "max_age"),
		Dashboard: setting.NewAnnotationCleanupSettings(file.Section("annotations.dashboard"), "max_age"),
	}
}
