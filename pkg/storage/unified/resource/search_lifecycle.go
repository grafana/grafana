package resource

import (
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/apimachinery/pkg/selection"

	dashboardv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector"
)

const (
	lifecycleFilterKey = "lifecycle"
	lifecycleFilterAll = "all"
)

func isDashboardSearchTarget(key *resourcepb.ResourceKey, external bool) bool {
	return !external && key.GetGroup() == dashboardv1.GROUP && key.GetResource() == dashboardv1.DASHBOARD_RESOURCE
}

func dashboardSearchLifecycle(filters []*resourcepb.Requirement) (vector.DashboardLifecycle, error) {
	mode := vector.DashboardPublished
	seen := false
	for _, f := range filters {
		if f == nil || f.Key != lifecycleFilterKey {
			continue
		}
		if seen {
			return "", status.Error(codes.InvalidArgument, "duplicate lifecycle filter")
		}
		seen = true
		switch selection.Operator(f.Operator) {
		case selection.In, selection.Equals, selection.DoubleEquals, selection.Operator(""):
		default:
			return "", status.Errorf(codes.InvalidArgument, "unsupported lifecycle operator %q", f.Operator)
		}
		if len(f.Values) != 1 {
			return "", status.Error(codes.InvalidArgument, "lifecycle requires one value")
		}
		switch f.Values[0] {
		case utils.LifecycleDraft:
			mode = vector.DashboardDraft
		case lifecycleFilterAll:
			mode = ""
		default:
			return "", status.Error(codes.InvalidArgument, fmt.Sprintf("unsupported lifecycle %q", f.Values[0]))
		}
	}
	return mode, nil
}

func applyDashboardLifecycle(targets []hybridTarget, filters []*resourcepb.Requirement) ([]*resourcepb.Requirement, error) {
	for i := range targets {
		target := &targets[i]
		if isDashboardSearchTarget(target.key, target.collection.IsExternal) {
			mode, err := dashboardSearchLifecycle(filters)
			if err != nil {
				return nil, err
			}
			target.lifecycle = mode
			return withoutLifecycleRequirements(filters), nil
		}
	}
	if len(targets) > 1 && hasLifecycleFilter(filters) {
		return nil, status.Error(codes.InvalidArgument, "cross-resource lifecycle requires dashboards")
	}
	return filters, nil
}

func hasLifecycleFilter(filters []*resourcepb.Requirement) bool {
	for _, f := range filters {
		if f != nil && f.Key == lifecycleFilterKey {
			return true
		}
	}
	return false
}
