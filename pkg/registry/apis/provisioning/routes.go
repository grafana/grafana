package provisioning

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"

	authlib "github.com/grafana/authlib/types"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	provisioningresources "github.com/grafana/grafana/apps/provisioning/pkg/resources"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/util/errhttp"
)

// TODO: Move the specific logic to the connector so that we don't have logic all over the place.
// GetAPIRoutes implements the direct HTTP handlers that bypass k8s
func (b *APIBuilder) GetAPIRoutes(gv schema.GroupVersion) *builder.APIRoutes {
	return namespaceRoutes(
		provisioning.ResourceStats{}.OpenAPIModelName(), b.handleStats,
		provisioning.RepositoryViewList{}.OpenAPIModelName(), b.handleSettings,
	)
}

// namespaceRoutes describes the stats and settings routes, which respond with the named models.
func namespaceRoutes(statsModel string, stats http.HandlerFunc, settingsModel string, settings http.HandlerFunc) *builder.APIRoutes {
	return &builder.APIRoutes{
		Namespace: []builder.APIRouteHandler{
			{
				Path: "stats",
				Spec: &spec3.PathProps{
					Get: &spec3.Operation{
						OperationProps: spec3.OperationProps{
							OperationId: "getResourceStats",                     // used for RTK client
							Tags:        []string{"Provisioning", "Repository"}, // includes stats for repositores and provisiong in general
							Description: "Get resource stats for this namespace",
							Parameters: []*spec3.Parameter{
								{
									ParameterProps: spec3.ParameterProps{
										Name:        "namespace",
										In:          "path",
										Required:    true,
										Example:     "default",
										Description: "workspace",
										Schema:      spec.StringProperty(),
									},
								},
							},
							Responses: &spec3.Responses{
								ResponsesProps: spec3.ResponsesProps{
									StatusCodeResponses: map[int]*spec3.Response{
										200: {
											ResponseProps: spec3.ResponseProps{
												Content: map[string]*spec3.MediaType{
													"application/json": {
														MediaTypeProps: spec3.MediaTypeProps{
															Schema: &spec.Schema{
																SchemaProps: spec.SchemaProps{
																	Ref: spec.MustCreateRef("#/components/schemas/" + statsModel),
																},
															},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
				Handler: WithTimeoutFunc(stats, 30*time.Second),
			},
			{
				Path: "settings",
				Spec: &spec3.PathProps{
					Get: &spec3.Operation{
						OperationProps: spec3.OperationProps{
							OperationId: "getFrontendSettings", // used for RTK client
							// includes stats for repositores and provisiong in general
							// This must include "Repository" so that the RTK client will invalidate when things are deleted
							Tags:        []string{"Provisioning", "Repository"},
							Description: "Get the frontend settings for this namespace",
							Parameters: []*spec3.Parameter{
								{
									ParameterProps: spec3.ParameterProps{
										Name:        "namespace",
										In:          "path",
										Required:    true,
										Example:     "default",
										Description: "workspace",
										Schema:      spec.StringProperty(),
									},
								},
							},
							Responses: &spec3.Responses{
								ResponsesProps: spec3.ResponsesProps{
									StatusCodeResponses: map[int]*spec3.Response{
										200: {
											ResponseProps: spec3.ResponseProps{
												Content: map[string]*spec3.MediaType{
													"application/json": {
														MediaTypeProps: spec3.MediaTypeProps{
															Schema: &spec.Schema{
																SchemaProps: spec.SchemaProps{
																	Ref: spec.MustCreateRef("#/components/schemas/" + settingsModel),
																},
															},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
				Handler: WithTimeoutFunc(settings, 30*time.Second),
			},
		},
	}
}

// routeConversion converts a v0alpha1 route response before it is encoded.
type routeConversion func(in runtime.Object) (runtime.Object, error)

func writeRouteResponse(ctx context.Context, w http.ResponseWriter, obj runtime.Object, convert routeConversion) {
	if convert != nil {
		var err error
		if obj, err = convert(obj); err != nil {
			errhttp.Write(ctx, err, w)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(obj)
}

func (b *APIBuilder) handleStats(w http.ResponseWriter, r *http.Request) {
	b.serveStats(w, r, nil)
}

func (b *APIBuilder) handleSettings(w http.ResponseWriter, r *http.Request) {
	b.serveSettings(w, r, nil)
}

// TODO: why didn't we create a connector as we did before or have a separate file?
func (b *APIBuilder) serveStats(w http.ResponseWriter, r *http.Request, convert routeConversion) {
	u, ok := authlib.AuthInfoFrom(r.Context())
	if !ok {
		w.WriteHeader(400)
		_, _ = w.Write([]byte("expected user"))
		return
	}
	// TODO: check if lister could list too many repositories or resources
	stats, err := b.namespaceStats.Stats(r.Context(), u.GetNamespace())
	if err := resource.StatusErrorFromGRPC(err); err != nil {
		errhttp.Write(r.Context(), err, w)
		return
	}
	writeRouteResponse(r.Context(), w, stats, convert)
}

// TODO: why didn't we create a connector as we did before or have a separate file?
// TODO: is there a better way to provide a filtered view of the repositories to the frontend?
func (b *APIBuilder) serveSettings(w http.ResponseWriter, r *http.Request, convert routeConversion) {
	ctx := r.Context()
	u, ok := authlib.AuthInfoFrom(ctx)
	if !ok {
		errhttp.Write(ctx, fmt.Errorf("expected user"), w)
		return
	}

	ns := u.GetNamespace()
	ctx, _, err := identity.WithProvisioningIdentity(ctx, ns)
	if err != nil {
		errhttp.Write(ctx, err, w)
		return
	}
	ctx = request.WithNamespace(ctx, ns)

	// TODO: check if lister could list too many repositories or resources
	all, err := b.repoLister.List(ctx)
	if err != nil {
		errhttp.Write(ctx, err, w)
		return
	}

	quotaStatus, err := b.quotaGetter.GetQuotaStatus(ctx, ns)
	if err != nil {
		errhttp.Write(ctx, fmt.Errorf("failed to get quota status: %w", err), w)
		return
	}

	// A collection is reported as its own group, not expanded: that is the group the index counts
	// its members under, so it is what the frontend matches stats and list rows against, and it
	// keeps one entry per configured kind rather than one per installed member.
	supportedResources := b.supportedResourceProvider.Get()
	availableResources := make([]provisioning.SupportedResource, 0, len(supportedResources))
	for _, r := range supportedResources {
		availableResources = append(availableResources, provisioning.SupportedResource{
			Group:    provisioningresources.CollectionGroup(r.Group),
			Kind:     r.Kind,
			Disabled: !r.IsActive(),
		})
	}

	settings := &provisioning.RepositoryViewList{
		Items:                    make([]provisioning.RepositoryView, len(all)),
		AllowedTargets:           b.allowedTargets,
		AvailableRepositoryTypes: b.repoFactory.Types(),
		AvailableConnectionTypes: b.connectionFactory.Types(),
		AvailableResources:       availableResources,
		AllowImageRendering:      b.allowImageRendering,
		FolderCountsEnabled:      b.folderCountsEnabled,
		MaxRepositories:          quotaStatus.MaxRepositories,
	}

	for i, val := range all {
		branch := val.Branch()
		url := val.URL()
		path := val.Path()

		settings.Items[i] = provisioning.RepositoryView{
			Name:          val.Name,
			Title:         val.Spec.Title,
			Type:          val.Spec.Type,
			Target:        val.Spec.Sync.Target,
			Branch:        branch,
			URL:           url,
			Path:          path,
			Workflows:     val.Spec.Workflows,
			Commit:        val.Spec.Commit,
			BranchOptions: val.Spec.Branch,
			PullRequest:   val.Spec.PullRequest,
		}
	}
	writeRouteResponse(ctx, w, settings, convert)
}
