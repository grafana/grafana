package folder

import (
	"context"
	"errors"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/tools/cache"

	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/operators/runner"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder/cascadedelete"
	"github.com/grafana/grafana/pkg/services/folder/cleaner"
	"github.com/grafana/grafana/pkg/services/ngalert/store/rules"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

var folderGVR = schema.GroupVersionResource{
	Group:    "folder.grafana.app",
	Version:  "v1",
	Resource: "folders",
}

// dashboardGVR names the group whose server the cascade deletes dashboards on.
var dashboardGVR = schema.GroupVersionResource{
	Group:    "dashboard.grafana.app",
	Version:  "v1",
	Resource: "dashboards",
}

// Operator runs the folder cascade-delete controller: it watches Folder objects and, for each
// terminating folder carrying the cascade finalizer, deletes its contents and releases it.
//
// The delta source is NATS-backed when [nats] is enabled — falling back to
// re-list-only if the live subscription can't open, rather than blocking
// readiness on it — otherwise a plain apiserver watch, matching the pattern
// in pkg/registry/apis/provisioning/informer's delta sources.
var Operator = runner.Operator{
	Name:        "folder-controller",
	Description: "Delete the contents of folders being cascade-deleted",
	Build:       build,
}

func build(rt *runner.Runtime) (*runner.Parts, error) {
	restClient, err := runner.RESTClient(rt.Clients, "folders_server_url", folderGVR.Group)
	if err != nil {
		return nil, err
	}
	dashboardClient, err := runner.RESTClient(rt.Clients, "dashboards_server_url", dashboardGVR.Group)
	if err != nil {
		return nil, err
	}

	folders := dynamic.New(restClient)
	var controllerOptions []cascadedelete.ControllerOption
	section := rt.Cfg.SectionWithEnvOverrides("operator")
	if namespace := section.Key("panel_owner_namespace").String(); namespace != "" {
		ns, err := types.ParseNamespace(namespace)
		if err != nil || ns.OrgID < 1 || (namespace != types.OrgNamespaceFormatter(ns.OrgID) && (ns.StackID < 1 || namespace != types.CloudNamespaceFormatter(ns.StackID))) {
			return nil, errors.New("panel_owner_namespace must name one canonical tenant namespace")
		}
		owner, err := runner.RESTClient(rt.Clients, "panel_owner_server_url", dashboardGVR.Group)
		if err != nil {
			return nil, err
		}
		controllerOptions = append(controllerOptions, cascadedelete.WithPanelOwner(namespace, owner))
	}
	if section.Key("pending_deletion_recovery").MustBool(false) {
		controllerOptions = append(controllerOptions,
			cascadedelete.WithPendingRecovery(cascadedelete.NewPendingClient(folders)),
			cascadedelete.WithPendingMetrics(rt.Registerer),
		)
	}

	return &runner.Parts{Run: func(ctx context.Context, ready func()) error {
		searchClient, closeSearchClient, err := buildSearchClient(rt.Cfg, rt.Logger, rt.Tracer, rt.Registerer)
		if err != nil {
			return err
		}
		defer closeSearchClient()
		handlers, closeHandlers, err := legacyHandlers(ctx, rt)
		if err != nil {
			return err
		}
		defer closeHandlers()
		legacyKinds := make([]string, 0, len(handlers))
		for _, h := range handlers {
			legacyKinds = append(legacyKinds, string(h.Kind))
		}
		// An empty list means no legacy database is wired and the cascade covers unified storage
		// alone, which is otherwise silent.
		rt.Logger.Info("folder cascade child kinds in a legacy database", "kinds", legacyKinds)
		controller := cascadedelete.NewDefaultControllerWithOptions(groupRouter{
			byGroup:  map[string]dynamic.Interface{dashboardGVR.Group: dynamic.New(dashboardClient)},
			fallback: folders,
		}, searchClient, controllerOptions, handlers...)
		// Run shuts the queue down itself, but only once the workers start; every earlier return needs it too.
		defer controller.ShutDown()
		handler := controller.Handler()

		var reg cache.ResourceEventHandlerRegistration
		if nats.Enabled(rt.Subscriber) {
			inf := newFolderInformer(rt.Subscriber, keysapi.NewHTTPLister(restClient, folderGVR))
			reg, err = inf.AddEventHandler(handler)
			if err != nil {
				return err
			}
			go inf.Run(ctx.Done())
		} else {
			factory := dynamicinformer.NewFilteredDynamicSharedInformerFactory(folders, cascadedelete.ResyncPeriod, "", nil)
			reg, err = factory.ForResource(folderGVR).Informer().AddEventHandler(handler)
			if err != nil {
				return err
			}
			factory.Start(ctx.Done())
		}

		return runner.SyncThenRun(ctx, ready, func(ctx context.Context) {
			controller.Run(ctx, cascadedelete.DefaultWorkers)
		}, reg.HasSynced)
	}}, nil
}

// legacyHandlers builds the child-kind handlers for resources that live in a stack's legacy
// database rather than unified storage. Without a registered factory, or without
// [legacy_databases] configured, there are none and the cascade covers unified storage only.
func legacyHandlers(ctx context.Context, rt *runner.Runtime) ([]cascadedelete.KindHandler, func(), error) {
	if legacyDBFactory == nil {
		return nil, func() {}, nil
	}
	provider, closeDB, err := legacyDBFactory(ctx, rt)
	if closeDB == nil {
		// Callers defer the returned closer unconditionally.
		closeDB = func() {}
	}
	if err != nil {
		// build returns before it defers the closer, so whatever the factory opened is closed here.
		closeDB()
		return nil, func() {}, fmt.Errorf("open legacy database: %w", err)
	}
	if provider == nil {
		return nil, closeDB, nil
	}
	list, del := legacyDBTimeouts(rt.Cfg)
	store := newRuleStore(rt, provider, list)
	// The cleaner must cover no more than the rule lister counts, so it is built with the rule store
	// alone rather than the wired ContentsCleaner, which also deletes library elements.
	handler := cascadedelete.NewAlertRuleHandler(
		configuredRuleLister{store},
		boundedContentsDeleter{cleaner.NewUncheckedContentsCleaner(store), del},
	)
	return []cascadedelete.KindHandler{handler}, closeDB, nil
}

type configuredRuleLister struct {
	inner cascadedelete.RuleUIDLister
}

func (l configuredRuleLister) ListAlertRuleUIDsInFolder(ctx context.Context, orgID int64, folderUID string) ([]string, error) {
	uids, err := l.inner.ListAlertRuleUIDsInFolder(ctx, orgID, folderUID)
	if errors.Is(err, ErrLegacyDBNotConfigured) {
		return nil, nil
	}
	return uids, err
}

type boundedContentsDeleter struct {
	inner   cascadedelete.FolderContentsDeleter
	timeout time.Duration
}

func (d boundedContentsDeleter) DeleteInFolder(ctx context.Context, namespace, folderUID string, user identity.Requester) error {
	if d.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.timeout)
		defer cancel()
	}
	return d.inner.DeleteInFolder(ctx, namespace, folderUID, user)
}

// newRuleStore builds the store the cascade deletes rules through. Only these fields are read on
// the delete path, so the rest are left unset.
func newRuleStore(rt *runner.Runtime, provider legacysql.LegacyDatabaseProvider, listTimeout time.Duration) *rules.RuleStore {
	// DeletedRuleRetention is this operator's, and applies to every stack it serves; 0 deletes
	// rules permanently, as it does anywhere else. See the README.
	return &rules.RuleStore{
		Cfg:                    setting.UnifiedAlertingSettings{DeletedRuleRetention: rt.Cfg.UnifiedAlerting.DeletedRuleRetention},
		FeatureToggles:         featuremgmt.WithFeatures(),
		Logger:                 log.New("ngalert.rulestore"),
		LegacyDatabaseProvider: provider,
		FolderRuleListTimeout:  listTimeout,
	}
}
