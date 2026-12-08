package user

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/grafana/authlib/authz"
	authlib "github.com/grafana/authlib/types"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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

// Only verbs whose relation is defined on the authz model's "user" type may be
// checked here. A check for a relation the type lacks fails the whole batch
// (e.g. "relation 'user#create' not found"), blanking out all access control
// metadata. The "user" type defines only get/update/delete, so VerbCreate
// (org.users:add) and VerbGetPermissions (users.permissions:read) are omitted.
var userAccessControlChecks = []accessControlCheck{
	{action: "org.users:read", group: iamv0.GROUP, resource: "users", verb: utils.VerbList},
	{action: "org.users:remove", group: iamv0.GROUP, resource: "users", verb: utils.VerbDelete},
	{action: "org.users:write", group: iamv0.GROUP, resource: "users", verb: utils.VerbUpdate},
	{action: "users.roles:read", group: iamv0.GROUP, resource: "rolebindings", verb: utils.VerbList},
}

// AuthLabelProvider resolves the most recently used auth module per user.
type AuthLabelProvider interface {
	GetUsersRecentlyUsedLabel(ctx context.Context, query login.GetUserLabelsQuery) (map[int64]string, error)
}

type SearchHandler struct {
	log          log.Logger
	client       *dualwrite.Selector[SearchBackend]
	tracer       trace.Tracer
	accessClient authlib.AccessClient
	authLabel    AuthLabelProvider
	// filterByReadScope drops hits the caller cannot read, like the user list does.
	filterByReadScope bool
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

// FilterByReadScope makes the handler drop hits the caller has no users read access to.
// Backends that cannot apply per-user permissions themselves need it.
func (s *SearchHandler) FilterByReadScope() *SearchHandler {
	s.filterByReadScope = true
	return s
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

	limit := common.DefaultListLimit
	offset := 0
	page := 1
	if queryParams.Has("limit") {
		limit, _ = strconv.Atoi(queryParams.Get("limit"))
	}
	if queryParams.Has("offset") {
		offset, _ = strconv.Atoi(queryParams.Get("offset"))
		if offset > 0 && limit > 0 {
			page = (offset / limit) + 1
		}
	} else if queryParams.Has("page") {
		page, _ = strconv.Atoi(queryParams.Get("page"))
		offset = (page - 1) * limit
	}

	if limit > common.MaxListLimit {
		http.Error(w, fmt.Sprintf("limit parameter exceeds maximum of %d", common.MaxListLimit), http.StatusBadRequest)
		return
	}

	if limit < 1 {
		limit = common.DefaultListLimit
	}

	query := SearchQuery{
		Namespace: requestNamespace(ctx, requester),
		Query:     queryParams.Get("query"),
		Limit:     int64(limit),
		Page:      int64(page),
		Offset:    int64(offset),
		Sort:      queryParams["sort"],
	}
	if !queryParams.Has("sort") {
		query.Sort = []string{"login"}
	}

	span.SetAttributes(attribute.Int("limit", limit),
		attribute.Int("page", page),
		attribute.Int("offset", offset),
		attribute.String("query", query.Query))

	backend, err := s.client.Resolve(ctx)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "user search failed")
		errhttp.Write(ctx, err, w)
		return
	}
	var result *iamv0.GetSearchUsersResponse
	if s.filterByReadScope {
		result, err = s.searchReadable(ctx, backend, query)
	} else {
		result, err = backend.Search(ctx, query)
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "user search failed")
		errhttp.Write(ctx, err, w)
		return
	}

	s.addAuthLabels(ctx, result.Hits)

	if queryParams.Get("accesscontrol") == "true" && s.accessClient != nil {
		if err := s.stampAccessControl(ctx, requester, result.Hits); err != nil {
			span.RecordError(err)
			s.log.Warn("failed to get access control metadata", "error", err)
		}
	}

	s.write(w, result)
}

// maxReadableScanned bounds how many matches are read to fill one page.
const maxReadableScanned = 10000

// searchReadable fills the page with users the caller can read, reading more matches
// from the backend when some are dropped. The readable users are checked in batches.
// TotalHits only counts readable users: it is exact once the last match was read, and
// otherwise one more than the end of the requested page.
func (s *SearchHandler) searchReadable(ctx context.Context, backend SearchBackend, query SearchQuery) (*iamv0.GetSearchUsersResponse, error) {
	if s.accessClient == nil {
		return nil, errors.New("no access client to filter user search results")
	}

	query.Offset = max(query.Offset, 0)
	want := query.Offset + query.Limit + 1
	scan := query
	scan.Limit = min(common.MaxListLimit, max(query.Limit, 100))
	var first *iamv0.GetSearchUsersResponse
	var readable []iamv0.GetSearchUsersUserHit
	exhausted := false
	for page := int64(1); int64(len(readable)) < want; page++ {
		if (page-1)*scan.Limit >= maxReadableScanned {
			return nil, apierrors.NewBadRequest("too many matches to page through for this caller, narrow the query")
		}
		scan.Page = page
		scan.Offset = (page - 1) * scan.Limit
		res, err := backend.Search(ctx, scan)
		if err != nil {
			return nil, err
		}
		if first == nil {
			first = res
		}
		keep, err := s.readableHits(ctx, query.Namespace, res.Hits)
		if err != nil {
			return nil, err
		}
		readable = append(readable, keep...)
		if len(res.Hits) == 0 || scan.Offset+int64(len(res.Hits)) >= res.TotalHits {
			exhausted = true
			break
		}
	}

	start := min(query.Offset, int64(len(readable)))
	end := min(start+query.Limit, int64(len(readable)))
	first.TotalHits = int64(len(readable))
	if !exhausted {
		first.TotalHits = min(first.TotalHits, want)
	}
	first.Hits = readable[start:end]
	return first, nil
}

// readableHits returns the hits the caller can list, in their original order.
func (s *SearchHandler) readableHits(ctx context.Context, namespace string, hits []iamv0.GetSearchUsersUserHit) ([]iamv0.GetSearchUsersUserHit, error) {
	extractFn := func(hit iamv0.GetSearchUsersUserHit) authz.BatchCheckItem {
		return authz.BatchCheckItem{
			Verb:      utils.VerbList,
			Group:     iamv0.UserResourceInfo.GroupResource().Group,
			Resource:  iamv0.UserResourceInfo.GroupResource().Resource,
			Namespace: namespace,
			Name:      hit.Name,
		}
	}

	kept := make([]iamv0.GetSearchUsersUserHit, 0, len(hits))
	for hit, err := range authz.FilterAuthorized(ctx, s.accessClient, slices.Values(hits), extractFn,
		authz.WithTracer(s.tracer), authz.WithSizeHint(len(hits))) {
		if err != nil {
			return nil, fmt.Errorf("access control check failed: %w", err)
		}
		kept = append(kept, hit)
	}
	return kept, nil
}

// requestNamespace is the namespace the route is authorized against. Platform and
// access-policy callers do not carry the tenant's namespace themselves.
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

func (s *SearchHandler) addAuthLabels(ctx context.Context, hits []iamv0.GetSearchUsersUserHit) {
	if s.authLabel == nil || len(hits) == 0 {
		return
	}

	ids := make([]int64, 0, len(hits))
	for _, hit := range hits {
		if hit.InternalId > 0 {
			ids = append(ids, hit.InternalId)
		}
	}
	if len(ids) == 0 {
		return
	}

	modules, err := s.authLabel.GetUsersRecentlyUsedLabel(ctx, login.GetUserLabelsQuery{UserIDs: ids})
	if err != nil {
		s.log.Warn("failed to get user auth labels", "error", err)
		return
	}

	for i := range hits {
		if module, ok := modules[hits[i].InternalId]; ok {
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
