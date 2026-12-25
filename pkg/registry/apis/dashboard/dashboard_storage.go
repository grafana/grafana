package dashboard

import (
	"context"

	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	genericregistry "k8s.io/apiserver/pkg/registry/generic/registry"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/apiserver/pkg/util/dryrun"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/registry/apis/dashboard/home"
	iamapi "github.com/grafana/grafana/pkg/registry/apis/iam"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/live"
)

// dashboardStorageWrapper is a wrapper around the grafanarest.Storage so it will:
// 1. support adds dashboard permissions handling
// 2. broadcast changes to grafana live
// when running in single tenant mode
type dashboardStorageWrapper struct {
	grafanarest.Storage

	// Support home dashboards
	homeDashboard home.HomeDashboardGetter
	apiVersion    string

	// Clear the dashboard cache on Delete
	dashboardPermissionsSvc accesscontrol.DashboardPermissionsService

	// Broadcast events
	live live.DashboardActivityChannel

	// Skip the legacy permission deletion when the App Platform path owns permissions
	iamFeatures iamapi.Features

	// Hide draft dashboards from List by default
	lifecycleExtras DashboardLifecycleExtras
}

func (d dashboardStorageWrapper) List(ctx context.Context, options *internalversion.ListOptions) (runtime.Object, error) {
	return listHidingDrafts(ctx, d.Storage, d.lifecycleExtras, options)
}

// draftHidingStorage applies draft hiding to List only. Standalone mode uses it because it
// has none of the other behaviors dashboardStorageWrapper adds. It embeds the concrete store
// rather than grafanarest.Storage so Watch and DeleteCollection stay advertised.
type draftHidingStorage struct {
	*genericregistry.Store

	lifecycleExtras DashboardLifecycleExtras
}

func (d draftHidingStorage) List(ctx context.Context, options *internalversion.ListOptions) (runtime.Object, error) {
	return listHidingDrafts(ctx, d.Store, d.lifecycleExtras, options)
}

func listHidingDrafts(ctx context.Context, store rest.Lister, extras DashboardLifecycleExtras, options *internalversion.ListOptions) (runtime.Object, error) {
	if options == nil {
		options = &internalversion.ListOptions{}
	}
	hide := extras != nil && extras.HideDraftsByDefault(ctx)
	opts := *options
	opts.LabelSelector = applyDraftListSelector(options.LabelSelector, hide)
	return store.List(ctx, &opts)
}

func (d dashboardStorageWrapper) Update(ctx context.Context, name string, objInfo rest.UpdatedObjectInfo, createValidation rest.ValidateObjectFunc, updateValidation rest.ValidateObjectUpdateFunc, forceAllowCreate bool, options *metav1.UpdateOptions) (runtime.Object, bool, error) {
	ns, err := request.NamespaceInfoFrom(ctx, true)
	if err != nil {
		return nil, false, err
	}

	obj, created, err := d.Storage.Update(ctx, name, objInfo, createValidation, updateValidation, forceAllowCreate, options)
	if err != nil || (options != nil && dryrun.IsDryRun(options.DryRun)) {
		return obj, created, err
	}
	if ns.OrgID > 0 && d.live != nil {
		m, err := utils.MetaAccessor(obj)
		if err == nil {
			if err := d.live.DashboardSaved(ns.Value, name, m.GetResourceVersion()); err != nil {
				logging.FromContext(ctx).Info("live dashboard update failed", "err", err)
			}
		}
	}
	return obj, created, err
}

func (d dashboardStorageWrapper) Delete(ctx context.Context, name string, deleteValidation rest.ValidateObjectFunc, options *metav1.DeleteOptions) (runtime.Object, bool, error) {
	ns, err := request.NamespaceInfoFrom(ctx, true)
	if err != nil {
		return nil, false, err
	}
	obj, async, err := d.Storage.Delete(ctx, name, deleteValidation, options)
	if err != nil || (options != nil && dryrun.IsDryRun(options.DryRun)) {
		return obj, async, err
	}
	if ns.OrgID > 0 && d.live != nil {
		if err := d.live.DashboardDeleted(ns.Value, name); err != nil {
			logging.FromContext(ctx).Info("live dashboard update failed", "err", err)
		}
	}
	// With the flag on, the App Platform path (the store's afterDelete hook) deletes permissions, so
	// skip the legacy deletion here to avoid a double call. Standalone never registers this wrapper.
	if d.iamFeatures.ResourcePermissionsAPI {
		return obj, async, nil
	}
	if accessErr := d.dashboardPermissionsSvc.DeleteResourcePermissions(ctx, ns.OrgID, name); accessErr != nil {
		return obj, async, accessErr
	}
	return obj, async, nil
}

func (d dashboardStorageWrapper) Get(ctx context.Context, name string, options *metav1.GetOptions) (runtime.Object, error) {
	if name == home.DASHBOARD_NAME && d.homeDashboard != nil {
		return d.homeDashboard.Get(d.apiVersion)
	}

	return d.Storage.Get(ctx, name, options)
}
