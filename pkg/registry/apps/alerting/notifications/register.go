package notifications

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unsafe"

	"github.com/open-feature/go-sdk/openfeature"
	"k8s.io/apimachinery/pkg/conversion"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	restclient "k8s.io/client-go/rest"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/simple"

	"github.com/grafana/grafana/apps/alerting/notifications/pkg/apis"
	v0alpha1 "github.com/grafana/grafana/apps/alerting/notifications/pkg/apis/alertingnotifications/v0alpha1"
	v1beta1 "github.com/grafana/grafana/apps/alerting/notifications/pkg/apis/alertingnotifications/v1beta1"
	notificationsApp "github.com/grafana/grafana/apps/alerting/notifications/pkg/app"
	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/registry/apps/alerting/notifications/config"
	"github.com/grafana/grafana/pkg/registry/apps/alerting/notifications/inhibitionrule"
	"github.com/grafana/grafana/pkg/registry/apps/alerting/notifications/integrationtypeschema"
	"github.com/grafana/grafana/pkg/registry/apps/alerting/notifications/receiver"
	"github.com/grafana/grafana/pkg/registry/apps/alerting/notifications/routingtree"
	"github.com/grafana/grafana/pkg/registry/apps/alerting/notifications/templategroup"
	"github.com/grafana/grafana/pkg/registry/apps/alerting/notifications/timeinterval"
	"github.com/grafana/grafana/pkg/services/apiserver/appinstaller"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert"
	ac "github.com/grafana/grafana/pkg/services/ngalert/accesscontrol"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	"github.com/grafana/grafana/pkg/setting"
)

// syncableAMImplementations must stay in sync with the matching constant in
// the legacy admin_config HTTP API (pkg/services/ngalert/api/api_configuration.go)
// so both validation paths accept the same set.
var syncableAMImplementations = []string{"mimir", "cortex"}

// defaultAMImplementation is what an alertmanager datasource without an "implementation" setting
// counts as. It must match the one in the legacy admin_config HTTP API for the same reason.
const defaultAMImplementation = "mimir"

var (
	_ appsdkapiserver.AppInstaller       = (*AppInstaller)(nil)
	_ appinstaller.LegacyStorageProvider = (*AppInstaller)(nil)
	_ appinstaller.AuthorizerProvider    = (*AppInstaller)(nil)
)

type AppInstaller struct {
	appsdkapiserver.AppInstaller
	cfg *setting.Cfg
	ng  *ngalert.AlertNG
}

// newExternalSyncDatasourceValidator builds the admission check for the Config
// kind's spec.externalAlertmanagerSync.datasourceUid: requires the sync feature
// flag (checked first — with it off the syncer is fully disabled), rejects writes
// while the operator ini override is set, and verifies the datasource is a
// syncable Alertmanager. A UID stored before the override was set stays dormant
// and reactivates if the override is cleared; clearing the spec value is allowed
// even while the override is set.
func newExternalSyncDatasourceValidator(cfg *setting.Cfg, ds datasources.DataSourceService) func(ctx context.Context, uid string) error {
	return func(ctx context.Context, uid string) error {
		ofClient := openfeature.NewDefaultClient()
		if !ofClient.Boolean(ctx, featuremgmt.FlagAlertingSyncExternalAlertmanager, false, openfeature.EvaluationContextFromContext(ctx)) {
			return fmt.Errorf("external alertmanager UID sync is disabled on this instance")
		}

		if cfg == nil {
			return fmt.Errorf("server configuration unavailable; cannot verify operator override")
		}
		if cfg.UnifiedAlerting.ExternalAlertmanagerUID != "" {
			return fmt.Errorf("external alertmanager UID is managed by the operator (unified_alerting.external_alertmanager_uid); cannot be changed via API")
		}

		ns, err := request.NamespaceInfoFrom(ctx, true)
		if err != nil {
			return fmt.Errorf("resolve org from request namespace: %w", err)
		}

		got, err := ds.GetDataSource(ctx, &datasources.GetDataSourceQuery{
			UID:   uid,
			OrgID: ns.OrgID,
		})
		if err != nil {
			if errors.Is(err, datasources.ErrDataSourceNotFound) {
				return fmt.Errorf("datasource not found")
			}
			return fmt.Errorf("look up datasource: %w", err)
		}
		if got.Type != datasources.DS_ALERTMANAGER {
			return fmt.Errorf("datasource must be of type alertmanager")
		}
		impl := strings.ToLower(got.JsonData.Get("implementation").MustString(""))
		if impl == "" {
			impl = defaultAMImplementation
		}
		if !slices.Contains(syncableAMImplementations, impl) {
			return fmt.Errorf("%q implementation is not supported for sync (must be one of: %s); use the convert API for manual config import",
				impl, strings.Join(syncableAMImplementations, ", "))
		}
		return nil
	}
}

func RegisterAppInstaller(
	cfg *setting.Cfg,
	ng *ngalert.AlertNG,
) (*AppInstaller, error) {
	if ng.IsDisabled() {
		log.New("app-registry").Info("Skipping Kubernetes Alerting Notifications API server (notifications.alerting.grafana.app): Unified Alerting is disabled")
		return nil, nil
	}

	installer := &AppInstaller{
		cfg: cfg,
		ng:  ng,
	}
	customCfg := notificationsApp.Config{
		ReceiverTestingHandler:         receiver.New(ng.Api.ReceiverTestService),
		IntegrationTypeSchemaHandler:   integrationtypeschema.New(ac.NewReceiverAccess[*ngmodels.Receiver](ng.Api.AccessControl, false), cfg.UnifiedAlerting.AllowedIntegrations),
		ValidateExternalSyncDatasource: newExternalSyncDatasourceValidator(cfg, ng.DataSourceService),
	}

	localManifest := apis.LocalManifest()

	provider := simple.NewAppProvider(localManifest, nil, notificationsApp.New)

	appConfig := app.Config{
		KubeConfig:     restclient.Config{}, // this will be overridden by the installer's InitializeApp method
		ManifestData:   *localManifest.ManifestData,
		SpecificConfig: &customCfg,
	}

	i, err := appsdkapiserver.NewDefaultAppInstaller(provider, appConfig, &apis.GoTypeAssociator{})
	if err != nil {
		return nil, err
	}
	installer.AppInstaller = i

	return installer, nil
}

func (a AppInstaller) GetAuthorizer() authorizer.Authorizer {
	authz := a.ng.Api.AccessControl
	routesPermissions := a.ng.RouteResourcePermissions
	return authorizer.AuthorizerFunc(
		func(ctx context.Context, a authorizer.Attributes) (authorizer.Decision, string, error) {
			switch a.GetResource() {
			case inhibitionrule.ResourceInfo.GroupResource().Resource:
				return inhibitionrule.Authorize(ctx, ac.NewInhibitionRuleAccess(authz), a)
			case templategroup.ResourceInfo.GroupResource().Resource:
				return templategroup.Authorize(ctx, authz, a)
			case timeinterval.ResourceInfo.GroupResource().Resource:
				return timeinterval.Authorize(ctx, authz, a)
			case receiver.ResourceInfo.GroupResource().Resource:
				return receiver.Authorize(ctx, ac.NewReceiverAccess[*ngmodels.Receiver](authz, false), a)
			case routingtree.ResourceInfo.GroupResource().Resource:
				return routingtree.Authorize(ctx, ac.NewRouteAccess[*v1.ManagedRoute](authz, routesPermissions, false), a)
			case config.ResourceInfo.GroupResource().Resource:
				return config.Authorize(ctx, authz, a)
			}
			return authorizer.DecisionNoOpinion, "", nil
		})
}

func (a AppInstaller) GetLegacyStorage(gvr schema.GroupVersionResource) grafanarest.Storage {
	namespacer := request.GetNamespaceMapper(a.cfg)
	api := a.ng.Api
	// Match on group+resource only (ignoring version) so that both v0alpha1 and v1beta1
	// requests are served by the same legacy storage.
	switch gvr.Resource {
	case inhibitionrule.ResourceInfo.GroupResource().Resource:
		return inhibitionrule.NewStorage(api.InhibitionRules, namespacer)
	case receiver.ResourceInfo.GroupResource().Resource:
		return receiver.NewStorage(api.ReceiverService, namespacer, api.ReceiverService)
	case timeinterval.ResourceInfo.GroupResource().Resource:
		srv := api.MuteTimings
		//nolint:staticcheck // not yet migrated to OpenFeature
		if a.ng.FeatureToggles.IsEnabledGlobally(featuremgmt.FlagAlertingImportAlertmanagerAPI) {
			srv = srv.WithIncludeImported()
		}
		return timeinterval.NewStorage(srv, namespacer)
	case templategroup.ResourceInfo.GroupResource().Resource:
		srv := api.Templates
		//nolint:staticcheck // not yet migrated to OpenFeature
		if a.ng.FeatureToggles.IsEnabledGlobally(featuremgmt.FlagAlertingImportAlertmanagerAPI) {
			srv = srv.WithIncludeImported()
		}
		return templategroup.NewStorage(srv, namespacer)
	case routingtree.ResourceInfo.GroupResource().Resource:
		return routingtree.NewStorage(api.RouteService, namespacer, api.RouteService)
	case config.ResourceInfo.GroupResource().Resource:
		// Config has no legacy backend — returning nil makes the apiserver
		// serve it directly from unified storage (no dual writer).
		return nil
	}
	panic("unknown legacy storage requested: " + gvr.String())
}

// AddToScheme overrides the embedded AppInstaller to also register list conversion functions
// between v0alpha1 and v1beta1. The SDK only registers conversions for individual kinds;
// list conversions must be added manually.
func (a AppInstaller) AddToScheme(scheme *runtime.Scheme) error {
	if err := a.AppInstaller.AddToScheme(scheme); err != nil {
		return err
	}
	return registerListConversions(scheme)
}

// registerListConversions adds bidirectional v0alpha1 ↔ v1beta1 list conversion functions to
// the scheme for every notification resource type.
func registerListConversions(scheme *runtime.Scheme) error {
	// Individual item types have identical memory layouts between v0alpha1 and v1beta1,
	// so we reinterpret each item pointer directly — the same approach used by conversion-gen
	// for layout-identical types. We must allocate a fresh Items slice to avoid aliasing the
	// backing array across both list objects, and set each item's TypeMeta to the target version.
	// The list-level TypeMeta is set by the scheme's setTargetKind after this function returns.
	type convPair struct {
		src, dst  interface{}
		convertFn conversion.ConversionFunc
	}
	pairs := []convPair{
		{
			(*v0alpha1.ConfigList)(nil), (*v1beta1.ConfigList)(nil),
			func(in, out interface{}, _ conversion.Scope) error {
				inList := in.(*v0alpha1.ConfigList)
				outList := out.(*v1beta1.ConfigList)
				inList.ListMeta.DeepCopyInto(&outList.ListMeta)
				outList.Items = make([]v1beta1.Config, len(inList.Items))
				itemGVK := v1beta1.ConfigKind().GroupVersionKind()
				for i := range inList.Items {
					outList.Items[i] = *(*v1beta1.Config)(unsafe.Pointer(&inList.Items[i])) // #nosec G103 nosemgrep: go.lang.security.audit.unsafe.use-of-unsafe-block
					outList.Items[i].SetGroupVersionKind(itemGVK)
				}
				return nil
			},
		},
		{
			(*v1beta1.ConfigList)(nil), (*v0alpha1.ConfigList)(nil),
			func(in, out interface{}, _ conversion.Scope) error {
				inList := in.(*v1beta1.ConfigList)
				outList := out.(*v0alpha1.ConfigList)
				inList.ListMeta.DeepCopyInto(&outList.ListMeta)
				outList.Items = make([]v0alpha1.Config, len(inList.Items))
				itemGVK := v0alpha1.ConfigKind().GroupVersionKind()
				for i := range inList.Items {
					outList.Items[i] = *(*v0alpha1.Config)(unsafe.Pointer(&inList.Items[i])) // #nosec G103 nosemgrep: go.lang.security.audit.unsafe.use-of-unsafe-block
					outList.Items[i].SetGroupVersionKind(itemGVK)
				}
				return nil
			},
		},
		{
			(*v0alpha1.ReceiverList)(nil), (*v1beta1.ReceiverList)(nil),
			func(in, out interface{}, _ conversion.Scope) error {
				inList := in.(*v0alpha1.ReceiverList)
				outList := out.(*v1beta1.ReceiverList)
				inList.ListMeta.DeepCopyInto(&outList.ListMeta)
				outList.Items = make([]v1beta1.Receiver, len(inList.Items))
				itemGVK := v1beta1.ReceiverKind().GroupVersionKind()
				for i := range inList.Items {
					outList.Items[i] = *(*v1beta1.Receiver)(unsafe.Pointer(&inList.Items[i])) // #nosec G103
					outList.Items[i].SetGroupVersionKind(itemGVK)
				}
				return nil
			},
		},
		{
			(*v1beta1.ReceiverList)(nil), (*v0alpha1.ReceiverList)(nil),
			func(in, out interface{}, _ conversion.Scope) error {
				inList := in.(*v1beta1.ReceiverList)
				outList := out.(*v0alpha1.ReceiverList)
				inList.ListMeta.DeepCopyInto(&outList.ListMeta)
				outList.Items = make([]v0alpha1.Receiver, len(inList.Items))
				itemGVK := v0alpha1.ReceiverKind().GroupVersionKind()
				for i := range inList.Items {
					outList.Items[i] = *(*v0alpha1.Receiver)(unsafe.Pointer(&inList.Items[i])) // #nosec G103
					outList.Items[i].SetGroupVersionKind(itemGVK)
				}
				return nil
			},
		},
		{
			(*v0alpha1.InhibitionRuleList)(nil), (*v1beta1.InhibitionRuleList)(nil),
			func(in, out interface{}, _ conversion.Scope) error {
				inList := in.(*v0alpha1.InhibitionRuleList)
				outList := out.(*v1beta1.InhibitionRuleList)
				inList.ListMeta.DeepCopyInto(&outList.ListMeta)
				outList.Items = make([]v1beta1.InhibitionRule, len(inList.Items))
				itemGVK := v1beta1.InhibitionRuleKind().GroupVersionKind()
				for i := range inList.Items {
					outList.Items[i] = *(*v1beta1.InhibitionRule)(unsafe.Pointer(&inList.Items[i])) // #nosec G103
					outList.Items[i].SetGroupVersionKind(itemGVK)
				}
				return nil
			},
		},
		{
			(*v1beta1.InhibitionRuleList)(nil), (*v0alpha1.InhibitionRuleList)(nil),
			func(in, out interface{}, _ conversion.Scope) error {
				inList := in.(*v1beta1.InhibitionRuleList)
				outList := out.(*v0alpha1.InhibitionRuleList)
				inList.ListMeta.DeepCopyInto(&outList.ListMeta)
				outList.Items = make([]v0alpha1.InhibitionRule, len(inList.Items))
				itemGVK := v0alpha1.InhibitionRuleKind().GroupVersionKind()
				for i := range inList.Items {
					outList.Items[i] = *(*v0alpha1.InhibitionRule)(unsafe.Pointer(&inList.Items[i])) // #nosec G103
					outList.Items[i].SetGroupVersionKind(itemGVK)
				}
				return nil
			},
		},
		{
			(*v0alpha1.RoutingTreeList)(nil), (*v1beta1.RoutingTreeList)(nil),
			func(in, out interface{}, _ conversion.Scope) error {
				inList := in.(*v0alpha1.RoutingTreeList)
				outList := out.(*v1beta1.RoutingTreeList)
				inList.ListMeta.DeepCopyInto(&outList.ListMeta)
				outList.Items = make([]v1beta1.RoutingTree, len(inList.Items))
				itemGVK := v1beta1.RoutingTreeKind().GroupVersionKind()
				for i := range inList.Items {
					outList.Items[i] = *(*v1beta1.RoutingTree)(unsafe.Pointer(&inList.Items[i])) // #nosec G103
					outList.Items[i].SetGroupVersionKind(itemGVK)
				}
				return nil
			},
		},
		{
			(*v1beta1.RoutingTreeList)(nil), (*v0alpha1.RoutingTreeList)(nil),
			func(in, out interface{}, _ conversion.Scope) error {
				inList := in.(*v1beta1.RoutingTreeList)
				outList := out.(*v0alpha1.RoutingTreeList)
				inList.ListMeta.DeepCopyInto(&outList.ListMeta)
				outList.Items = make([]v0alpha1.RoutingTree, len(inList.Items))
				itemGVK := v0alpha1.RoutingTreeKind().GroupVersionKind()
				for i := range inList.Items {
					outList.Items[i] = *(*v0alpha1.RoutingTree)(unsafe.Pointer(&inList.Items[i])) // #nosec G103
					outList.Items[i].SetGroupVersionKind(itemGVK)
				}
				return nil
			},
		},
		{
			(*v0alpha1.TemplateGroupList)(nil), (*v1beta1.TemplateGroupList)(nil),
			func(in, out interface{}, _ conversion.Scope) error {
				inList := in.(*v0alpha1.TemplateGroupList)
				outList := out.(*v1beta1.TemplateGroupList)
				inList.ListMeta.DeepCopyInto(&outList.ListMeta)
				outList.Items = make([]v1beta1.TemplateGroup, len(inList.Items))
				itemGVK := v1beta1.TemplateGroupKind().GroupVersionKind()
				for i := range inList.Items {
					outList.Items[i] = *(*v1beta1.TemplateGroup)(unsafe.Pointer(&inList.Items[i])) // #nosec G103
					outList.Items[i].SetGroupVersionKind(itemGVK)
				}
				return nil
			},
		},
		{
			(*v1beta1.TemplateGroupList)(nil), (*v0alpha1.TemplateGroupList)(nil),
			func(in, out interface{}, _ conversion.Scope) error {
				inList := in.(*v1beta1.TemplateGroupList)
				outList := out.(*v0alpha1.TemplateGroupList)
				inList.ListMeta.DeepCopyInto(&outList.ListMeta)
				outList.Items = make([]v0alpha1.TemplateGroup, len(inList.Items))
				itemGVK := v0alpha1.TemplateGroupKind().GroupVersionKind()
				for i := range inList.Items {
					outList.Items[i] = *(*v0alpha1.TemplateGroup)(unsafe.Pointer(&inList.Items[i])) // #nosec G103
					outList.Items[i].SetGroupVersionKind(itemGVK)
				}
				return nil
			},
		},
		{
			(*v0alpha1.TimeIntervalList)(nil), (*v1beta1.TimeIntervalList)(nil),
			func(in, out interface{}, _ conversion.Scope) error {
				inList := in.(*v0alpha1.TimeIntervalList)
				outList := out.(*v1beta1.TimeIntervalList)
				inList.ListMeta.DeepCopyInto(&outList.ListMeta)
				outList.Items = make([]v1beta1.TimeInterval, len(inList.Items))
				itemGVK := v1beta1.TimeIntervalKind().GroupVersionKind()
				for i := range inList.Items {
					outList.Items[i] = *(*v1beta1.TimeInterval)(unsafe.Pointer(&inList.Items[i])) // #nosec G103
					outList.Items[i].SetGroupVersionKind(itemGVK)
				}
				return nil
			},
		},
		{
			(*v1beta1.TimeIntervalList)(nil), (*v0alpha1.TimeIntervalList)(nil),
			func(in, out interface{}, _ conversion.Scope) error {
				inList := in.(*v1beta1.TimeIntervalList)
				outList := out.(*v0alpha1.TimeIntervalList)
				inList.ListMeta.DeepCopyInto(&outList.ListMeta)
				outList.Items = make([]v0alpha1.TimeInterval, len(inList.Items))
				itemGVK := v0alpha1.TimeIntervalKind().GroupVersionKind()
				for i := range inList.Items {
					outList.Items[i] = *(*v0alpha1.TimeInterval)(unsafe.Pointer(&inList.Items[i])) // #nosec G103
					outList.Items[i].SetGroupVersionKind(itemGVK)
				}
				return nil
			},
		},
	}
	for _, p := range pairs {
		if err := scheme.AddConversionFunc(p.src, p.dst, p.convertFn); err != nil {
			return err
		}
	}
	return nil
}
