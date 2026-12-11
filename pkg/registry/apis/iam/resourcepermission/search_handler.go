package resourcepermission

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gorilla/mux"
	"github.com/grafana/authlib/types"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apiserver/pkg/endpoints/request"
	common "k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	iamauthorizer "github.com/grafana/grafana/pkg/registry/apis/iam/authorizer"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/util/errhttp"
)

// Query parameter names for GET .../resourcepermissions/search.
const (
	SearchParamUserUID           = "userUID"
	SearchParamServiceAccountUID = "serviceAccountUID"
	SearchParamTeamUID           = "teamUID"
	SearchParamBasicRole         = "basicRole"
)

// searchParamKinds maps each subject query parameter to the kind of subject it matches.
var searchParamKinds = []struct {
	param string
	kind  iamv0.ResourcePermissionSpecPermissionKind
}{
	{SearchParamUserUID, iamv0.ResourcePermissionSpecPermissionKindUser},
	{SearchParamServiceAccountUID, iamv0.ResourcePermissionSpecPermissionKindServiceAccount},
	{SearchParamTeamUID, iamv0.ResourcePermissionSpecPermissionKindTeam},
	{SearchParamBasicRole, iamv0.ResourcePermissionSpecPermissionKindBasicRole},
}

// SearchBackendResolver returns the backend to search for a request. A dualwrite.Selector
// implements it, picking legacy SQL or unified storage from the storage mode.
type SearchBackendResolver interface {
	Resolve(ctx context.Context) (SearchBackend, error)
}

// legacyOnly always resolves to the legacy SQL backend.
type legacyOnly struct{ backend SearchBackend }

func (l legacyOnly) Resolve(context.Context) (SearchBackend, error) { return l.backend, nil }

// ResourcePermissionsSearchHandler serves GET /apis/iam.grafana.app/v0alpha1/namespaces/{namespace}/resourcepermissions/search.
// It returns direct resource permissions for a user, team, or basic role, from the storage the storage mode reads.
// Permissions are only returned if the user has get_permissions on the target resource OR users.permissions:read.
type ResourcePermissionsSearchHandler struct {
	backends   SearchBackendResolver
	mappers    *MappersRegistry
	authorizer *iamauthorizer.ResourcePermissionsAuthorizer
}

// NewResourcePermissionsSearchHandler creates a handler that searches the legacy SQL backend, which may be nil.
// SetBackends makes it follow the storage mode instead.
// authorizer filters the results by get_permissions on each target resource.
func NewResourcePermissionsSearchHandler(legacy *ResourcePermSqlBackend, mappers *MappersRegistry, authorizer *iamauthorizer.ResourcePermissionsAuthorizer) *ResourcePermissionsSearchHandler {
	h := &ResourcePermissionsSearchHandler{backends: legacyOnly{}, mappers: mappers, authorizer: authorizer}
	if legacy != nil {
		h.backends = legacyOnly{backend: legacy}
	}
	return h
}

// SetBackends sets how the handler picks its backend for each request.
func (h *ResourcePermissionsSearchHandler) SetBackends(backends SearchBackendResolver) {
	h.backends = backends
}

// GetAPIRoutes returns the route for resourcepermissions/search so the path is
// /apis/iam.grafana.app/v0alpha1/namespaces/{namespace}/resourcepermissions/search.
func (h *ResourcePermissionsSearchHandler) GetAPIRoutes(defs map[string]common.OpenAPIDefinition) *builder.APIRoutes {
	if h == nil {
		return &builder.APIRoutes{}
	}
	var responseSchema spec.Schema
	if def, ok := defs["github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1.PermissionsSearchResult"]; ok && def.Schema.Ref.String() != "" {
		responseSchema = spec.Schema{SchemaProps: spec.SchemaProps{Ref: def.Schema.Ref}}
	} else {
		responseSchema = spec.Schema{SchemaProps: spec.SchemaProps{Type: []string{"object"}}}
	}
	return &builder.APIRoutes{
		Namespace: []builder.APIRouteHandler{
			{
				Path: "resourcepermissions/search",
				Spec: &spec3.PathProps{
					Get: &spec3.Operation{
						OperationProps: spec3.OperationProps{
							OperationId: "searchResourcePermissions",
							Tags:        []string{"ResourcePermission"},
							Description: "Search direct resource permissions by subject. Returns permissions for the given user, team, or basic role.",
							Parameters: []*spec3.Parameter{
								{
									ParameterProps: spec3.ParameterProps{
										Name:        "namespace",
										In:          "path",
										Required:    true,
										Description: "Namespace (org scope)",
										Schema:      spec.StringProperty(),
									},
								},
								{
									ParameterProps: spec3.ParameterProps{
										Name:        SearchParamUserUID,
										In:          "query",
										Required:    false,
										Description: "User UID to list direct resource permissions for",
										Schema:      spec.StringProperty(),
									},
								},
								{
									ParameterProps: spec3.ParameterProps{
										Name:        SearchParamServiceAccountUID,
										In:          "query",
										Required:    false,
										Description: "Service account UID to list direct resource permissions for",
										Schema:      spec.StringProperty(),
									},
								},
								{
									ParameterProps: spec3.ParameterProps{
										Name:        SearchParamTeamUID,
										In:          "query",
										Required:    false,
										Description: "Team UID to list direct resource permissions for",
										Schema:      spec.StringProperty(),
									},
								},
								{
									ParameterProps: spec3.ParameterProps{
										Name:        SearchParamBasicRole,
										In:          "query",
										Required:    false,
										Description: "Basic org role to list direct resource permissions for (e.g. Viewer, Editor, Admin)",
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
															Schema: &responseSchema,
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
				Handler: h.DoSearch,
			},
		},
	}
}

// DoSearch handles GET .../namespaces/{namespace}/resourcepermissions/search
// Accepted query params (exactly one required); each matches only subjects of its kind:
//   - userUID: user UID to search direct permissions for
//   - serviceAccountUID: service account UID
//   - teamUID: team UID
//   - basicRole: basic org role name (e.g. Viewer, Editor, Admin)
//
// Authorization: same as Get/List — only returns permissions for resources the caller has get_permissions on, unless the user has users.permissions:read.
func (h *ResourcePermissionsSearchHandler) DoSearch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if h.authorizer == nil || h.mappers == nil {
		errhttp.Write(ctx, errors.New("authorizer and mappers are required"), w)
		return
	}
	_, ok := types.AuthInfoFrom(ctx)
	if !ok {
		errhttp.Write(ctx, apierrors.NewUnauthorized("unauthenticated"), w)
		return
	}
	vars := mux.Vars(r)
	namespace := vars["namespace"]
	if namespace == "" {
		errhttp.Write(ctx, errutil.BadRequest("resourcepermission.search.namespaceRequired").Errorf("namespace is required"), w)
		return
	}
	ctx = request.WithNamespace(ctx, namespace)

	q := r.URL.Query()
	var subject Subject
	providedSubjects := 0
	for _, p := range searchParamKinds {
		name := q.Get(p.param)
		if name == "" {
			continue
		}
		providedSubjects++
		subject = Subject{Kind: p.kind, Name: name}
	}
	if providedSubjects == 0 {
		errhttp.Write(ctx, errutil.BadRequest("resourcepermission.search.subjectRequired").Errorf("exactly one of userUID, serviceAccountUID, teamUID, or basicRole query parameters is required"), w)
		return
	}
	if providedSubjects > 1 {
		errhttp.Write(ctx, errutil.BadRequest("resourcepermission.search.multipleSubjects").Errorf("only one of userUID, serviceAccountUID, teamUID, or basicRole query parameters may be provided"), w)
		return
	}

	// Resolve per request: a migration can change the storage mode at runtime.
	backend, err := h.backends.Resolve(ctx)
	if err != nil {
		errhttp.Write(ctx, err, w)
		return
	}
	if backend == nil {
		errhttp.Write(ctx, errors.New("search is not available for the current resourcepermissions storage"), w)
		return
	}
	permissions, err := backend.ListDirectPermissionsForSubject(ctx, namespace, subject)
	if err != nil {
		errhttp.Write(ctx, err, w)
		return
	}
	permissions = filterPermissionsByGet(ctx, namespace, permissions, h.mappers, h.authorizer)
	result := &iamv0.PermissionsSearchResult{
		Permissions: permissions,
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

// filterPermissionsByGet returns only permissions for which the caller has get_permissions on the target resource.
func filterPermissionsByGet(
	ctx context.Context,
	namespace string,
	perms []iamv0.PermissionSpec,
	mappers *MappersRegistry,
	authorizer *iamauthorizer.ResourcePermissionsAuthorizer,
) []iamv0.PermissionSpec {
	if mappers == nil || authorizer == nil || len(perms) == 0 {
		return []iamv0.PermissionSpec{}
	}
	authInfo, ok := types.AuthInfoFrom(ctx)
	if !ok {
		return nil
	}
	filtered, err := iamauthorizer.CanViewTargets(authorizer, ctx, authInfo, perms, func(i int) (string, string, string, string, bool) {
		grn, err := mappers.ParseScope(perms[i].Scope)
		if err != nil {
			return "", "", "", "", false
		}
		return namespace, grn.Group, grn.Resource, grn.Name, true
	})
	if err != nil {
		return nil
	}
	return filtered
}
