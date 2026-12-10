package search

import (
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/util/validation/field"

	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

const (
	defaultHybridLimit = 50
	maxHybridLimit     = 200
)

var dashboardHybridResource = searchv0.HybridSearchResource{Group: "dashboard.grafana.app", Resource: "dashboards"}

// TranslateHybridSearchQuery validates the public envelope and scopes the RPC to
// the mounted resource and the request's namespace. Embedding declarations do not
// grant filtering capabilities: both search legs must support every filter.
func TranslateHybridSearchQuery(q *searchv0.HybridSearchQuery, gvr schema.GroupVersionResource, namespace string) (*resourcepb.HybridSearchRequest, field.ErrorList) {
	return translateResourceHybridSearchQuery(q, gvr, namespace, false)
}

func translateResourceHybridSearchQuery(q *searchv0.HybridSearchQuery, gvr schema.GroupVersionResource, namespace string, clusterScoped bool) (*resourcepb.HybridSearchRequest, field.ErrorList) {
	errs := validateHybridSearchQuery(q)
	target := searchv0.HybridSearchResource{Group: gvr.Group, Resource: gvr.Resource}
	errs = append(errs, validateHybridFilterList(q.Filters, []searchv0.HybridSearchResource{target}, clusterScoped)...)
	if q.Resources != nil {
		errs = append(errs, field.Forbidden(field.NewPath("resources"), "only supported by global hybrid search"))
	}
	if len(errs) > 0 {
		return nil, errs
	}

	req := translateHybridSearchQuery(q)
	if clusterScoped {
		req.RequireHybridEnabled = true
		req.Resources = []*resourcepb.HybridSearchRequest_Resource{{Group: gvr.Group, Resource: gvr.Resource}}
		return req, nil
	}
	req.Key = &resourcepb.ResourceKey{ //nolint:staticcheck // Older search servers require key.
		Namespace: namespace,
		Group:     gvr.Group,
		Resource:  gvr.Resource,
	}
	return req, nil
}

// TranslateGlobalHybridSearchQuery validates explicit resource targets and scopes
// the merged hybrid search to the request's namespace.
func TranslateGlobalHybridSearchQuery(q *searchv0.HybridSearchQuery, namespace string) (*resourcepb.HybridSearchRequest, field.ErrorList) {
	errs := validateHybridSearchQuery(q)
	errs = append(errs, validateHybridFilterList(q.Filters, q.Resources, false)...)
	if len(q.Resources) == 0 {
		errs = append(errs, field.Required(field.NewPath("resources"), "must contain at least one resource type"))
	}
	seen := make(map[searchv0.HybridSearchResource]bool, len(q.Resources))
	for i, target := range q.Resources {
		path := field.NewPath("resources").Index(i)
		if strings.TrimSpace(target.Group) == "" {
			errs = append(errs, field.Required(path.Child("group"), "must not be empty or whitespace"))
		} else if target.Group != strings.ToLower(strings.TrimSpace(target.Group)) {
			errs = append(errs, field.Invalid(path.Child("group"), target.Group, "must be lowercase with no surrounding whitespace"))
		}
		if strings.TrimSpace(target.Resource) == "" {
			errs = append(errs, field.Required(path.Child("resource"), "must not be empty or whitespace"))
		} else if target.Resource != strings.ToLower(strings.TrimSpace(target.Resource)) {
			errs = append(errs, field.Invalid(path.Child("resource"), target.Resource, "must be lowercase with no surrounding whitespace"))
		}
		if seen[target] {
			errs = append(errs, field.Duplicate(path, target))
		}
		seen[target] = true
	}
	if len(errs) > 0 {
		return nil, errs
	}

	req := translateHybridSearchQuery(q)
	req.Namespace = namespace
	req.RequireHybridEnabled = true
	req.Resources = make([]*resourcepb.HybridSearchRequest_Resource, 0, len(q.Resources))
	for _, target := range q.Resources {
		req.Resources = append(req.Resources, &resourcepb.HybridSearchRequest_Resource{
			Group: target.Group, Resource: target.Resource,
		})
	}
	return req, nil
}

func validateHybridSearchQuery(q *searchv0.HybridSearchQuery) field.ErrorList {
	errs := validateEnvelope(q.TypeMeta, searchv0.KindHybridSearchQuery)
	if strings.TrimSpace(q.Query) == "" {
		errs = append(errs, field.Required(field.NewPath("query"), "must not be empty or whitespace"))
	}
	if len(q.Query) > 1000 {
		errs = append(errs, field.TooLong(field.NewPath("query"), q.Query, 1000))
	}
	if len(q.SemanticQuery) > 1000 {
		errs = append(errs, field.TooLong(field.NewPath("semanticQuery"), q.SemanticQuery, 1000))
	} else if q.SemanticQuery != "" && strings.TrimSpace(q.SemanticQuery) == "" {
		errs = append(errs, field.Invalid(field.NewPath("semanticQuery"), q.SemanticQuery, "must not be whitespace"))
	}
	if q.Limit < 0 {
		errs = append(errs, field.Invalid(field.NewPath("limit"), q.Limit, "must not be negative"))
	}
	if q.MinRelevance != "" {
		levels := []string{"lowest", "low", "medium", "high", "highest"}
		if !slices.Contains(levels, q.MinRelevance) {
			errs = append(errs, field.NotSupported(field.NewPath("minRelevance"), q.MinRelevance, levels))
		}
		if q.SkipRerank {
			errs = append(errs, field.Invalid(field.NewPath("minRelevance"), q.MinRelevance, "cannot be combined with skipRerank"))
		}
	}
	return errs
}

func translateHybridSearchQuery(q *searchv0.HybridSearchQuery) *resourcepb.HybridSearchRequest {
	limit := q.Limit
	if limit == 0 {
		limit = defaultHybridLimit
	}
	req := &resourcepb.HybridSearchRequest{
		Query:         q.Query,
		SemanticQuery: q.SemanticQuery,
		Limit:         min(limit, maxHybridLimit),
		MinRelevance:  q.MinRelevance,
		SkipRerank:    q.SkipRerank,
		Filters:       make([]*resourcepb.Requirement, 0, len(q.Filters)),
	}
	for _, f := range q.Filters {
		req.Filters = append(req.Filters, &resourcepb.Requirement{
			Key: f.Field, Operator: string(selection.In), Values: f.Values,
		})
	}
	return req
}

func validateHybridFilterForResource(filter searchv0.HybridSearchFilter, resource searchv0.HybridSearchResource, clusterScoped bool, path *field.Path) field.ErrorList {
	allowed := []string{"uid"}
	if !clusterScoped {
		allowed = append(allowed, "folder")
		if resource == dashboardHybridResource {
			allowed = append(allowed, "datasource_uid", "language", "lifecycle")
		}
	}
	if !slices.Contains(allowed, filter.Field) {
		err := field.NotSupported(path.Child("field"), filter.Field, allowed)
		err.Detail += " for resource " + resource.Group + "/" + resource.Resource
		return field.ErrorList{err}
	}
	if filter.Field != "lifecycle" {
		return nil
	}
	var errs field.ErrorList
	if len(filter.Values) > 1 {
		errs = append(errs, field.Invalid(path.Child("values"), filter.Values, "must contain exactly one value"))
	}
	for j, value := range filter.Values {
		if value != "draft" && value != "all" {
			errs = append(errs, field.NotSupported(path.Child("values").Index(j), value, []string{"draft", "all"}))
		}
	}
	return errs
}

func validateHybridFilterList(filters []searchv0.HybridSearchFilter, resources []searchv0.HybridSearchResource, clusterScoped bool) field.ErrorList {
	includesDashboards := slices.Contains(resources, dashboardHybridResource)
	seen := make(map[string]bool, len(filters))
	totalValues := 0
	var errs field.ErrorList
	for i, f := range filters {
		path := field.NewPath("filters").Index(i)
		targets := resources
		if f.Field == "lifecycle" && includesDashboards {
			targets = []searchv0.HybridSearchResource{dashboardHybridResource}
		}
		for _, resource := range targets {
			filterErrs := validateHybridFilterForResource(f, resource, clusterScoped, path)
			if len(filterErrs) > 0 {
				errs = append(errs, filterErrs...)
				break
			}
		}
		if seen[f.Field] {
			errs = append(errs, field.Duplicate(path.Child("field"), f.Field))
		}
		seen[f.Field] = true
		if len(f.Values) == 0 {
			errs = append(errs, field.Required(path.Child("values"), "must contain at least one value"))
		}
		totalValues += len(f.Values)
		for j, v := range f.Values {
			// Filters must stay exact: the lexical backend can interpret '*' as a wildcard.
			if strings.Contains(v, "*") {
				errs = append(errs, field.Invalid(path.Child("values").Index(j), v, "wildcard values are not allowed"))
			}
		}
		if f.Field == "language" {
			languages := []string{"promql", "logql", "traceql", "sql"}
			for j, v := range f.Values {
				if !slices.Contains(languages, v) {
					errs = append(errs, field.NotSupported(path.Child("values").Index(j), v, languages))
				}
			}
		}
	}
	if totalValues > 1000 {
		errs = append(errs, field.Invalid(field.NewPath("filters"), totalValues, "must not exceed 1000 values in total"))
	}
	return errs
}
