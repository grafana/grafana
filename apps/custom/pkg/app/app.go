package app

import (
	"context"
	"fmt"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana-app-sdk/simple"
	"k8s.io/klog/v2"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
)

// Config is the app's specific config.
type Config struct {
	// Store reads the stored definitions for admission. Required.
	Store Store
	// Caller identifies who writes a definition, for the rule that only a
	// CustomAPI's plugin writes it and its kinds and routes. Required.
	Caller func(context.Context) Caller
}

// New builds the custom.grafana.app app, which stores the CustomAPI,
// CustomKind, CustomPath and CustomComponents objects that declare runtime API groups. The router serves it,
// and builds the runtime groups from these objects with manifests.Build.
func New(cfg app.Config) (app.App, error) {
	specific, ok := cfg.SpecificConfig.(*Config)
	if !ok || specific == nil || specific.Store == nil || specific.Caller == nil {
		return nil, fmt.Errorf("custom.grafana.app needs a definitions store and a caller")
	}
	v := &validator{store: specific.Store, caller: specific.Caller}

	a, err := simple.NewApp(simple.AppConfig{
		Name:       "custom",
		KubeConfig: cfg.KubeConfig,
		InformerConfig: simple.AppInformerConfig{
			InformerOptions: operator.InformerOptions{
				ErrorHandler: func(ctx context.Context, err error) {
					klog.ErrorS(err, "Informer processing error")
				},
			},
		},
		ManagedKinds: []simple.AppManagedKind{
			{
				Kind:      customv0alpha1.CustomAPIKind(),
				Validator: &simple.Validator{ValidateFunc: v.validateCustomAPI},
			},
			{
				Kind:      customv0alpha1.CustomKindKind(),
				Validator: &simple.Validator{ValidateFunc: v.validateCustomKind},
			},
			{
				Kind:      customv0alpha1.CustomComponentsKind(),
				Validator: &simple.Validator{ValidateFunc: v.validateCustomComponents},
			},
			{
				Kind:      customv0alpha1.CustomPathKind(),
				Validator: &simple.Validator{ValidateFunc: v.validateCustomPath},
			},
		},
	})
	if err != nil {
		return nil, err
	}
	if err := a.ValidateManifest(cfg.ManifestData); err != nil {
		return nil, err
	}
	return a, nil
}
