package folder

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	authnlib "github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	pending "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/folder/cascadedelete"
	"github.com/grafana/grafana/pkg/services/folder/cleaner"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/store/rules"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationPendingFolderDeleteResourceDisabled(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		AppModeProduction: true, DisableAnonymous: true, APIServerStorageType: "unified",
		EnableFeatureToggles:           []string{featuremgmt.FlagKubernetesFolderCascadeDelete, featuremgmt.FlagFolderPendingDeletionWrites},
		PendingDeletionResourceEnabled: false,
	})
	dyn, err := dynamic.NewForConfig(helper.NewAdminRestConfig())
	require.NoError(t, err)
	ctx := t.Context()
	ns := helper.Namespacer(helper.Org1.Admin.Identity.GetOrgID())
	for _, version := range []string{"v1", "v1beta1"} {
		t.Run(version, func(t *testing.T) {
			gvr := folders.FolderResourceInfo.GroupVersionResource()
			gvr.Version = version
			client := dyn.Resource(gvr).Namespace(ns)
			root, err := client.Create(ctx, newFolderObject(gvr.GroupVersion().String(), "unavailable-"+version), metav1.CreateOptions{})
			require.NoError(t, err)
			child := newFolderObject(gvr.GroupVersion().String(), "child-"+version)
			child.SetAnnotations(map[string]string{utils.AnnoKeyFolder: root.GetName()})
			child, err = client.Create(ctx, child, metav1.CreateOptions{})
			require.NoError(t, err)
			zero := int64(0)
			for _, options := range []metav1.DeleteOptions{{}, {GracePeriodSeconds: &zero}} {
				name := child.GetName()
				if options.GracePeriodSeconds != nil {
					name = root.GetName()
				}
				err = client.Delete(ctx, name, options)
				require.True(t, apierrors.IsServiceUnavailable(err), "expected fail-closed 503: %v", err)
				for _, original := range []*unstructured.Unstructured{root, child} {
					remaining, err := client.Get(ctx, original.GetName(), metav1.GetOptions{})
					require.NoError(t, err)
					require.Equal(t, original.GetUID(), remaining.GetUID())
					require.Equal(t, original.GetResourceVersion(), remaining.GetResourceVersion())
					require.Nil(t, remaining.GetDeletionTimestamp())
				}
			}
		})
	}
}

func TestIntegrationPendingFolderDeleteRecording(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		AppModeProduction: true, DisableAnonymous: true, APIServerStorageType: "unified",
		EnableFeatureToggles:           []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController, featuremgmt.FlagFolderPendingDeletionWrites},
		PendingDeletionResourceEnabled: true,
	})
	dyn, err := dynamic.NewForConfig(helper.NewAdminRestConfig())
	require.NoError(t, err)
	ns := helper.Namespacer(helper.Org1.Admin.Identity.GetOrgID())
	ctx := t.Context()
	viewer, err := dynamic.NewForConfig(helper.Org1.Viewer.NewRestConfig())
	require.NoError(t, err)
	serviceCtx := identity.WithServiceIdentityContext(ctx, helper.Org1.Admin.Identity.GetOrgID())
	storage := helper.GetEnv().ResourceClient
	for _, version := range []string{"v1", "v1beta1"} {
		t.Run(version, func(t *testing.T) {
			gvr := folders.FolderResourceInfo.GroupVersionResource()
			gvr.Version = version
			client := dyn.Resource(gvr).Namespace(ns)
			obj, err := client.Create(ctx, newFolderObject("folder.grafana.app/"+version, "pending-"+version), metav1.CreateOptions{})
			require.NoError(t, err)
			key := &resourcepb.ResourceKey{Namespace: ns, Group: "folder.grafana.app", Resource: "pendingfolderdeletions", Name: pending.PendingDeletionName(obj.GetName(), string(obj.GetUID()))}
			_, err = viewer.Resource(gvr).Namespace(ns).Get(ctx, obj.GetName(), metav1.GetOptions{})
			require.NoError(t, err, "viewer must be able to read the folder")
			err = viewer.Resource(gvr).Namespace(ns).Delete(ctx, obj.GetName(), metav1.DeleteOptions{})
			require.True(t, apierrors.IsForbidden(err), "viewer cannot delete: %v", err)
			_, err = storage.Read(serviceCtx, &resourcepb.ReadRequest{Key: key})
			require.Equal(t, codes.NotFound, status.Code(err), "rejected delete must not create privileged intent")
			start := make(chan struct{})
			results := make(chan error, 2)
			for range 2 {
				go func() { <-start; results <- client.Delete(ctx, obj.GetName(), metav1.DeleteOptions{}) }()
			}
			close(start)
			for range 2 {
				err := <-results
				require.True(t, err == nil || apierrors.IsConflict(err), "unexpected concurrent delete failure: %v", err)
			}
			marked, err := client.Get(ctx, obj.GetName(), metav1.GetOptions{})
			require.NoError(t, err)
			require.NotNil(t, marked.GetDeletionTimestamp())
			read, err := storage.Read(serviceCtx, &resourcepb.ReadRequest{Key: key})
			require.NoError(t, err)
			entry := &pending.PendingFolderDeletion{}
			require.NoError(t, json.Unmarshal(read.Value, entry))
			require.Equal(t, obj.GetName()+"-"+string(obj.GetUID()), entry.Name)
			require.Equal(t, obj.GetName(), entry.Spec.FolderName)
			require.Equal(t, string(obj.GetUID()), entry.Spec.FolderUID)
			require.Nil(t, entry.Spec.DeletionTimestamp)
			stamp := marked.GetDeletionTimestamp().UTC().Format(time.RFC3339Nano)
			entry.Spec.DeletionTimestamp = &stamp
			value, err := json.Marshal(entry)
			require.NoError(t, err)
			updated, err := storage.Update(serviceCtx, &resourcepb.UpdateRequest{Key: key, ResourceVersion: read.ResourceVersion, Value: value})
			require.NoError(t, err)
			require.NoError(t, client.Delete(ctx, obj.GetName(), metav1.DeleteOptions{}), "retry must reuse recorded intent")
			again, err := storage.Read(serviceCtx, &resourcepb.ReadRequest{Key: key})
			require.NoError(t, err)
			require.Equal(t, updated.ResourceVersion, again.ResourceVersion)
			require.NoError(t, json.Unmarshal(again.Value, entry))
			require.Equal(t, &stamp, entry.Spec.DeletionTimestamp)
			_, err = dyn.Resource(pending.PendingFolderDeletionResourceInfo.GroupVersionResource()).Namespace(ns).Get(ctx, entry.Name, metav1.GetOptions{})
			require.True(t, apierrors.IsForbidden(err), "even an admin user cannot access internal pending entries: %v", err)
		})
	}
}

// faultyDeleter fails the delete of the child named by fail, to inject a failure into a running cascade.
type faultyDeleter struct {
	cascadedelete.ChildDeleter
	fail atomic.Pointer[string]
}

func (d *faultyDeleter) Delete(ctx context.Context, namespace, parentUID string, child cascadedelete.Child) (cascadedelete.DeleteOutcome, error) {
	if name := d.fail.Load(); name != nil && *name == child.Name {
		return cascadedelete.DeleteOutcomeDeleted, errors.New("injected failure")
	}
	return d.ChildDeleter.Delete(ctx, namespace, parentUID, child)
}

// recordingWriter keeps the cascade states written for each folder, in order and without repeats.
type recordingWriter struct {
	cascadedelete.FolderWriter
	mu     sync.Mutex
	states map[string][]folders.FolderCascadeDeleteStatusState
	// beforeRelease runs just before the cascade finalizer is removed. Polling for "child gone" and
	// "folder gone" can sample both after the fact and miss a reversed order, so a test that cares
	// about the ordering observes it here instead.
	beforeRelease func(name string)
}

func (w *recordingWriter) RemoveFinalizer(ctx context.Context, namespace, name string, finalizers []string) error {
	if w.beforeRelease != nil {
		w.beforeRelease(name)
	}
	return w.FolderWriter.RemoveFinalizer(ctx, namespace, name, finalizers)
}

func (w *recordingWriter) UpdateCascadeStatus(ctx context.Context, namespace, name string, status folders.FolderCascadeDeleteStatus) error {
	err := w.FolderWriter.UpdateCascadeStatus(ctx, namespace, name, status)
	if err == nil {
		w.mu.Lock()
		defer w.mu.Unlock()
		if seen := w.states[name]; len(seen) == 0 || seen[len(seen)-1] != status.State {
			w.states[name] = append(seen, status.State)
		}
	}
	return err
}

func (w *recordingWriter) statesOf(name string) []folders.FolderCascadeDeleteStatusState {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.states[name])
}

// feedEvents delivers folder changes to h the way a watch would: an add for each new folder, an update
// when its resourceVersion changes, and a delete when it is gone. The monolith serves no folder watch
// over HTTP, so the folders are listed on a short interval and diffed instead.
func feedEvents(ctx context.Context, client dynamic.ResourceInterface, h cache.ResourceEventHandler, synced chan<- struct{}) {
	last := map[string]*unstructured.Unstructured{}
	initial := true
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		list, err := client.List(ctx, metav1.ListOptions{})
		if err == nil {
			current := map[string]*unstructured.Unstructured{}
			for i := range list.Items {
				obj := &list.Items[i]
				current[obj.GetName()] = obj
				switch prev, ok := last[obj.GetName()]; {
				case !ok:
					h.OnAdd(obj, initial)
				case prev.GetResourceVersion() != obj.GetResourceVersion():
					h.OnUpdate(prev, obj)
				}
			}
			for name, prev := range last {
				if _, ok := current[name]; !ok {
					h.OnDelete(prev)
				}
			}
			last = current
			if initial {
				close(synced)
			}
			initial = false
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Unlike TestFolderCascadeReconcile, which calls Reconcile by hand, this runs the real controller
// fed by folder events through its workqueue, against the real folder and dashboard apiservers.
func TestIntegrationFolderCascadeControllerEndToEnd(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	// The controller runs as an access policy authenticated with its own token, as the operator does,
	// so it only has the permissions that token carries rather than the admin's.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
			Key: &key.PublicKey, KeyID: "cascade-test-key", Algorithm: string(jose.ES256), Use: "sig",
		}}})
	}))
	t.Cleanup(jwks.Close)

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		AppModeProduction:    true,
		DisableAnonymous:     true,
		APIServerStorageType: "unified",
		EnableFeatureToggles: []string{featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
		ExtJWTJWKSURL:        jwks.URL,
		UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{
			"librarypanels.dashboard.grafana.app": {DualWriterMode: grafanarest.Mode1},
		},
	})
	dyn, err := dynamic.NewForConfig(helper.NewAdminRestConfig())
	require.NoError(t, err)
	orgID := helper.Org1.Admin.Identity.GetOrgID()
	ns := helper.Namespacer(orgID)

	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key},
		(&jose.SignerOptions{}).WithType(jose.ContentType(authnlib.TokenTypeAccess)).WithHeader("kid", "cascade-test-key"))
	require.NoError(t, err)
	token, err := jwt.Signed(signer).Claims(authnlib.Claims[authnlib.AccessTokenClaims]{
		Claims: jwt.Claims{
			Subject: "access-policy:folder-controller", Audience: jwt.Audience{"grafana"},
			IssuedAt: jwt.NewNumericDate(time.Now()), Expiry: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
		Rest: authnlib.AccessTokenClaims{
			Namespace: ns,
			Permissions: []string{
				"folder.grafana.app/folders:*", "dashboard.grafana.app/dashboards:*",
			},
		},
	}).Serialize()
	require.NoError(t, err)
	svcCfg := helper.NewAdminRestConfig()
	svcCfg.Username, svcCfg.Password = "", ""
	svcCfg.Wrap(func(next http.RoundTripper) http.RoundTripper {
		return accessTokenTransport{next: next, token: token}
	})
	svc, err := dynamic.NewForConfig(svcCfg)
	require.NoError(t, err)
	folderGVR := folders.FolderResourceInfo.GroupVersionResource()

	// Alert rules live in SQL rather than unified storage, so the cascade reaches them through a
	// RuleStore. With no LegacyDatabaseProvider it falls back to this env's database and bare table
	// names, which is what the operator does per stack.
	// BaseInterval only matters because this fixture inserts rules; the cascade's list and delete
	// path never validates, which is why the operator leaves it unset.
	const baseInterval = 10 * time.Second
	ruleStore := &rules.RuleStore{
		Cfg: setting.UnifiedAlertingSettings{
			BaseInterval:         baseInterval,
			DeletedRuleRetention: setting.DefaultDeletedRuleRetention,
		},
		FeatureToggles: featuremgmt.WithFeatures(),
		Logger:         log.New("cascade-test.rulestore"),
		SQLStore:       helper.GetEnv().SQLStore,
	}
	ruleCtx := identity.WithServiceIdentityContext(context.WithoutCancel(t.Context()), orgID)

	insertRule := func(t *testing.T, folderUID, title string) {
		t.Helper()
		rule := ngmodels.RuleGen.With(
			ngmodels.RuleMuts.WithOrgID(orgID),
			ngmodels.RuleMuts.WithNamespaceUID(folderUID),
			ngmodels.RuleMuts.WithTitle(title),
			ngmodels.RuleMuts.WithIntervalMatching(baseInterval),
		).Generate()
		usr := ngmodels.UserUID("cascade-test")
		_, err := ruleStore.InsertAlertRules(ruleCtx, &usr, []ngmodels.InsertRule{{AlertRule: rule}})
		require.NoError(t, err)
	}
	rulesIn := func(t *testing.T, folderUID string) []string {
		t.Helper()
		uids, err := ruleStore.ListAlertRuleUIDsInFolder(ruleCtx, orgID, folderUID)
		require.NoError(t, err)
		return uids
	}

	newEnv := func(t *testing.T) *cascadeEnv {
		return &cascadeEnv{
			t:       t,
			ctx:     identity.WithServiceIdentityContext(context.WithoutCancel(t.Context()), orgID),
			folders: dyn.Resource(folderGVR).Namespace(ns),
			dashes:  dyn.Resource(dashv1.DashboardResourceInfo.GroupVersionResource()).Namespace(ns),
			lister:  cascadedelete.NewSearchChildLister(helper.GetEnv().ResourceClient),
			ns:      ns,
		}
	}

	// startController runs a controller fed by folder events until the test ends, and returns the writer
	// that records the statuses it writes.
	startController := func(t *testing.T, deleter cascadedelete.ChildDeleter) *recordingWriter {
		t.Helper()
		clients := cascadedelete.NewDynamicClients(svc)
		if deleter == nil {
			deleter = clients
		}
		writer := &recordingWriter{FolderWriter: clients, states: map[string][]folders.FolderCascadeDeleteStatusState{}}
		children := cascadedelete.NewSearchChildLister(helper.GetEnv().ResourceClient)
		r := &cascadedelete.Reconciler{
			Handlers: []cascadedelete.KindHandler{
				{Kind: cascadedelete.ChildFolder, Lister: children, Deleter: deleter},
				{Kind: cascadedelete.ChildDashboard, Lister: children, Deleter: deleter},
				cascadedelete.NewAlertRuleHandler(ruleStore, cleaner.NewUncheckedContentsCleaner(ruleStore)),
			},
			Folders:   writer,
			BatchSize: 2,
		}
		ctrl := cascadedelete.NewController(clients, r, nil, cascadedelete.WithPanelGuard(svc, 10*time.Second))

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			ctrl.Run(ctx, 2)
		}()
		feedDone := make(chan struct{})
		synced := make(chan struct{})
		go func() {
			defer close(feedDone)
			feedEvents(ctx, svc.Resource(folderGVR).Namespace(ns), ctrl.Handler(), synced)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
			<-feedDone
		})
		// A folder already terminating when the initial list is read is only recorded, so the test
		// must not delete one before then.
		select {
		case <-synced:
		case <-time.After(30 * time.Second):
			t.Fatal("the initial folder list was not delivered")
		}
		return writer
	}

	// deleteForced asks for the delete without waiting for it, as the controller may finish at once.
	deleteForced := func(e *cascadeEnv, name string) {
		zero := int64(0)
		require.NoError(e.t, e.folders.Delete(e.ctx, name, metav1.DeleteOptions{GracePeriodSeconds: &zero}))
	}

	t.Run("a nested tree cascades bottom-up with no orphans", func(t *testing.T) {
		e := newEnv(t)
		e.createFolder("e2e-a", "")
		e.createFolder("e2e-b", "e2e-a")
		e.createFolder("e2e-c", "e2e-b")
		e.createFolder("e2e-keep", "")
		e.createDashboards("e2e-a", "e2e-a1", "e2e-a2", "e2e-a3")
		e.createDashboards("e2e-b", "e2e-b1")
		e.createDashboards("e2e-c", "e2e-c1", "e2e-c2")
		e.createDashboards("e2e-keep", "e2e-keep1")
		e.waitIndexed("e2e-a", 4)
		e.waitIndexed("e2e-b", 2)
		e.waitIndexed("e2e-c", 2)

		startController(t, nil)
		deleteForced(e, "e2e-a")

		// A folder must never be released while something below it is still there.
		poll(t, func() bool {
			a, b, c := e.getFolder("e2e-a"), e.getFolder("e2e-b"), e.getFolder("e2e-c")
			if b != nil || c != nil || e.dashboardExists("e2e-c1") || e.dashboardExists("e2e-c2") {
				require.NotNil(t, a, "a released before its subtree was gone")
			}
			if c != nil || e.dashboardExists("e2e-c1") || e.dashboardExists("e2e-c2") {
				require.NotNil(t, b, "b released before its subtree was gone")
			}
			return a == nil
		})

		for _, name := range []string{"e2e-b", "e2e-c"} {
			require.Nil(t, e.getFolder(name), "folder %s should be gone", name)
		}
		for _, d := range []string{"e2e-a1", "e2e-a2", "e2e-a3", "e2e-b1", "e2e-c1", "e2e-c2"} {
			require.False(t, e.dashboardExists(d), "dashboard %s should be gone", d)
		}
		require.NotNil(t, e.getFolder("e2e-keep"))
		require.True(t, e.dashboardExists("e2e-keep1"))
	})

	t.Run("mode 1 panel-only folder waits for authoritative cleanup", func(t *testing.T) {
		e := newEnv(t)
		const target, control = "e2e-panel-only", "e2e-panel-control"
		e.createFolder(target, "")
		e.createFolder(control, "")
		panels := dyn.Resource(dashv0.LibraryPanelResourceInfo.GroupVersionResource()).Namespace(ns)
		create := func(folder string) string {
			t.Helper()
			obj, err := panels.Create(t.Context(), &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": dashv0.LibraryPanelResourceInfo.GroupVersion().String(), "kind": "LibraryPanel",
				"metadata": map[string]any{"name": folder + "-panel", "annotations": map[string]any{utils.AnnoKeyFolder: folder}},
				"spec":     map[string]any{"title": folder, "type": "text"},
			}}, metav1.CreateOptions{})
			require.NoError(t, err)
			return obj.GetName()
		}
		targetUID, controlUID := create(target), create(control)
		client := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Admin, GVR: folderGVR})
		referencing := createDashboardWithLibraryPanel(t, helper, client, "External reference", targetUID, target, control)
		connections := func() int {
			rsp := apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.Admin, Method: http.MethodGet, Path: "/api/library-elements/" + targetUID + "/connections"}, &struct{ Result []json.RawMessage }{})
			require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
			return len(rsp.Result.Result)
		}
		poll(t, func() bool { return connections() == 1 })
		checkMirror := func(uid string) error {
			_, err := helper.GetEnv().ResourceClient.Read(e.ctx, &resourcepb.ReadRequest{Key: &resourcepb.ResourceKey{Namespace: ns, Group: dashv0.APIGroup, Resource: "librarypanels", Name: uid}})
			return err
		}
		poll(t, func() bool { return checkMirror(targetUID) == nil && checkMirror(controlUID) == nil })
		startController(t, nil)
		deleteForced(e, target)
		waitForPanelGuard(t, e, target)
		_, err := e.folders.Get(t.Context(), target, metav1.GetOptions{}, "librarypanelcount")
		require.True(t, apierrors.IsForbidden(err), "the controller's unfiltered count must not be exposed to a user: %v", err)
		// Use the tenant API, not the standalone dashboard API (unified-only).
		err = panels.Delete(t.Context(), targetUID, metav1.DeleteOptions{})
		require.True(t, apierrors.IsForbidden(err), "the dashboard outside the folder still references the panel: %v", err)
		require.Contains(t, e.getFolder(target).Finalizers, folders.CascadeDeleteFinalizer)
		require.NoError(t, e.dashes.Delete(t.Context(), referencing, metav1.DeleteOptions{}))
		poll(t, func() bool { return connections() == 0 })
		require.NoError(t, panels.Delete(t.Context(), targetUID, metav1.DeleteOptions{}))
		_, err = panels.Get(t.Context(), targetUID, metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "mode 1 reads legacy: %v", err)
		poll(t, func() bool {
			return e.getFolder(target) == nil && status.Code(checkMirror(targetUID)) == codes.NotFound
		})
		_, err = panels.Get(t.Context(), controlUID, metav1.GetOptions{})
		require.NoError(t, err)
		require.NoError(t, checkMirror(controlUID))

		t.Run("migration changes the owner while the folder is terminating", func(t *testing.T) {
			const migrating = "e2e-panel-migration"
			e.createFolder(migrating, "")
			uid := create(migrating)
			env := helper.GetEnv()
			key := &resourcepb.ResourceKey{Namespace: ns, Group: dashv0.GROUP, Resource: dashv0.LIBRARY_PANEL_RESOURCE, Name: uid}
			poll(t, func() bool { return checkMirror(uid) == nil })
			obj, err := env.ResourceClient.Read(e.ctx, &resourcepb.ReadRequest{Key: key})
			require.NoError(t, err)
			// Simulate a missing mirror without deleting the authoritative SQL panel.
			_, err = env.ResourceClient.Delete(e.ctx, &resourcepb.DeleteRequest{Key: key, ResourceVersion: obj.ResourceVersion})
			require.NoError(t, err)
			deleteForced(e, migrating)
			waitForPanelGuard(t, e, migrating)
			db := env.SQLStore
			require.NoError(t, migrations.EnsureMigrationLogTable(e.ctx, db, env.Cfg))
			const marker = "cascade-controller-test"
			const table = "unifiedstorage_migration_log"
			require.NoError(t, db.WithDbSession(e.ctx, func(s *sqlstore.DBSession) error {
				_, err := s.Exec("INSERT INTO "+table+" (migration_id, "+db.Quote("sql")+", success, "+db.Quote("error")+", "+db.Quote("timestamp")+") VALUES (?, ?, ?, ?, ?)", "librarypanels migration", marker, true, "", time.Now())
				return err
			}))
			t.Cleanup(func() {
				require.NoError(t, db.WithDbSession(e.ctx, func(s *sqlstore.DBSession) error {
					_, err := s.Exec("DELETE FROM "+table+" WHERE migration_id = ? AND "+db.Quote("sql")+" = ?", "librarypanels migration", marker)
					return err
				}))
			})
			poll(t, func() bool { return e.getFolder(migrating) == nil })
			require.NoError(t, db.WithDbSession(e.ctx, func(s *sqlstore.DBSession) error {
				n, err := s.Table("library_element").Where("org_id = ? AND folder_uid = ? AND uid = ?", orgID, migrating, uid).Count()
				require.EqualValues(t, 1, n, "the migrated guard must ignore, not delete, stale SQL rows")
				return err
			}))
			require.NoError(t, checkMirror(controlUID))
		})
	})

	t.Run("alert rules are deleted before the folder is released", func(t *testing.T) {
		e := newEnv(t)
		e.createFolder("e2e-rules", "")
		e.createFolder("e2e-rules-keep", "")
		insertRule(t, "e2e-rules", "e2e-doomed")
		insertRule(t, "e2e-rules-keep", "e2e-survivor")
		require.Len(t, rulesIn(t, "e2e-rules"), 1)

		writer := startController(t, nil)
		// Read the rules at the moment the finalizer is removed. require would be unsafe from the
		// controller's goroutine, so the observation is captured and asserted below.
		var (
			releaseMu      sync.Mutex
			released       bool
			rulesAtRelease []string
			releaseErr     error
		)
		writer.beforeRelease = func(name string) {
			if name != "e2e-rules" {
				return
			}
			releaseMu.Lock()
			defer releaseMu.Unlock()
			released = true
			rulesAtRelease, releaseErr = ruleStore.ListAlertRuleUIDsInFolder(ruleCtx, orgID, name)
		}
		deleteForced(e, "e2e-rules")
		poll(t, func() bool { return e.getFolder("e2e-rules") == nil })

		releaseMu.Lock()
		require.True(t, released, "the cascade finalizer was never removed")
		require.NoError(t, releaseErr)
		require.Empty(t, rulesAtRelease, "released before its alert rules were gone")
		releaseMu.Unlock()

		require.Empty(t, rulesIn(t, "e2e-rules"))
		require.Len(t, rulesIn(t, "e2e-rules-keep"), 1, "a rule in another folder must survive")
		require.NotNil(t, e.getFolder("e2e-rules-keep"))
	})

	t.Run("progress is reported through status and ends Completed", func(t *testing.T) {
		e := newEnv(t)
		e.createFolder("e2e-progress", "")
		e.createDashboards("e2e-progress", "e2e-progress1", "e2e-progress2", "e2e-progress3", "e2e-progress4", "e2e-progress5")
		e.waitIndexed("e2e-progress", 5)

		writer := startController(t, nil)
		deleteForced(e, "e2e-progress")
		poll(t, func() bool { return e.getFolder("e2e-progress") == nil })

		// Completed is written just before the finalizer is removed, after which the folder is gone, so
		// the writes are recorded rather than read back.
		require.Equal(t, []folders.FolderCascadeDeleteStatusState{
			folders.FolderCascadeDeleteStatusStateInProgress,
			folders.FolderCascadeDeleteStatusStateCompleted,
		}, writer.statesOf("e2e-progress"))
	})

	t.Run("a failed delete is reported through status and recovers once it stops failing", func(t *testing.T) {
		e := newEnv(t)
		e.createFolder("e2e-fail", "")
		e.createDashboards("e2e-fail", "e2e-fail-ok1", "e2e-fail-bad", "e2e-fail-ok2")
		e.waitIndexed("e2e-fail", 3)

		deleter := &faultyDeleter{ChildDeleter: cascadedelete.NewDynamicClients(svc)}
		bad := "e2e-fail-bad"
		deleter.fail.Store(&bad)
		startController(t, deleter)
		deleteForced(e, "e2e-fail")

		// The folder stays, its status says what failed, and the children that could be deleted are gone.
		require.Eventually(t, func() bool {
			f := e.getFolder("e2e-fail")
			if f == nil || f.Status.CascadeDelete == nil {
				return false
			}
			st := f.Status.CascadeDelete
			return st.State == folders.FolderCascadeDeleteStatusStateFailed &&
				len(st.Errors) == 1 && strings.Contains(st.Errors[0], bad) && strings.Contains(st.Errors[0], "injected failure") &&
				st.Remaining != nil && *st.Remaining == 1
		}, 30*time.Second, 50*time.Millisecond, "the failure was not reported in status.cascadeDelete")
		require.False(t, e.dashboardExists("e2e-fail-ok1"))
		require.False(t, e.dashboardExists("e2e-fail-ok2"))
		require.True(t, e.dashboardExists(bad))

		// The controller retries with backoff on its own; no new event is needed to finish.
		deleter.fail.Store(nil)
		poll(t, func() bool { return e.getFolder("e2e-fail") == nil })
		require.False(t, e.dashboardExists(bad))
	})
	// The controller deletes the contents as its own identity, so the requester's access to them is
	// checked when the delete is requested: alert.rules:delete and dashboards:delete on the folder, and
	// folders:write on its parent.
	userWith := func(t *testing.T, name string, extra ...string) *dynamic.DynamicClient {
		t.Helper()
		actions := append([]string{folder.ActionFoldersRead, folder.ActionFoldersWrite, folder.ActionFoldersDelete,
			dashboards.ActionDashboardsRead}, extra...)
		u := helper.CreateUser(name, apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{{
			Actions: actions, Resource: "folders", ResourceAttribute: "uid", ResourceID: "e2e-" + name + "-top",
		}})
		c, err := dynamic.NewForConfig(u.NewRestConfig())
		require.NoError(t, err)
		return c
	}

	for _, tc := range []struct {
		name    string
		granted []string
	}{
		{"alert rules", []string{dashboards.ActionDashboardsDelete}},
		{"dashboards", []string{accesscontrol.ActionAlertingRuleDelete}},
	} {
		t.Run("a delete without delete access to "+tc.name+" is rejected and leaves the folder untouched", func(t *testing.T) {
			name := "denied-" + strings.ReplaceAll(tc.name, " ", "")
			e := newEnv(t)
			e.createFolder("e2e-"+name+"-top", "")
			e.createFolder("e2e-"+name+"-a", "e2e-"+name+"-top")
			e.createFolder("e2e-"+name+"-b", "e2e-"+name+"-a")
			e.createDashboards("e2e-"+name+"-b", "e2e-"+name+"-b1")
			e.waitIndexed("e2e-"+name+"-a", 1)
			user := userWith(t, name, tc.granted...)

			startController(t, nil)
			zero := int64(0)
			err := user.Resource(folderGVR).Namespace(ns).Delete(t.Context(), "e2e-"+name+"-a", metav1.DeleteOptions{GracePeriodSeconds: &zero})
			require.True(t, apierrors.IsForbidden(err), "expected 403: %v", err)

			require.Never(t, func() bool {
				a := e.getFolder("e2e-" + name + "-a")
				return a == nil || a.DeletionTimestamp != nil || e.getFolder("e2e-"+name+"-b") == nil || !e.dashboardExists("e2e-"+name+"-b1")
			}, 3*time.Second, 100*time.Millisecond, "a rejected delete must not mark the folder or touch its contents")
		})
	}

	t.Run("an authorized delete completes a nested cascade", func(t *testing.T) {
		e := newEnv(t)
		e.createFolder("e2e-allowed-top", "")
		e.createFolder("e2e-allowed-a", "e2e-allowed-top")
		e.createFolder("e2e-allowed-b", "e2e-allowed-a")
		e.createFolder("e2e-allowed-c", "e2e-allowed-b")
		e.createDashboards("e2e-allowed-a", "e2e-allowed-a1")
		e.createDashboards("e2e-allowed-c", "e2e-allowed-c1")
		e.waitIndexed("e2e-allowed-a", 2)
		e.waitIndexed("e2e-allowed-b", 1)
		e.waitIndexed("e2e-allowed-c", 1)
		user := userWith(t, "allowed", accesscontrol.ActionAlertingRuleDelete, dashboards.ActionDashboardsDelete)

		startController(t, nil)
		zero := int64(0)
		require.NoError(t, user.Resource(folderGVR).Namespace(ns).Delete(t.Context(), "e2e-allowed-a", metav1.DeleteOptions{GracePeriodSeconds: &zero}))

		poll(t, func() bool { return e.getFolder("e2e-allowed-a") == nil })
		for _, name := range []string{"e2e-allowed-b", "e2e-allowed-c"} {
			require.Nil(t, e.getFolder(name), "folder %s should be gone", name)
		}
		for _, d := range []string{"e2e-allowed-a1", "e2e-allowed-c1"} {
			require.False(t, e.dashboardExists(d), "dashboard %s should be gone", d)
		}
		require.NotNil(t, e.getFolder("e2e-allowed-top"), "the parent must be left alone")
	})
}

func waitForPanelGuard(t *testing.T, e *cascadeEnv, name string) {
	t.Helper()
	poll(t, func() bool {
		f := e.getFolder(name)
		require.NotNil(t, f, "folder disappeared while it still owned a panel")
		require.Contains(t, f.Finalizers, folders.CascadeDeleteFinalizer)
		return f.Status.CascadeDelete != nil && slices.Contains(f.Status.CascadeDelete.Errors, "library panels remaining in folder: 1")
	})
}

type accessTokenTransport struct {
	next  http.RoundTripper
	token string
}

func (t accessTokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("X-Access-Token", t.token)
	return t.next.RoundTrip(req)
}
