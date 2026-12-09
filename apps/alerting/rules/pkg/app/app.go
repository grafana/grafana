package app

import (
	"context"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/k8s"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-app-sdk/simple"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v0alpha1"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/app/alertrule"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/app/config"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/app/recordingrule"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/app/rulesequence"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/app/validation"
)

func New(cfg app.Config) (app.App, error) {
	managedKinds := make([]simple.AppManagedKind, 0)
	runtimeCfg, ok := cfg.SpecificConfig.(config.RuntimeConfig)
	if !ok {
		return nil, config.ErrInvalidRuntimeConfig
	}
	clients := k8s.NewClientRegistry(cfg.KubeConfig, k8s.DefaultClientConfig())

	for _, kinds := range apis.GetKinds() {
		for _, kind := range kinds {
			validator, err := buildKindValidator(kind, runtimeCfg, cfg.ManifestData)
			if err != nil {
				return nil, err
			}
			managedKind := simple.AppManagedKind{
				Kind: kind,
			}
			// Assign the validator/mutator only when non-nil: these builders return
			// concrete pointer types, so assigning a nil result straight into the
			// KindValidator/KindMutator interface fields would yield a non-nil
			// interface holding a nil pointer. ValidateManifest would then reject a
			// validation-only kind (e.g. Config, which has no mutator) as "has a
			// mutator" and fail app init.
			if validator != nil {
				managedKind.Validator = validator
			}
			if mutator := buildKindMutator(kind, runtimeCfg); mutator != nil {
				managedKind.Mutator = mutator
			}
			if isFinalizerCleanupKind(kind) {
				seqClient, err := clients.ClientFor(kind)
				if err != nil {
					return nil, err
				}
				managedKind.Watcher = rulesequence.NewFinalizerCleanup(seqClient)
				managedKind.ReconcileOptions = simple.BasicReconcileOptions{
					UsePlain:  true,
					Namespace: runtimeCfg.WatchNamespace,
				}
			}
			managedKinds = append(managedKinds, managedKind)
		}
	}

	converter := ruleConverter{}
	c := simple.AppConfig{
		Name:       "alerting.rules",
		KubeConfig: cfg.KubeConfig,
		Converters: map[schema.GroupKind]simple.Converter{
			v1beta1.AlertRuleKind().GroupVersionKind().GroupKind():     converter,
			v1beta1.RecordingRuleKind().GroupVersionKind().GroupKind(): converter,
			v1beta1.RuleSequenceKind().GroupVersionKind().GroupKind():  converter,
		},
		InformerConfig: simple.AppInformerConfig{
			InformerOptions: operator.InformerOptions{
				ErrorHandler: func(ctx context.Context, err error) {
					logging.DefaultLogger.With("error", err).Error("Informer processing error")
				},
			},
		},
		ManagedKinds:          managedKinds,
		VersionedCustomRoutes: buildSearchRoutes(runtimeCfg),
	}

	a, err := simple.NewApp(c)
	if err != nil {
		return nil, err
	}

	err = a.ValidateManifest(cfg.ManifestData)
	if err != nil {
		return nil, err
	}

	return a, nil
}

// The rule search routes. The apiserver parses each as a request on a resource
// with this name, which the rules authorizer relies on to require list on the
// rule kind it searches.
const (
	SearchAlertRulesResource     = "searchAlertRules"
	SearchRecordingRulesResource = "searchRecordingRules"
)

// buildSearchRoutes wires the per-kind rule search handlers
// (provided by the registry) to their namespaced routes. A route
// is skipped when its handler is unset, so manifest validation without a
// backing instance does not register a nil handler.
func buildSearchRoutes(cfg config.RuntimeConfig) map[string]simple.AppVersionRouteHandlers {
	handlers := simple.AppVersionRouteHandlers{}
	for path, handler := range map[string]simple.AppCustomRouteHandler{
		"/" + SearchAlertRulesResource:     cfg.SearchAlertRulesHandler,
		"/" + SearchRecordingRulesResource: cfg.SearchRecordingRulesHandler,
	} {
		if handler == nil {
			continue
		}
		handlers[simple.AppVersionRoute{Namespaced: true, Path: path, Method: simple.AppCustomRouteMethodPost}] = handler
	}
	if len(handlers) == 0 {
		return nil
	}
	return map[string]simple.AppVersionRouteHandlers{"v0alpha1": handlers}
}

// buildKindValidator types admission on the hub version, converting objects the
// apiserver hands over in the request version. The object is checked against
// the hub version's schema for the same reason.
func buildKindValidator(kind resource.Kind, cfg config.RuntimeConfig, md app.ManifestData) (*simple.Validator, error) {
	switch kind.Kind() {
	case "AlertRule":
		return validation.NewBuilder[*v1beta1.AlertRule]().
			WithOpenAPIValidation(md, v1beta1.AlertRuleKind().GroupVersionKind()).
			OnWrite(alertrule.ValidateWrite(cfg)).
			OnDelete(alertrule.ValidateDelete(cfg)).
			Build()
	case "RecordingRule":
		return validation.NewBuilder[*v1beta1.RecordingRule]().
			WithOpenAPIValidation(md, v1beta1.RecordingRuleKind().GroupVersionKind()).
			OnWrite(recordingrule.ValidateWrite(cfg)).
			OnDelete(recordingrule.ValidateDelete(cfg)).
			Build()
	case "RuleSequence":
		return validation.NewBuilder[*v1beta1.RuleSequence]().
			WithOpenAPIValidation(md, v1beta1.RuleSequenceKind().GroupVersionKind()).
			OnWrite(rulesequence.ValidateWrite(cfg)).
			Build()
	case "Config":
		return validation.NewBuilder[*v0alpha1.Config]().
			WithOpenAPIValidation(md, v0alpha1.ConfigKind().GroupVersionKind()).
			OnWrite(config.ValidateConfigWrite(cfg)).
			Build()
	}
	return nil, nil
}

// isFinalizerCleanupKind selects the one RuleSequence version that runs the
// finalizer cleanup watcher. Every served version lists the same objects, so a
// second informer would only repeat the work.
func isFinalizerCleanupKind(kind resource.Kind) bool {
	return kind.Kind() == v1beta1.RuleSequenceKind().Kind() && kind.Version() == v1beta1.APIVersion
}

func buildKindMutator(kind resource.Kind, cfg config.RuntimeConfig) *simple.Mutator {
	switch kind.Kind() {
	case "AlertRule":
		return alertrule.NewMutator(cfg)
	case "RecordingRule":
		return recordingrule.NewMutator(cfg)
	case "RuleSequence":
		return rulesequence.NewMutator(cfg)
	}
	return nil
}
