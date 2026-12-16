package folder

import (
	"context"
	"errors"
	"fmt"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/tools/cache"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/clientauth"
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
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// inProcessResyncPeriod is how often an in-process controller without NATS re-lists folders, since the
// server serves no folder watch. It is how long a delete waits to be seen.
const inProcessResyncPeriod = 10 * time.Second

// inProcessResync is the re-list interval of an in-process controller. With NATS delivering changes
// the re-list is only a backstop, so it must not scan every folder key on every replica every few seconds.
func inProcessResync(subscriber nats.Subscriber) time.Duration {
	if nats.Enabled(subscriber) {
		return cascadedelete.ResyncPeriod
	}
	return inProcessResyncPeriod
}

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
	Build:       func(rt *runner.Runtime) (*runner.Parts, error) { return build(rt, nil) },
}

// InProcessDeps are the clients the Grafana server gives a controller it hosts.
type InProcessDeps struct {
	// Search finds a folder's children. The caller makes it authorize its calls.
	Search resourcepb.ResourceIndexClient
	// Keys lists the folders' keys, which the controller re-lists in place of a watch.
	Keys keysapi.Lister
	// LegacyDB is the server's own database, which holds the alert rules and library panels of the
	// stack the server runs. The registered factory is not used in-process: it may need remote clients.
	LegacyDB legacysql.LegacyDatabaseProvider
	// RegisterWake, when set, lets the server's folder API queue a folder it marks terminating, so a
	// delete does not wait for the next re-list. It is not used when NATS is enabled. The controller
	// unregisters before it stops.
	RegisterWake func(wake func(namespace, name string)) (unregister func())
	// ActAs makes a delete as the requester of a folder's cascade, when delete_as_requester is on.
	ActAs cascadedelete.ActAs
}

// openLegacyDB hands out the server's database, which the server owns and closes.
func (d *InProcessDeps) openLegacyDB(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
	if d.LegacyDB == nil {
		return nil, func() {}, errors.New("an in-process folder controller requires a legacy database provider")
	}
	return d.LegacyDB, func() {}, nil
}

// NewInProcess returns the operator for a Grafana server that hosts it. The server owns deps.
func NewInProcess(deps InProcessDeps) runner.Operator {
	op := Operator
	op.Build = func(rt *runner.Runtime) (*runner.Parts, error) { return build(rt, &deps) }
	return op
}

func pendingRecoveryEnabled(cfg *setting.Cfg) bool {
	return cfg.SectionWithEnvOverrides("operator").Key("pending_deletion_recovery").MustBool(true)
}

func deleteAsRequesterEnabled(cfg *setting.Cfg) bool {
	return cfg.SectionWithEnvOverrides("operator").Key("delete_as_requester").MustBool(false)
}

// requesterActAs is how the controller deletes a folder's contents as their requester, or nil to
// delete them as itself. The standalone operator exchanges its token for one on behalf of the
// requester, which needs its access policy to hold grafana-id-token:sign, so it stays off until a
// deployment has granted that. The transport exchanges again for each delete; the exchange up front
// catches a refusal before alert rules, which are deleted in the database, go as the requester.
func requesterActAs(cfg *setting.Cfg, in *InProcessDeps, exchanger authnlib.TokenExchanger) cascadedelete.ActAs {
	if !deleteAsRequesterEnabled(cfg) {
		return nil
	}
	if in != nil {
		return in.ActAs
	}
	return func(ctx context.Context, subject *authnlib.TokenExchangeSubject) (func(context.Context) context.Context, error) {
		if _, err := exchanger.Exchange(ctx, authnlib.TokenExchangeRequest{
			Audiences: []string{folderGVR.Group},
			Namespace: subject.Namespace,
			Subject:   subject,
		}); err != nil {
			return nil, fmt.Errorf("act on behalf of %s: %w", subject.Sub, err)
		}
		return func(ctx context.Context) context.Context { return clientauth.WithOnBehalfOf(ctx, subject) }, nil
	}
}

// build wires the controller. in is nil for a standalone operator.
func build(rt *runner.Runtime, in *InProcessDeps) (*runner.Parts, error) {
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
	// Recovery is on unless explicitly disabled. Against an apiserver that does not serve the resource
	// the scan logs an error each period and inline timestamp capture stays off until a scan succeeds.
	if pendingRecoveryEnabled(rt.Cfg) {
		controllerOptions = append(controllerOptions,
			cascadedelete.WithPendingRecovery(cascadedelete.NewPendingClient(folders)),
			cascadedelete.WithPendingMetrics(rt.Registerer),
		)
	}

	var exchanger authnlib.TokenExchanger
	if in == nil && deleteAsRequesterEnabled(rt.Cfg) {
		remote, err := runner.Remote(rt.Clients)
		if err != nil {
			return nil, err
		}
		if exchanger, err = remote.TokenExchangeClient(); err != nil {
			return nil, fmt.Errorf("delete_as_requester: %w", err)
		}
	}
	if actAs := requesterActAs(rt.Cfg, in, exchanger); actAs != nil {
		controllerOptions = append(controllerOptions, cascadedelete.WithActAsRequester(actAs))
		rt.Logger.Info("folder contents are deleted as the user who requested the delete")
	} else if deleteAsRequesterEnabled(rt.Cfg) {
		// Deleting only some kinds as the user would attribute the cascade partly to the service.
		rt.Logger.Warn("delete_as_requester is on, but the server gave the controller no way to act as the requester; deleting folder contents as the service")
	}

	if in != nil {
		// Without a watch, a subfolder just deleted would wait for the next re-list.
		controllerOptions = append(controllerOptions, cascadedelete.WithSubfolderWake())
	}

	openDB := openLegacyDB
	if in != nil {
		openDB = in.openLegacyDB
	}

	return &runner.Parts{Run: func(ctx context.Context, ready func()) error {
		var searchClient resourcepb.ResourceIndexClient
		if in != nil {
			searchClient = in.Search
		} else {
			client, closeSearchClient, err := buildSearchClient(rt.Cfg, rt.Logger, rt.Tracer, rt.Registerer)
			if err != nil {
				return err
			}
			defer closeSearchClient()
			searchClient = client
		}
		router := groupRouter{
			byGroup:  map[string]dynamic.Interface{dashboardGVR.Group: dynamic.New(dashboardClient)},
			fallback: folders,
		}
		handlers, closeHandlers, err := buildCascadeHandlers(ctx, rt, openDB, searchClient, cascadedelete.NewDynamicClients(router))
		if err != nil {
			return err
		}
		defer closeHandlers()
		controller := cascadedelete.NewDefaultControllerWithOptions(router, searchClient, controllerOptions, handlers...)
		// Run shuts the queue down itself, but only once the workers start; every earlier return needs it too.
		defer controller.ShutDown()
		// With NATS, deltas already deliver the delete; the wake only stands in for a missing watch.
		if in != nil && in.RegisterWake != nil && !nats.Enabled(rt.Subscriber) {
			// Run shuts the queue down before this unregisters, so a wake can arrive after; the queue
			// drops it. On an early return, this runs before the deferred ShutDown.
			defer in.RegisterWake(controller.Wake)()
		}
		handler := controller.Handler()

		var reg cache.ResourceEventHandlerRegistration
		if in != nil || nats.Enabled(rt.Subscriber) {
			keys, resync := keysapi.NewHTTPLister(restClient, folderGVR), cascadedelete.ResyncPeriod
			if in != nil {
				keys, resync = in.Keys, inProcessResync(rt.Subscriber)
			}
			listFolders := func(ctx context.Context, opts metav1.ListOptions) (runtime.Object, error) {
				list, err := folders.Resource(folderGVR).List(ctx, opts)
				if err != nil {
					return nil, err
				}
				return list, nil
			}
			inf := newFolderInformer(rt.Subscriber, keys, listFolders, resync)
			reg, err = inf.AddEventHandler(handler)
			if err != nil {
				return err
			}
			// Run unsubscribes and abandons an in-flight list on stop; the server may close the clients
			// they use as soon as this returns.
			infCtx, stopInformer := context.WithCancel(ctx)
			infDone := make(chan struct{})
			go func() {
				defer close(infDone)
				inf.Run(infCtx.Done())
			}()
			defer func() {
				stopInformer()
				<-infDone
			}()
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

func openLegacyDB(ctx context.Context, rt *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error) {
	if legacyDBFactory == nil {
		return nil, func() {}, errors.New("folder controller requires a registered tenant database provider")
	}
	provider, closeDB, err := legacyDBFactory(ctx, rt)
	if closeDB == nil {
		// Callers defer the returned closer unconditionally.
		closeDB = func() {}
	}
	if err == nil && provider == nil {
		err = errors.New("no tenant database provider configured")
	}
	if err != nil {
		// build returns before it defers the closer, so whatever the factory opened is closed here.
		closeDB()
		return nil, func() {}, fmt.Errorf("open legacy database: %w", err)
	}
	return provider, closeDB, nil
}

func cascadeHandlers(ctx context.Context, rt *runner.Runtime, searcher resourcepb.ResourceIndexClient, clients *cascadedelete.DynamicClients) ([]cascadedelete.KindHandler, func(), error) {
	return buildCascadeHandlers(ctx, rt, openLegacyDB, searcher, clients)
}

// buildCascadeHandlers builds the handlers over whichever legacy database open returns.
func buildCascadeHandlers(ctx context.Context, rt *runner.Runtime, open func(context.Context, *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error), searcher resourcepb.ResourceIndexClient, clients *cascadedelete.DynamicClients) ([]cascadedelete.KindHandler, func(), error) {
	provider, closeDB, err := open(ctx, rt)
	if err != nil {
		return nil, closeDB, err
	}
	list, del := legacyDBTimeouts(rt.Cfg)
	panels := cascadedelete.NewLibraryPanelHandler(provider, rt.Cfg, searcher, clients, list, del)
	store := newRuleStore(rt, provider, list)
	// The cleaner must cover no more than the rule lister counts, so it is built with the rule store
	// alone rather than the wired ContentsCleaner, which also deletes library elements.
	alertRules := cascadedelete.NewAlertRuleHandler(
		store,
		boundedContentsDeleter{cleaner.NewUncheckedContentsCleaner(store), del},
	)
	// A full batch of referenced panels must not starve rule cleanup on every retry.
	return []cascadedelete.KindHandler{alertRules, panels}, closeDB, nil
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
