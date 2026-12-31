package dashboard

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sync/errgroup"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/utils/ptr"

	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

const (
	crossDashboardVariablesField = "cross_dashboard_variables"
	variableUsageMaxItems        = 100
)

var datasourceVariablePattern = regexp.MustCompile(`(?:\$\{?|\[\[)(\w+)`)

type sharedVariable struct{ folder, name string }

func newSharedVariable(variable *dashv2.Variable) sharedVariable {
	folderUID := variable.Annotations[utils.AnnoKeyFolder]
	if folder.IsRootFolderUID(folderUID) {
		folderUID = ""
	}
	return sharedVariable{folderUID, getVariableName(variable.Spec)}
}

func (v sharedVariable) selectAll() string {
	if v.folder == "" {
		return "all:global"
	}
	return "all:folder"
}

func datasourceVariableName(spec dashv2.VariableSpec) string {
	var name *string
	switch {
	case spec.QueryVariableKind != nil && spec.QueryVariableKind.Spec.Query.Datasource != nil:
		name = spec.QueryVariableKind.Spec.Query.Datasource.Name
	case spec.AdhocVariableKind != nil && spec.AdhocVariableKind.Datasource != nil:
		name = spec.AdhocVariableKind.Datasource.Name
	case spec.GroupByVariableKind != nil && spec.GroupByVariableKind.Datasource != nil:
		name = spec.GroupByVariableKind.Datasource.Name
	}
	if match := datasourceVariablePattern.FindStringSubmatch(ptr.Deref(name, "")); match != nil {
		return match[1]
	}
	return ""
}

type reference struct{ folder, name string }

type sharedVariables struct {
	folders    sets.Set[string]
	defined    sets.Set[sharedVariable]
	dependents map[reference][]sharedVariable
}

func (s sharedVariables) isVisible(variable sharedVariable, folderUID string) bool {
	return variable.folder == folderUID || (variable.folder == "" && !s.defined.Has(sharedVariable{folderUID, variable.name}))
}

func (s sharedVariables) selectionsLoading(target sharedVariable, folderUID string) sets.Set[string] {
	selections := sets.New[string]()
	if !s.isVisible(target, folderUID) {
		return selections
	}
	selections.Insert(target.name, target.selectAll())
	for pending := []string{target.name}; len(pending) > 0; pending = pending[1:] {
		for _, dependent := range slices.Concat(s.dependents[reference{folderUID, pending[0]}], s.dependents[reference{"", pending[0]}]) {
			if s.isVisible(dependent, folderUID) && !selections.Has(dependent.name) {
				selections.Insert(dependent.name, dependent.selectAll())
				pending = append(pending, dependent.name)
			}
		}
	}
	return selections
}

type selectionsByFolder map[string]sets.Set[string]

func (s selectionsByFolder) searches() [][]*resourcepb.Requirement {
	elsewhere := s[""]
	alike, apart, shared := selectionsByFolder{}, selectionsByFolder{}, elsewhere
	for folderUID, selections := range s {
		if selections.IsSuperset(elsewhere) {
			alike[folderUID] = selections
		} else {
			apart[folderUID], shared = selections, shared.Intersection(selections)
		}
	}

	folders := sets.List(sets.KeySet(apart))
	searches := [][]*resourcepb.Requirement{{searchFilter(resource.SEARCH_FIELD_FOLDER, selection.NotIn, folders...), alike.filter(elsewhere)}}
	if filter := apart.filter(shared); len(folders) > 0 && len(filter.Values) > 0 {
		searches = append(searches, []*resourcepb.Requirement{searchFilter(resource.SEARCH_FIELD_FOLDER, selection.In, folders...), filter})
	}
	return searches
}

func (s selectionsByFolder) filter(shared sets.Set[string]) *resourcepb.Requirement {
	values := shared.Clone()
	for folderUID, selections := range s {
		for value := range selections.Difference(shared) {
			values.Insert(folderUID + "/" + value)
		}
	}
	return searchFilter(crossDashboardVariablesField, selection.In, sets.List(values)...)
}

type variableReader interface {
	rest.Getter
	rest.Lister
}

type variableUsageREST struct {
	variables variableReader
	index     resourcepb.ResourceIndexClient
}

var (
	_ rest.Connecter       = (*variableUsageREST)(nil)
	_ rest.StorageMetadata = (*variableUsageREST)(nil)
)

func (r *variableUsageREST) New() runtime.Object { return &dashv2.VariableUsage{} }

func (r *variableUsageREST) Destroy() {}

func (r *variableUsageREST) ConnectMethods() []string { return []string{http.MethodGet} }

func (r *variableUsageREST) NewConnectOptions() (runtime.Object, bool, string) { return nil, false, "" }

func (r *variableUsageREST) ProducesMIMETypes(string) []string { return nil }

func (r *variableUsageREST) ProducesObject(string) any { return &dashv2.VariableUsage{} }

func (r *variableUsageREST) Connect(ctx context.Context, name string, _ runtime.Object, responder rest.Responder) (http.Handler, error) {
	obj, err := r.variables.Get(ctx, name, &metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		usage, err := r.usage(ctx, obj.(*dashv2.Variable))
		if err != nil {
			responder.Error(err)
			return
		}
		responder.Object(http.StatusOK, usage)
	}), nil
}

func (r *variableUsageREST) usage(ctx context.Context, variable *dashv2.Variable) (*dashv2.VariableUsage, error) {
	namespace, target := variable.Namespace, newSharedVariable(variable)
	variables, err := r.sharedVariables(ctx, namespace)
	if err != nil {
		return nil, err
	}

	named, loading := selectionsByFolder{}, selectionsByFolder{}
	for folderUID := range variables.folders.Insert("", target.folder) {
		loading[folderUID] = variables.selectionsLoading(target, folderUID)
		named[folderUID] = loading[folderUID].Intersection(sets.New(target.name))
	}

	usage := &dashv2.VariableUsage{}
	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() (err error) {
		usage.UsedBy, err = r.dashboards(ctx, namespace, named.searches())
		return err
	})
	group.Go(func() (err error) {
		usage.MightBeUsedBy, err = r.dashboards(ctx, namespace, loading.searches(), searchFilter(crossDashboardVariablesField, selection.NotIn, target.name, "own:"+target.name))
		return err
	})
	return usage, group.Wait()
}

func (r *variableUsageREST) sharedVariables(ctx context.Context, namespace string) (sharedVariables, error) {
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	variables := sharedVariables{sets.New[string](), sets.New[sharedVariable](), map[reference][]sharedVariable{}}
	options := &internalversion.ListOptions{}
	for {
		page, err := r.variables.List(ctx, options)
		if err != nil {
			return variables, err
		}
		list := page.(*dashv2.VariableList)
		for i := range list.Items {
			variable := newSharedVariable(&list.Items[i])
			variables.folders.Insert(variable.folder)
			variables.defined.Insert(variable)
			if name := datasourceVariableName(list.Items[i].Spec); name != "" {
				from := reference{variable.folder, name}
				variables.dependents[from] = append(variables.dependents[from], variable)
			}
		}
		if list.Continue == "" {
			return variables, nil
		}
		options.Continue = list.Continue
	}
}

func (r *variableUsageREST) dashboards(ctx context.Context, namespace string, searches [][]*resourcepb.Requirement, filters ...*resourcepb.Requirement) (dashv2.VariableUsageDashboards, error) {
	result := dashv2.VariableUsageDashboards{Items: []dashv2.VariableUsageDashboard{}}
	for _, search := range searches {
		search = append(search, filters...)
		all, err := r.search(identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace), namespace, 1, search)
		if err != nil {
			return result, err
		}
		visible, err := r.search(ctx, namespace, variableUsageMaxItems, search)
		if err != nil {
			return result, err
		}
		for _, row := range visible.Rows {
			values, err := resource.DecodeSearchValues(visible.Fields, row)
			if err != nil {
				return result, err
			}
			title, _ := values[resource.SEARCH_FIELD_TITLE].(string)
			result.Items = append(result.Items, dashv2.VariableUsageDashboard{Name: row.GetKey().GetName(), Title: title})
		}
		if !visible.TotalHitsExact {
			if visible, err = r.search(ctx, namespace, 0, search); err != nil {
				return result, err
			}
		}
		result.Total += all.TotalHits
		result.Hidden += max(0, all.TotalHits-visible.TotalHits)
	}
	slices.SortStableFunc(result.Items, func(a, b dashv2.VariableUsageDashboard) int {
		return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
	})
	result.Items = result.Items[:min(len(result.Items), variableUsageMaxItems)]
	return result, nil
}

func (r *variableUsageREST) search(ctx context.Context, namespace string, limit int64, filters []*resourcepb.Requirement) (*resourcepb.ResourceSearchResponse, error) {
	rsp, err := r.index.Search(ctx, &resourcepb.ResourceSearchRequest{
		Options: &resourcepb.ListOptions{
			Key:    &resourcepb.ResourceKey{Namespace: namespace, Group: dashv2.GROUP, Resource: dashv2.DashboardResourceInfo.GroupResource().Resource},
			Fields: filters,
		},
		Fields:       []string{resource.SEARCH_FIELD_TITLE, crossDashboardVariablesField},
		SortBy:       []*resourcepb.ResourceSearchRequest_Sort{{Field: resource.SEARCH_FIELD_TITLE}},
		Limit:        limit,
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
	})
	err = resource.StatusErrorFromGRPC(err)
	if apierrors.IsBadRequest(err) || (err == nil && rsp.GetResultFormat() != resourcepb.ResourceSearchRequest_FIELD_VALUES) {
		return nil, apierrors.NewServiceUnavailable("the search server cannot tell which dashboards use this variable yet")
	}
	return rsp, err
}

func searchFilter(field string, operator selection.Operator, values ...string) *resourcepb.Requirement {
	return &resourcepb.Requirement{Key: field, Operator: string(operator), Values: values}
}
