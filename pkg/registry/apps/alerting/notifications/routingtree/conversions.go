package routingtree

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/prometheus/alertmanager/pkg/labels"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"

	promModel "github.com/prometheus/common/model"

	model "github.com/grafana/grafana/apps/alerting/notifications/pkg/apis/alertingnotifications/v1beta1"
	"github.com/grafana/grafana/pkg/registry/apps/alerting/notifications/provenance"
	"github.com/grafana/grafana/pkg/registry/fieldselectors"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	gapiutil "github.com/grafana/grafana/pkg/services/apiserver/utils"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
)

var getAttrs = fieldselectors.BuildGetAttrsFn(kind)

func ConvertToK8sResources(orgID int64, routes v1.ManagedRoutes, namespacer request.NamespaceMapper, accesses map[string]ngmodels.RoutePermissionSet, selector fields.Selector) (*model.RoutingTreeList, error) {
	result := &model.RoutingTreeList{
		Items: make([]model.RoutingTree, 0, len(routes)),
	}
	for _, r := range routes {
		var access *ngmodels.RoutePermissionSet
		if accesses != nil {
			if a, ok := accesses[r.GetUID()]; ok {
				access = &a
			}
		}
		k8sResource, err := ConvertToK8sResource(orgID, r, r.GetUID(), namespacer, access)
		if err != nil {
			return nil, fmt.Errorf("failed to convert route %q to k8s resource: %w", r.GetUID(), err)
		}
		if selector != nil && !selector.Empty() {
			_, fieldSet, err := getAttrs(k8sResource)
			if err != nil {
				return nil, err
			}
			if !selector.Matches(fieldSet) {
				continue
			}
		}
		result.Items = append(result.Items, *k8sResource)
	}
	return result, nil
}

func ConvertToK8sResource(orgID int64, r *v1.ManagedRoute, name string, namespacer request.NamespaceMapper, access *ngmodels.RoutePermissionSet) (*model.RoutingTree, error) {
	spec := model.RoutingTreeSpec{
		Defaults: model.RoutingTreeRouteDefaults{
			GroupBy:        r.GroupBy,
			GroupWait:      optionalPrometheusDurationToString(r.GroupWait),
			GroupInterval:  optionalPrometheusDurationToString(r.GroupInterval),
			RepeatInterval: optionalPrometheusDurationToString(r.RepeatInterval),
			Receiver:       r.Receiver,
		},
		Routes: make([]model.RoutingTreeRoute, 0, len(r.Routes)),
	}
	for _, route := range r.Routes {
		if route == nil {
			continue
		}
		spec.Routes = append(spec.Routes, convertRouteToK8sSubRoute(route))
	}

	var result = &model.RoutingTree{
		TypeMeta: metav1.TypeMeta{
			APIVersion: kind.GroupVersionKind().GroupVersion().String(),
			Kind:       kind.Kind(),
		},
		ObjectMeta: metav1.ObjectMeta{
			// We allow a separate name argument instead of using r.UID so that we can support returning
			// both the default route canonical name and alias based on the request.
			Name:            name,
			Namespace:       namespacer(orgID),
			ResourceVersion: r.Version,
		},
		Spec: spec,
	}
	if access != nil {
		for _, action := range ngmodels.RoutePermissions() {
			mappedAction, ok := permissionMapper[action]
			if !ok {
				return nil, fmt.Errorf("unknown action %v", action)
			}
			if can, _ := access.Has(action); can {
				result.SetAccessControl(mappedAction)
			}
		}
	}
	provenance.SetAnnotations(result, r.Provenance, r.Manager)
	result.UID = gapiutil.CalculateClusterWideUID(result)
	return result, nil
}

var permissionMapper = map[ngmodels.RoutePermission]string{
	ngmodels.RoutePermissionAdmin:  "canAdmin",
	ngmodels.RoutePermissionWrite:  "canWrite",
	ngmodels.RoutePermissionDelete: "canDelete",
}

func convertRouteToK8sSubRoute(r *v1.Route) model.RoutingTreeRoute {
	result := model.RoutingTreeRoute{
		GroupBy:             r.GroupByStr,
		MuteTimeIntervals:   r.MuteTimeIntervals,
		ActiveTimeIntervals: r.ActiveTimeIntervals,
		Continue:            r.Continue,
		GroupWait:           optionalPrometheusDurationToString(r.GroupWait),
		GroupInterval:       optionalPrometheusDurationToString(r.GroupInterval),
		RepeatInterval:      optionalPrometheusDurationToString(r.RepeatInterval),
		Routes:              make([]model.RoutingTreeRoute, 0, len(r.Routes)),
	}
	if r.Receiver != "" {
		result.Receiver = new(r.Receiver)
	}

	if r.Match != nil {
		keys := slices.Collect(maps.Keys(r.Match))
		slices.Sort(keys)
		for _, key := range keys {
			result.Matchers = append(result.Matchers, model.RoutingTreeMatcher{
				Label: key,
				Type:  model.RoutingTreeMatcherTypeEqual,
				Value: r.Match[key],
			})
		}
	}

	if r.MatchRE != nil {
		keys := slices.Collect(maps.Keys(r.MatchRE))
		slices.Sort(keys)
		for _, key := range keys {
			m := model.RoutingTreeMatcher{
				Label: key,
				Type:  model.RoutingTreeMatcherTypeEqualRegex,
			}
			value, _ := r.MatchRE[key].MarshalYAML()
			if s, ok := value.(string); ok {
				m.Value = s
			}
			result.Matchers = append(result.Matchers, m)
		}
	}

	for _, m := range r.Matchers {
		result.Matchers = append(result.Matchers, model.RoutingTreeMatcher{
			Label: m.Name,
			Type:  model.RoutingTreeMatcherType(m.Type.String()),
			Value: m.Value,
		})
	}
	for _, m := range r.ObjectMatchers {
		result.Matchers = append(result.Matchers, model.RoutingTreeMatcher{
			Label: m.Name,
			Type:  model.RoutingTreeMatcherType(m.Type.String()),
			Value: m.Value,
		})
	}
	for _, route := range r.Routes {
		if route == nil {
			continue
		}
		result.Routes = append(result.Routes, convertRouteToK8sSubRoute(route))
	}
	return result
}

func convertToDomainModel(obj *model.RoutingTree) (v1.Route, string, error) {
	defaults := obj.Spec.Defaults
	result := v1.Route{
		Receiver:   defaults.Receiver,
		GroupByStr: defaults.GroupBy,
		Routes:     make([]*v1.Route, 0, len(obj.Spec.Routes)),
	}
	path := "."
	var errs []error

	result.GroupWait = parsePrometheusDuration(defaults.GroupWait, func(err error) {
		errs = append(errs, fmt.Errorf("obj '%s' has invalid format of 'groupWait': %w", path, err))
	})
	result.GroupInterval = parsePrometheusDuration(defaults.GroupInterval, func(err error) {
		errs = append(errs, fmt.Errorf("obj '%s' has invalid format of 'groupInterval': %w", path, err))
	})
	result.RepeatInterval = parsePrometheusDuration(defaults.RepeatInterval, func(err error) {
		errs = append(errs, fmt.Errorf("obj '%s' has invalid format of 'repeatInterval': %w", path, err))
	})

	for idx, route := range obj.Spec.Routes {
		p := fmt.Sprintf("%s[%d]", path, idx)
		s, err := convertK8sSubRouteToRoute(route, p)
		if len(err) > 0 {
			errs = append(errs, err...)
		} else {
			result.Routes = append(result.Routes, &s)
		}
	}
	if len(errs) > 0 {
		return v1.Route{}, "", errors.Join(errs...)
	}
	result.Provenance = ""
	return result, obj.ResourceVersion, nil
}

func convertK8sSubRouteToRoute(r model.RoutingTreeRoute, path string) (v1.Route, []error) {
	result := v1.Route{
		GroupByStr:          r.GroupBy,
		MuteTimeIntervals:   r.MuteTimeIntervals,
		ActiveTimeIntervals: r.ActiveTimeIntervals,
		Routes:              make([]*v1.Route, 0, len(r.Routes)),
		ObjectMatchers:      make(v1.ObjectMatchers, 0, len(r.Matchers)),
		Continue:            r.Continue,
	}
	if r.Receiver != nil {
		result.Receiver = *r.Receiver
	}
	var errs []error
	result.GroupWait = parsePrometheusDuration(r.GroupWait, func(err error) {
		errs = append(errs, fmt.Errorf("route '%s' has invalid format of 'groupWait': %w", path, err))
	})
	result.GroupInterval = parsePrometheusDuration(r.GroupInterval, func(err error) {
		errs = append(errs, fmt.Errorf("route '%s' has invalid format of 'groupInterval': %w", path, err))
	})
	result.RepeatInterval = parsePrometheusDuration(r.RepeatInterval, func(err error) {
		errs = append(errs, fmt.Errorf("route '%s' has invalid format of 'repeatInterval': %w", path, err))
	})

	for _, matcher := range r.Matchers {
		var mt labels.MatchType
		switch matcher.Type {
		case model.RoutingTreeMatcherTypeEqual:
			mt = labels.MatchEqual
		case model.RoutingTreeMatcherTypeNotEqual:
			mt = labels.MatchNotEqual
		case model.RoutingTreeMatcherTypeEqualRegex:
			mt = labels.MatchRegexp
		case model.RoutingTreeMatcherTypeNotEqualRegex:
			mt = labels.MatchNotRegexp
		default:
			errs = append(errs, fmt.Errorf("route '%s' has unsupported matcher type: %s", path, matcher.Type))
			continue
		}

		m, err := labels.NewMatcher(mt, matcher.Label, matcher.Value)
		if err != nil {
			errs = append(errs, fmt.Errorf("route '%s' has illegal matcher: %w", path, err))
			continue
		}
		result.ObjectMatchers = append(result.ObjectMatchers, m)
	}

	for idx, route := range r.Routes {
		p := fmt.Sprintf("%s[%d]", path, idx)
		s, err := convertK8sSubRouteToRoute(route, p)
		if len(err) > 0 {
			errs = append(errs, err...)
		} else {
			result.Routes = append(result.Routes, &s)
		}
	}
	return result, errs
}

func optionalPrometheusDurationToString(d *promModel.Duration) *string {
	if d != nil {
		result := d.String()
		return &result
	}
	return nil
}

func parsePrometheusDuration(s *string, callback func(e error)) *promModel.Duration {
	if s == nil || *s == "" {
		return nil
	}
	d, err := promModel.ParseDuration(*s)
	if err != nil {
		callback(err)
		return nil
	}
	return &d
}
