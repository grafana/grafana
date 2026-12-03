package pluginroute

import (
	restful "github.com/emicklei/go-restful/v3"
	"k8s.io/kube-openapi/pkg/builder"
	"k8s.io/kube-openapi/pkg/cached"
	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/common/restfuladapter"
	"k8s.io/kube-openapi/pkg/handler"
	"k8s.io/kube-openapi/pkg/validation/spec"
)

// installLazyOpenAPIV2 must run after all routes have been installed and before
// serving requests. The routes and config remain immutable for this handler's lifetime.
// The router only exposes v3, so defer its unused v2 document until called directly.
func installLazyOpenAPIV2(container *restful.Container, target common.PathHandler, config *common.Config) {
	webServices := container.RegisteredWebServices()
	// Generation is deterministic, so cache failures too. The upstream service
	// logs the error and returns 503; replacing the group handler permits a retry.
	document := cached.Once(cached.Func(func() (*spec.Swagger, string, error) {
		doc, err := builder.BuildOpenAPISpecFromRoutes(restfuladapter.AdaptWebServices(webServices), config)
		if err != nil {
			return nil, "", err
		}
		doc.Definitions = handler.PruneDefaults(doc.Definitions)
		return doc, "static", nil
	}))
	handler.NewOpenAPIServiceLazy(document).RegisterOpenAPIVersionedService("/openapi/v2", target)
}
