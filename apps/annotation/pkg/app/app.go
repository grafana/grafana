package app

import (
	"context"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-app-sdk/simple"
	"k8s.io/apimachinery/pkg/runtime/schema"

	annotationv0alpha1 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v0alpha1"
	annotationv1beta1 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v1beta1"
)

func New(cfg app.Config) (app.App, error) {
	simpleConfig := simple.AppConfig{
		Name:       "annotation",
		KubeConfig: cfg.KubeConfig,
		InformerConfig: simple.AppInformerConfig{
			InformerOptions: operator.InformerOptions{
				ErrorHandler: func(ctx context.Context, err error) {
					logging.FromContext(ctx).Error("Informer processing error", "error", err)
				},
			},
		},
		ManagedKinds: []simple.AppManagedKind{
			{Kind: annotationv0alpha1.AnnotationKind()},
			{Kind: annotationv1beta1.AnnotationKind()},
		},
	}

	// Add custom route handlers if provided in SpecificConfig.
	// The handlers are created/owned by the registry layer and passed in via
	// SpecificConfig to avoid the apps package depending on the registry.
	if cfg.SpecificConfig != nil {
		if annotationConfig, ok := cfg.SpecificConfig.(*AnnotationConfig); ok {
			routes := make(simple.AppVersionRouteHandlers)

			if annotationConfig.TagHandler != nil {
				routes[simple.AppVersionRoute{
					Namespaced: true,
					Path:       "tags",
					Method:     "GET",
				}] = annotationConfig.TagHandler
			}

			if annotationConfig.SearchHandler != nil {
				routes[simple.AppVersionRoute{
					Namespaced: true,
					Path:       "search",
					Method:     "GET",
				}] = annotationConfig.SearchHandler
			}

			if annotationConfig.GraphiteHandler != nil {
				routes[simple.AppVersionRoute{
					Namespaced: true,
					Path:       "graphite",
					Method:     "POST",
				}] = annotationConfig.GraphiteHandler
			}

			if len(routes) > 0 {
				simpleConfig.VersionedCustomRoutes = map[string]simple.AppVersionRouteHandlers{
					annotationv0alpha1.APIVersion: routes,
					annotationv1beta1.APIVersion:  routes,
				}
			}
		}
	}

	a, err := simple.NewApp(simpleConfig)
	if err != nil {
		return nil, err
	}

	err = a.ValidateManifest(cfg.ManifestData)
	if err != nil {
		return nil, err
	}

	return a, nil
}

func GetKinds() map[schema.GroupVersion][]resource.Kind {
	return map[schema.GroupVersion][]resource.Kind{
		annotationv0alpha1.GroupVersion: {annotationv0alpha1.AnnotationKind()},
		annotationv1beta1.GroupVersion:  {annotationv1beta1.AnnotationKind()},
	}
}
