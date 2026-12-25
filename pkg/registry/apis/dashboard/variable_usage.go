package dashboard

import (
	"cmp"
	"context"
	"net/http"
	"regexp"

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
	return "all:folder:" + v.folder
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

type sharedVariables struct {
	defined    sets.Set[sharedVariable]
	dependents map[string][]sharedVariable
}

func (s sharedVariables) foldersDefining(name string) []string {
	var folders []string
	for variable := range s.defined {
		if variable.name == name && variable.folder != "" {
			folders = append(folders, variable.folder)
		}
	}
	return folders
}

func (s sharedVariables) isVisible(variable sharedVariable, folderUID string) bool {
	return variable.folder == folderUID || (variable.folder == "" && !s.defined.Has(sharedVariable{folderUID, variable.name}))
}

func (s sharedVariables) selectionsLoading(target sharedVariable) []string {
	selections, seen := sets.New(target.selectAll()), sets.New(target)
	for pending := []sharedVariable{target}; len(pending) > 0; pending = pending[1:] {
		for _, dependent := range s.dependents[pending[0].name] {
			folderUID := cmp.Or(dependent.folder, target.folder)
			if !seen.Has(dependent) && s.isVisible(dependent, folderUID) && s.isVisible(target, folderUID) {
				seen.Insert(dependent)
				selections.Insert(dependent.name, dependent.selectAll())
				pending = append(pending, dependent)
			}
		}
	}
	return sets.List(selections)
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

	reach := searchFilter(resource.SEARCH_FIELD_FOLDER, selection.In, target.folder)
	if target.folder == "" {
		reach = searchFilter(resource.SEARCH_FIELD_FOLDER, selection.NotIn, variables.foldersDefining(target.name)...)
	}

	usage := &dashv2.VariableUsage{}
	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() (err error) {
		usage.UsedBy, err = r.dashboards(ctx, namespace, reach, searchFilter(crossDashboardVariablesField, selection.In, target.name))
		return err
	})
	group.Go(func() (err error) {
		usage.MightBeUsedBy, err = r.dashboards(ctx, namespace, reach,
			searchFilter(crossDashboardVariablesField, selection.In, variables.selectionsLoading(target)...), searchFilter(crossDashboardVariablesField, selection.NotIn, target.name))
		return err
	})
	return usage, group.Wait()
}

func (r *variableUsageREST) sharedVariables(ctx context.Context, namespace string) (sharedVariables, error) {
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	variables := sharedVariables{defined: sets.New[sharedVariable](), dependents: map[string][]sharedVariable{}}
	options := &internalversion.ListOptions{}
	for {
		page, err := r.variables.List(ctx, options)
		if err != nil {
			return variables, err
		}
		list := page.(*dashv2.VariableList)
		for i := range list.Items {
			variable := newSharedVariable(&list.Items[i])
			variables.defined.Insert(variable)
			if name := datasourceVariableName(list.Items[i].Spec); name != "" {
				variables.dependents[name] = append(variables.dependents[name], variable)
			}
		}
		if list.Continue == "" {
			return variables, nil
		}
		options.Continue = list.Continue
	}
}

func (r *variableUsageREST) dashboards(ctx context.Context, namespace string, filters ...*resourcepb.Requirement) (dashv2.VariableUsageDashboards, error) {
	result := dashv2.VariableUsageDashboards{Items: []dashv2.VariableUsageDashboard{}}
	all, err := r.search(identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace), namespace, 1, filters)
	if err != nil {
		return result, err
	}
	visible, err := r.search(ctx, namespace, variableUsageMaxItems, filters)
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
		if visible, err = r.search(ctx, namespace, 0, filters); err != nil {
			return result, err
		}
	}
	result.Total = all.TotalHits
	result.Hidden = max(0, all.TotalHits-visible.TotalHits)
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
