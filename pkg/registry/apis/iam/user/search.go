package user

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"

	"github.com/grafana/authlib/authz"
	authlib "github.com/grafana/authlib/types"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	genericapirequest "k8s.io/apiserver/pkg/endpoints/request"
	k8scommon "k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/registry/apis/iam/common"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/login"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/util/errhttp"
)

// accessControlCheck maps a legacy RBAC action name to a K8s-style check.
// The RBAC authz server translates Group/Resource/Verb through the mapper
// to resolve the underlying RBAC action.
type accessControlCheck struct {
	action   string // legacy RBAC action name returned to callers
	group    string
	resource string
	verb     string
	name     string // user UID of the resource being checked
}

// Checks are per user, so only verbs whose relation is defined on the authz
// model's "user" type may be listed here. That type defines get, update,
// delete, get_permissions and set_permissions; VerbCreate (org.users:add) is
// omitted because it has no per-object relation and is governed by the
// group_resource.
var userAccessControlChecks = []accessControlCheck{
	{action: "org.users:read", group: iamv0.GROUP, resource: "users", verb: utils.VerbList},
	{action: "org.users:remove", group: iamv0.GROUP, resource: "users", verb: utils.VerbDelete},
	{action: "org.users:write", group: iamv0.GROUP, resource: "users", verb: utils.VerbUpdate},
	{action: "users.permissions:read", group: iamv0.GROUP, resource: "users", verb: utils.VerbGetPermissions},
	{action: "users.roles:read", group: iamv0.GROUP, resource: "rolebindings", verb: utils.VerbList},
}

// AuthLabelProvider returns the most recent auth module per user, keyed by hit name (user UID).
type AuthLabelProvider interface {
	GetAuthModules(ctx context.Context, namespace string, hits []iamv0.GetSearchUsersUserHit) (map[string]string, error)
}

type loginStoreAuthLabels struct {
	store interface {
		GetUsersRecentlyUsedLabel(ctx context.Context, query login.GetUserLabelsQuery) (map[int64]string, error)
	}
}

// NewLoginStoreAuthLabels adapts a reader keyed by legacy user ID; hits without an internal ID are skipped.
func NewLoginStoreAuthLabels(store interface {
	GetUsersRecentlyUsedLabel(ctx context.Context, query login.GetUserLabelsQuery) (map[int64]string, error)
}) AuthLabelProvider {
	if store == nil {
		return nil
	}
	return loginStoreAuthLabels{store: store}
}

func (p loginStoreAuthLabels) GetAuthModules(ctx context.Context, _ string, hits []iamv0.GetSearchUsersUserHit) (map[string]string, error) {
	ids := make([]int64, 0, len(hits))
	for _, hit := range hits {
		if hit.InternalId > 0 {
			ids = append(ids, hit.InternalId)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	modules, err := p.store.GetUsersRecentlyUsedLabel(ctx, login.GetUserLabelsQuery{UserIDs: ids})
	if err != nil {
		return nil, err
	}
	result := make(map[string]string, len(modules))
	for _, hit := range hits {
		if module, ok := modules[hit.InternalId]; ok {
			result[hit.Name] = module
		}
	}
	return result, nil
}

type SearchHandler struct {
	log          log.Logger
	client       *dualwrite.Selector[SearchBackend]
	tracer       trace.Tracer
	accessClient authlib.AccessClient
	authLabel    AuthLabelProvider
}

func NewSearchHandler(tracer trace.Tracer, searchClient *dualwrite.Selector[SearchBackend], accessClient authlib.AccessClient, authLabels AuthLabelProvider) *SearchHandler {
	return &SearchHandler{
		client:       searchClient,
		log:          log.New("grafana-apiserver.users.search"),
		tracer:       tracer,
		accessClient: accessClient,
		authLabel:    authLabels,
	}
}

func (s *SearchHandler) GetAPIRoutes(_ map[string]k8scommon.OpenAPIDefinition) *builder.APIRoutes {
	// Reference the component schema, as the definitions are built without a ref resolver
	// and inlining one would drop the nested hit type.
	searchResults := spec.Schema{
		SchemaProps: spec.SchemaProps{
			Ref: spec.MustCreateRef("#/components/schemas/" + iamv0.GetSearchUsersResponse{}.OpenAPIModelName()),
		},
	}
	return &builder.APIRoutes{
		Namespace: []builder.APIRouteHandler{
			{
				Path: "searchUsers",
				Spec: &spec3.PathProps{
					Get: &spec3.Operation{
						OperationProps: spec3.OperationProps{
							Description: "User search",
							Tags:        []string{"Search"},
							OperationId: "getSearchUsers",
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
								{
									ParameterProps: spec3.ParameterProps{
										Name:     "query",
										In:       "query",
										Required: false,
										Schema:   spec.StringProperty(),
									},
								},
								{
									ParameterProps: spec3.ParameterProps{
										Name:        "limit",
										In:          "query",
										Description: "number of results to return",
										Example:     30,
										Required:    false,
										Schema:      spec.Int64Property(),
									},
								},
								{
									ParameterProps: spec3.ParameterProps{
										Name:        "page",
										In:          "query",
										Description: "page number (starting from 1)",
										Example:     1,
										Required:    false,
										Schema:      spec.Int64Property(),
									},
								},
								{
									ParameterProps: spec3.ParameterProps{
										Name:        "offset",
										In:          "query",
										Description: "number of results to skip",
										Example:     0,
										Required:    false,
										Schema:      spec.Int64Property(),
									},
								},
								{
									ParameterProps: spec3.ParameterProps{
										Name:        "accesscontrol",
										In:          "query",
										Description: "when true, includes access control metadata in the response",
										Required:    false,
										Schema:      spec.BoolProperty(),
									},
								},
								{
									ParameterProps: spec3.ParameterProps{
										Name:        "sort",
										In:          "query",
										Description: "sortable field",
										Example:     "",
										Examples: map[string]*spec3.Example{
											"": {
												ExampleProps: spec3.ExampleProps{
													Summary: "default sorting",
													Value:   "",
												},
											},
											"title": {
												ExampleProps: spec3.ExampleProps{
													Summary: "title ascending",
													Value:   "title",
												},
											},
											"-title": {
												ExampleProps: spec3.ExampleProps{
													Summary: "title descending",
													Value:   "-title",
												},
											},
											"lastSeenAt": {
												ExampleProps: spec3.ExampleProps{
													Summary: "last seen at ascending",
													Value:   "lastSeenAt",
												},
											},
											"-lastSeenAt": {
												ExampleProps: spec3.ExampleProps{
													Summary: "last seen at descending",
													Value:   "-lastSeenAt",
												},
											},
											"email": {
												ExampleProps: spec3.ExampleProps{
													Summary: "email ascending",
													Value:   "email",
												},
											},
											"-email": {
												ExampleProps: spec3.ExampleProps{
													Summary: "email descending",
													Value:   "-email",
												},
											},
											"login": {
												ExampleProps: spec3.ExampleProps{
													Summary: "login ascending",
													Value:   "login",
												},
											},
											"-login": {
												ExampleProps: spec3.ExampleProps{
													Summary: "login descending",
													Value:   "-login",
												},
											},
										},
										Required: false,
										Schema:   spec.StringProperty(),
									},
								},
							},
							Responses: &spec3.Responses{
								ResponsesProps: spec3.ResponsesProps{
									StatusCodeResponses: map[int]*spec3.Response{
										200: {
											ResponseProps: spec3.ResponseProps{
												Description: "OK",
												Content: map[string]*spec3.MediaType{
													"application/json": {
														MediaTypeProps: spec3.MediaTypeProps{
															Schema: &searchResults,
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
				Handler: s.DoSearch,
			},
		},
	}
}

func (s *SearchHandler) DoSearch(w http.ResponseWriter, r *http.Request) {
	ctx, span := s.tracer.Start(r.Context(), "user.search")
	defer span.End()

	queryParams, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		errhttp.Write(ctx, err, w)
		return
	}

	requester, err := identity.GetRequester(ctx)
	if err != nil {
		errhttp.Write(ctx, fmt.Errorf("no identity found for request: %w", err), w)
		return
	}

	limit, offset, err := parsePagination(queryParams)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	query := SearchQuery{
		Namespace: requestNamespace(ctx, requester),
		Query:     queryParams.Get("query"),
		Limit:     limit,
		Offset:    offset,
		Sort:      queryParams["sort"],
	}
	if !queryParams.Has("sort") {
		query.Sort = []string{"login"}
	}

	span.SetAttributes(attribute.Int64("limit", limit),
		attribute.Int64("offset", offset),
		attribute.String("query", query.Query))

	backend, err := s.client.Resolve(ctx)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "user search failed")
		errhttp.Write(ctx, err, w)
		return
	}
	result, err := backend.Search(ctx, query)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "user search failed")
		errhttp.Write(ctx, err, w)
		return
	}

	s.addAuthLabels(ctx, query.Namespace, result.Hits)

	if queryParams.Get("accesscontrol") == "true" && s.accessClient != nil {
		if err := s.stampAccessControl(ctx, requester, result.Hits); err != nil {
			span.RecordError(err)
			s.log.Warn("failed to get access control metadata", "error", err)
		}
	}

	s.write(w, result)
}

// parsePagination reads the limit and offset, falling back to defaults for out of range
// values like the legacy search. Only non-integers are rejected. Offset wins over page.
func parsePagination(params url.Values) (limit, offset int64, err error) {
	limit = common.DefaultListLimit
	if v := params.Get("limit"); v != "" {
		if limit, err = strconv.ParseInt(v, 10, 64); err != nil {
			return 0, 0, fmt.Errorf("invalid limit %q", v)
		}
	}
	if limit > common.MaxListLimit {
		return 0, 0, fmt.Errorf("limit parameter exceeds maximum of %d", common.MaxListLimit)
	}
	if limit < 1 {
		limit = common.DefaultListLimit
	}

	if v := params.Get("offset"); v != "" {
		if offset, err = strconv.ParseInt(v, 10, 64); err != nil {
			return 0, 0, fmt.Errorf("invalid offset %q", v)
		}
		return limit, max(offset, 0), nil
	}

	page := int64(1)
	if v := params.Get("page"); v != "" {
		if page, err = strconv.ParseInt(v, 10, 64); err != nil {
			return 0, 0, fmt.Errorf("invalid page %q", v)
		}
	}
	page = max(page, 1)
	if page-1 > math.MaxInt64/limit {
		return 0, 0, fmt.Errorf("page %d is out of range", page)
	}
	return limit, (page - 1) * limit, nil
}

// requestNamespace is the namespace the route is authorized against. Callers whose
// identity namespace is a wildcard do not carry the tenant's namespace themselves.
func requestNamespace(ctx context.Context, requester identity.Requester) string {
	if ns := genericapirequest.NamespaceValue(ctx); ns != "" {
		return ns
	}
	return requester.GetNamespace()
}

func (s *SearchHandler) stampAccessControl(ctx context.Context, requester identity.Requester, hits []iamv0.GetSearchUsersUserHit) error {
	namespace := requestNamespace(ctx, requester)

	items := func(yield func(accessControlCheck) bool) {
		for _, hit := range hits {
			for _, c := range userAccessControlChecks {
				c.name = hit.Name
				if !yield(c) {
					return
				}
			}
		}
	}

	extractFn := func(c accessControlCheck) authz.BatchCheckItem {
		return authz.BatchCheckItem{
			Verb:      c.verb,
			Group:     c.group,
			Resource:  c.resource,
			Namespace: namespace,
			Name:      c.name,
			// Folder is omitted: users are not folder-scoped resources.
			// TODO: set FreshnessTimestamp once we decide whether cached AC is acceptable here.
		}
	}

	acMap := make(map[string]map[string]bool, len(hits))
	for c, err := range authz.FilterAuthorized(ctx, s.accessClient, items, extractFn, authz.WithTracer(s.tracer)) {
		if err != nil {
			return fmt.Errorf("access control check failed: %w", err)
		}
		if acMap[c.name] == nil {
			acMap[c.name] = make(map[string]bool, len(userAccessControlChecks))
		}
		acMap[c.name][c.action] = true
	}

	for i := range hits {
		hits[i].AccessControl = acMap[hits[i].Name]
	}

	return nil
}

func (s *SearchHandler) addAuthLabels(ctx context.Context, namespace string, hits []iamv0.GetSearchUsersUserHit) {
	if s.authLabel == nil || len(hits) == 0 {
		return
	}

	modules, err := s.authLabel.GetAuthModules(ctx, namespace, hits)
	if err != nil {
		s.log.Warn("failed to get user auth labels", "error", err)
		return
	}

	for i := range hits {
		if module, ok := modules[hits[i].Name]; ok {
			hits[i].AuthLabels = []string{login.GetAuthProviderLabel(module)}
		}
	}
}

func (s *SearchHandler) write(w http.ResponseWriter, obj any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(obj); err != nil {
		s.log.Error("failed to encode JSON response", "error", err)
	}
}
