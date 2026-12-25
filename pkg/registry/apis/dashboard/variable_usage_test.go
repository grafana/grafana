package dashboard

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/registry/rest"

	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestVariableUsage(t *testing.T) {
	index := &fakeDashboardIndex{dashboards: []indexedDashboard{
		{name: "root", variables: []string{"env", "region"}},
		{name: "root-all", variables: []string{"all:global"}},
		{name: "a", folder: "a", variables: []string{"env", "region"}},
		{name: "a-hidden", folder: "a", variables: []string{"env"}, hidden: true},
		{name: "a-all", folder: "a", variables: []string{"all:folder", "all:global", "env"}},
		{name: "a-all-folder", folder: "a", variables: []string{"all:folder"}},
		{name: "b", folder: "b", variables: []string{"env"}},
		{name: "b-all-hidden", folder: "b", variables: []string{"all:folder", "all:global"}, hidden: true},
	}}
	for i := range 3 * variableUsageMaxItems {
		index.dashboards = append(index.dashboards, indexedDashboard{name: fmt.Sprint(i), variables: []string{"popular"}, hidden: i%3 == 0})
	}

	for variable, expected := range map[string]struct{ usedBy, mightBeUsedBy string }{
		"env":       {usedBy: "root a a-all, 1 hidden of 4", mightBeUsedBy: "root-all, 0 hidden of 1"},
		"env--b":    {usedBy: "b, 0 hidden of 1", mightBeUsedBy: ", 1 hidden of 1"},
		"region--a": {usedBy: "a, 0 hidden of 1", mightBeUsedBy: "a-all a-all-folder, 0 hidden of 2"},
		"unused":    {usedBy: ", 0 hidden of 0", mightBeUsedBy: "root-all a-all, 1 hidden of 3"},
	} {
		t.Run(variable, func(t *testing.T) {
			usage, err := getVariableUsage(t, index, variable)
			require.NoError(t, err)
			require.Equal(t, expected.usedBy, describeUsage(usage.UsedBy))
			require.Equal(t, expected.mightBeUsedBy, describeUsage(usage.MightBeUsedBy))
		})
	}

	usage, err := getVariableUsage(t, index, "popular")
	require.NoError(t, err)
	require.Len(t, usage.UsedBy.Items, variableUsageMaxItems)
	require.Equal(t, int64(3*variableUsageMaxItems), usage.UsedBy.Total)
	require.Equal(t, int64(variableUsageMaxItems), usage.UsedBy.Hidden)

	_, err = getVariableUsage(t, index, "missing")
	require.True(t, apierrors.IsNotFound(err))
}

func TestVariableUsageIsUnavailableWhenTheIndexCannotTell(t *testing.T) {
	for name, index := range map[string]*fakeDashboardIndex{
		"server without the field":    {err: resource.NewBadRequestError(`unknown response field "cross_dashboard_variables"`)},
		"index not rebuilt yet":       {err: resource.NewServiceUnavailableError("until its search index has been rebuilt")},
		"server without field values": {format: resourcepb.ResourceSearchRequest_RESOURCE_TABLE},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := getVariableUsage(t, index, "env")
			require.True(t, apierrors.IsServiceUnavailable(err), "got %v", err)
		})
	}
}

func describeUsage(dashboards dashv2.VariableUsageDashboards) string {
	titles := make([]string, 0, len(dashboards.Items))
	for _, item := range dashboards.Items {
		titles = append(titles, item.Title)
	}
	return fmt.Sprintf("%s, %d hidden of %d", strings.Join(titles, " "), dashboards.Hidden, dashboards.Total)
}

func getVariableUsage(t *testing.T, index *fakeDashboardIndex, name string) (*dashv2.VariableUsage, error) {
	ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{UserID: 1, OrgID: 1})
	variables := fakeVariables{folders: map[string]string{"env": "", "env--b": "b", "region--a": "a", "popular": "", "unused": ""}}
	responder := &usageResponder{}
	handler, err := (&variableUsageREST{variables: variables, index: index}).Connect(ctx, name, nil, responder)
	if err != nil {
		return nil, err
	}
	handler.ServeHTTP(nil, nil)
	return responder.usage, responder.err
}

type usageResponder struct {
	usage *dashv2.VariableUsage
	err   error
}

func (r *usageResponder) Object(_ int, obj runtime.Object) { r.usage = obj.(*dashv2.VariableUsage) }
func (r *usageResponder) Error(err error)                  { r.err = err }

type fakeVariables struct {
	rest.Lister
	folders map[string]string
}

func (f fakeVariables) Get(_ context.Context, name string, _ *metav1.GetOptions) (runtime.Object, error) {
	folderUID, ok := f.folders[name]
	if !ok {
		return nil, apierrors.NewNotFound(dashv2.VariableResourceInfo.GroupResource(), name)
	}
	variable := newCustomVariableV2(strings.TrimSuffix(name, "--"+folderUID), name)
	variable.SetAnnotations(map[string]string{utils.AnnoKeyFolder: folderUID})
	return variable, nil
}

func (f fakeVariables) List(ctx context.Context, options *internalversion.ListOptions) (runtime.Object, error) {
	names := slices.Sorted(maps.Keys(f.folders))
	page, _ := strconv.Atoi(options.Continue)
	variable, _ := f.Get(ctx, names[page], nil)
	list := &dashv2.VariableList{}
	if _, fields, _ := VariableGetAttrs(variable); identity.IsServiceIdentity(ctx) && options.FieldSelector.Matches(fields) {
		list.Items = append(list.Items, *variable.(*dashv2.Variable))
	}
	if page+1 < len(names) {
		list.Continue = strconv.Itoa(page + 1)
	}
	return list, nil
}

type indexedDashboard struct {
	name, folder string
	variables    []string
	hidden       bool
}

func (d indexedDashboard) matches(filter *resourcepb.Requirement) bool {
	values := d.variables
	if filter.Key == resource.SEARCH_FIELD_FOLDER {
		values = []string{d.folder}
	}
	found := slices.ContainsFunc(values, func(value string) bool { return slices.Contains(filter.Values, value) })
	return found == (filter.Operator == "in")
}

type fakeDashboardIndex struct {
	resourcepb.ResourceIndexClient
	dashboards []indexedDashboard
	format     resourcepb.ResourceSearchRequest_ResultFormat
	err        *resourcepb.ErrorResult
}

func (f *fakeDashboardIndex) Search(ctx context.Context, req *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	if f.err != nil {
		return nil, resource.GRPCStatusError(f.err)
	}
	rsp := &resourcepb.ResourceSearchResponse{
		ResultFormat: cmp.Or(f.format, req.ResultFormat),
		Fields:       []*resourcepb.ResourceSearchField{{Name: resource.SEARCH_FIELD_TITLE, Type: resourcepb.ResourceSearchField_STRING}},
	}
	var matches int64
	for _, dashboard := range f.dashboards {
		if slices.ContainsFunc(req.Options.Fields, func(filter *resourcepb.Requirement) bool { return !dashboard.matches(filter) }) {
			continue
		}
		matches++
		if dashboard.hidden && !identity.IsServiceIdentity(ctx) {
			continue
		}
		rsp.TotalHits++
		if int64(len(rsp.Rows)) < req.Limit {
			rsp.Rows = append(rsp.Rows, &resourcepb.ResourceSearchRow{
				Key:    &resourcepb.ResourceKey{Name: dashboard.name},
				Values: []*resourcepb.ResourceSearchValue{{StringValues: []string{dashboard.name}}},
			})
		}
	}
	rsp.TotalHitsExact = req.Limit == 0 || rsp.TotalHits <= req.Limit
	if !rsp.TotalHitsExact {
		rsp.TotalHits = matches
	}
	return rsp, nil
}
