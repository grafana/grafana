package dashboard

import (
	"context"
	"net/http"

	"golang.org/x/sync/errgroup"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apiserver/pkg/registry/rest"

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
	namespace, folderUID, name := variable.Namespace, variable.Annotations[utils.AnnoKeyFolder], getVariableName(variable.Spec)

	all, reach := "all:folder", searchFilter(resource.SEARCH_FIELD_FOLDER, selection.In, folderUID)
	if folder.IsRootFolderUID(folderUID) {
		overriding, err := r.foldersDefining(ctx, namespace, name)
		if err != nil {
			return nil, err
		}
		all, reach = "all:global", searchFilter(resource.SEARCH_FIELD_FOLDER, selection.NotIn, overriding...)
	}

	usage := &dashv2.VariableUsage{}
	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() (err error) {
		usage.UsedBy, err = r.dashboards(ctx, namespace, reach, searchFilter(crossDashboardVariablesField, selection.In, name))
		return err
	})
	group.Go(func() (err error) {
		usage.MightBeUsedBy, err = r.dashboards(ctx, namespace, reach,
			searchFilter(crossDashboardVariablesField, selection.In, all), searchFilter(crossDashboardVariablesField, selection.NotIn, name))
		return err
	})
	return usage, group.Wait()
}

func (r *variableUsageREST) foldersDefining(ctx context.Context, namespace, name string) ([]string, error) {
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	options := &internalversion.ListOptions{FieldSelector: fields.OneTermEqualSelector("spec.spec.name", name)}
	var folders []string
	for {
		page, err := r.variables.List(ctx, options)
		if err != nil {
			return nil, err
		}
		list := page.(*dashv2.VariableList)
		for _, variable := range list.Items {
			if uid := variable.Annotations[utils.AnnoKeyFolder]; !folder.IsRootFolderUID(uid) {
				folders = append(folders, uid)
			}
		}
		if list.Continue == "" {
			return folders, nil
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
