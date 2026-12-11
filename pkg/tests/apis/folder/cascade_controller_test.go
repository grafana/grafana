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
	claims "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	pending "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/clientauth"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/folder/cascadedelete"
	"github.com/grafana/grafana/pkg/services/folder/cleaner"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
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
		// The in-process controller would finish the delete before the test observes the finalizer.
		DisableControllers: true,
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

// faultyContents fails the alert rule delete while failing is set, then deletes as usual.
type faultyContents struct {
	cascadedelete.FolderContentsDeleter
	failing atomic.Bool
}

func (d *faultyContents) DeleteInFolder(ctx context.Context, namespace, folderUID string, user identity.Requester) error {
	if d.failing.Load() {
		return errors.New("injected rule failure")
	}
	return d.FolderContentsDeleter.DeleteInFolder(ctx, namespace, folderUID, user)
}

// firstUpdateOnly forwards each folder's first update and drops the rest, so a retry after a failure
// has to come from the controller and not from the event its own status write causes.
type firstUpdateOnly struct {
	cache.ResourceEventHandler
	mu   sync.Mutex
	seen map[string]bool
}

func (h *firstUpdateOnly) OnUpdate(old, obj any) {
	key, _ := cache.MetaNamespaceKeyFunc(obj)
	h.mu.Lock()
	first := !h.seen[key]
	h.seen[key] = true
	h.mu.Unlock()
	if first {
		h.ResourceEventHandler.OnUpdate(old, obj)
	}
}

// reportsFailure reports whether f's cascade status is Failed with msg among its errors and remaining children left.
func reportsFailure(f *folders.Folder, msg string, remaining int64) bool {
	if f == nil || f.Status.CascadeDelete == nil {
		return false
	}
	st := f.Status.CascadeDelete
	return st.State == folders.FolderCascadeDeleteStatusStateFailed &&
		strings.Contains(strings.Join(st.Errors, " "), msg) &&
		st.Remaining != nil && *st.Remaining == remaining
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
		UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{"librarypanels.dashboard.grafana.app": {DualWriterMode: grafanarest.Mode5}},
		// The test runs its own controller.
		DisableControllers: true,
	})
	dyn, err := dynamic.NewForConfig(helper.NewAdminRestConfig())
	require.NoError(t, err)
	orgID := helper.Org1.Admin.Identity.GetOrgID()
	ns := helper.Namespacer(orgID)

	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key},
		(&jose.SignerOptions{}).WithType(jose.ContentType(authnlib.TokenTypeAccess)).WithHeader("kid", "cascade-test-key"))
	require.NoError(t, err)
	signAccessToken := func(rest authnlib.AccessTokenClaims) (string, error) {
		return signControllerToken(signer, ns, rest)
	}
	token, err := signAccessToken(authnlib.AccessTokenClaims{})
	require.NoError(t, err)
	svcCfg := helper.NewAdminRestConfig()
	svcCfg.Username, svcCfg.Password = "", ""
	restCfg := rest.CopyConfig(svcCfg)
	svcCfg.Wrap(func(next http.RoundTripper) http.RoundTripper {
		return accessTokenTransport{next: next, token: token}
	})
	svc, err := dynamic.NewForConfig(svcCfg)
	require.NoError(t, err)
	// obo is the controller's client when it deletes as the requester: it exchanges for tokens as the
	// operator's transport does, from a signer that grants the delegated permissions the README lists.
	restCfg.Wrap(clientauth.NewOnBehalfOfTransportWrapper(oboSigner{sign: signAccessToken}, "grafana", clientauth.WildcardNamespace))
	obo, err := dynamic.NewForConfig(restCfg)
	require.NoError(t, err)
	folderGVR := folders.FolderResourceInfo.GroupVersionResource()

	rf := newRuleFixture(identity.WithServiceIdentityContext(context.WithoutCancel(t.Context()), orgID), helper.GetEnv().SQLStore, orgID)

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

	// ruleContents replaces what deletes alert rules, to inject a failure; nil uses the real cleaner.
	var ruleContents cascadedelete.FolderContentsDeleter
	// firstUpdates delivers only a folder's first update to the controller, so its retries are its own.
	var firstUpdates bool
	// actAsRequester runs the controller with delete_as_requester, through the obo client.
	var actAsRequester bool

	// startController runs a controller fed by folder events until the test ends, and returns the writer
	// that records the statuses it writes.
	startController := func(t *testing.T, deleter cascadedelete.ChildDeleter) *recordingWriter {
		t.Helper()
		contents := ruleContents
		if contents == nil {
			contents = cleaner.NewUncheckedContentsCleaner(rf.store)
		}
		client, opts := svc, []cascadedelete.ControllerOption(nil)
		if actAsRequester {
			client, opts = obo, []cascadedelete.ControllerOption{cascadedelete.WithActAsRequester(onBehalfOf)}
		}
		clients := cascadedelete.NewDynamicClients(client)
		if deleter == nil {
			deleter = clients
		}
		writer := &recordingWriter{FolderWriter: clients, states: map[string][]folders.FolderCascadeDeleteStatusState{}}
		children := cascadedelete.NewSearchChildLister(helper.GetEnv().ResourceClient)
		r := &cascadedelete.Reconciler{
			Handlers: []cascadedelete.KindHandler{
				{Kind: cascadedelete.ChildFolder, Lister: children, Deleter: deleter},
				{Kind: cascadedelete.ChildDashboard, Lister: children, Deleter: deleter},
				cascadedelete.NewAlertRuleHandler(rf.store, contents),
				cascadedelete.NewLibraryPanelHandler(legacysql.NewDatabaseProvider(helper.GetEnv().SQLStore), helper.GetEnv().Cfg, helper.GetEnv().ResourceClient, clients, 0, 0),
			},
			Folders:   writer,
			BatchSize: 2,
		}
		ctrl := cascadedelete.NewController(clients, r, nil, opts...)
		events := ctrl.Handler()
		if firstUpdates {
			events = &firstUpdateOnly{ResourceEventHandler: events, seen: map[string]bool{}}
		}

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
			feedEvents(ctx, svc.Resource(folderGVR).Namespace(ns), events, synced)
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

	t.Run("with delete_as_requester the contents are deleted as the user who deleted the folder", func(t *testing.T) {
		actAsRequester = true
		t.Cleanup(func() { actAsRequester = false })
		e := newEnv(t)
		e.createFolder("e2e-attr", "")
		e.createFolder("e2e-attr-sub", "e2e-attr")
		e.createDashboards("e2e-attr", "e2e-attr-dash")
		e.createDashboards("e2e-attr-sub", "e2e-attr-sub-dash")
		e.waitIndexed("e2e-attr", 2)
		e.waitIndexed("e2e-attr-sub", 1)

		startController(t, nil)
		editor := helper.Org1.Editor
		user, err := dynamic.NewForConfig(editor.NewRestConfig())
		require.NoError(t, err)
		zero := int64(0)
		require.NoError(t, user.Resource(folderGVR).Namespace(ns).Delete(t.Context(), "e2e-attr", metav1.DeleteOptions{GracePeriodSeconds: &zero}))
		poll(t, func() bool { return e.getFolder("e2e-attr") == nil })

		deletedBy := e.dashboardsDeletedBy()
		require.Equal(t, editor.Identity.GetUID(), deletedBy["e2e-attr-dash"], "a dashboard in the folder")
		require.Equal(t, editor.Identity.GetUID(), deletedBy["e2e-attr-sub-dash"], "a dashboard in a subfolder, deleted through the subfolder's own cascade")
	})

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

	t.Run("migrated library panels follow the folder unless referenced elsewhere", func(t *testing.T) {
		e := newEnv(t)
		panels := dyn.Resource(dashv0.LibraryPanelResourceInfo.GroupVersionResource()).Namespace(ns)
		create := func(folder string) string {
			t.Helper()
			e.createFolder(folder, "")
			obj, err := panels.Create(t.Context(), &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": dashv0.LibraryPanelResourceInfo.GroupVersion().String(), "kind": "LibraryPanel",
				"metadata": map[string]any{"name": folder + "-panel", "annotations": map[string]any{utils.AnnoKeyFolder: folder}},
				"spec":     map[string]any{"title": folder, "type": "text"},
			}}, metav1.CreateOptions{})
			require.NoError(t, err)
			return obj.GetName()
		}
		const plain, blocked, control = "e2e-panel-only", "e2e-panel-blocked", "e2e-panel-control"
		a, b, keep := create(plain), create(blocked), create(control)
		rf.insert(t, blocked, "e2e-rule-with-referenced-panel")
		require.Len(t, rf.in(t, blocked), 1)
		client := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Admin, GVR: folderGVR})
		ref := createDashboardWithLibraryPanel(t, helper, client, "External reference", b, blocked, control)
		e.waitIndexed(plain, 1)
		e.waitIndexed(blocked, 1)
		e.waitIndexed(control, 2)
		assertGone := func(folder, uid string) {
			t.Helper()
			poll(t, func() bool { return e.getFolder(folder) == nil })
			_, err := panels.Get(t.Context(), uid, metav1.GetOptions{})
			require.True(t, apierrors.IsNotFound(err), "expected panel %s gone: %v", uid, err)
		}
		startController(t, nil)
		deleteForced(e, plain)
		assertGone(plain, a)
		deleteForced(e, blocked)
		poll(t, func() bool {
			f := e.getFolder(blocked)
			require.NotNil(t, f)
			st := f.Status.CascadeDelete
			return slices.Contains(f.Finalizers, folders.CascadeDeleteFinalizer) && st != nil && st.State == folders.FolderCascadeDeleteStatusStateFailed && strings.Contains(strings.Join(st.Errors, " "), "the library element has connections")
		})
		require.Empty(t, rf.in(t, blocked), "a panel reference should not block rule cleanup")
		_, err := panels.Get(t.Context(), b, metav1.GetOptions{})
		require.NoError(t, err)
		require.NoError(t, e.dashes.Delete(t.Context(), ref, metav1.DeleteOptions{}))
		assertGone(blocked, b)
		_, err = panels.Get(t.Context(), keep, metav1.GetOptions{})
		require.NoError(t, err)
	})

	t.Run("alert rules are deleted before the folder is released", func(t *testing.T) {
		e := newEnv(t)
		e.createFolder("e2e-rules", "")
		e.createFolder("e2e-rules-keep", "")
		rf.insert(t, "e2e-rules", "e2e-doomed")
		rf.insert(t, "e2e-rules-keep", "e2e-survivor")
		require.Len(t, rf.in(t, "e2e-rules"), 1)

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
			rulesAtRelease, releaseErr = rf.store.ListAlertRuleUIDsInFolder(rf.ctx, orgID, name)
		}
		deleteForced(e, "e2e-rules")
		poll(t, func() bool { return e.getFolder("e2e-rules") == nil })

		releaseMu.Lock()
		require.True(t, released, "the cascade finalizer was never removed")
		require.NoError(t, releaseErr)
		require.Empty(t, rulesAtRelease, "released before its alert rules were gone")
		releaseMu.Unlock()

		require.Empty(t, rf.in(t, "e2e-rules"))
		require.Len(t, rf.in(t, "e2e-rules-keep"), 1, "a rule in another folder must survive")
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

	t.Run("a failed alert rule delete is reported through status and recovers once it stops failing", func(t *testing.T) {
		e := newEnv(t)
		e.createFolder("e2e-rule-fail", "")
		rf.insert(t, "e2e-rule-fail", "e2e-rule-fail-rule")
		require.Len(t, rf.in(t, "e2e-rule-fail"), 1)

		faulty := &faultyContents{FolderContentsDeleter: cleaner.NewUncheckedContentsCleaner(rf.store)}
		faulty.failing.Store(true)
		ruleContents = faulty
		firstUpdates = true
		t.Cleanup(func() { ruleContents, firstUpdates = nil, false })
		startController(t, nil)
		deleteForced(e, "e2e-rule-fail")

		poll(t, func() bool {
			return reportsFailure(e.getFolder("e2e-rule-fail"), "injected rule failure", 1)
		})
		require.Len(t, rf.in(t, "e2e-rule-fail"), 1, "the rule must stay while the delete fails")

		// The status writes above are not delivered as events, so finishing takes the controller's own retry.
		faulty.failing.Store(false)
		poll(t, func() bool { return e.getFolder("e2e-rule-fail") == nil })
		require.Empty(t, rf.in(t, "e2e-rule-fail"))
	})

	userOn := func(t *testing.T, name, folderUID string, actions ...string) *dynamic.DynamicClient {
		t.Helper()
		u := helper.CreateUser(name, apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{{
			Actions: actions, Resource: "folders", ResourceAttribute: "uid", ResourceID: folderUID,
		}})
		c, err := dynamic.NewForConfig(u.NewRestConfig())
		require.NoError(t, err)
		return c
	}
	// The controller deletes the contents as its own identity, so the requester's access to them is
	// checked when the delete is requested. fullGrant is everything that check needs: alert.rules:delete,
	// dashboards:delete and variables:delete on the folder, and folders:write on the folder. Each denial
	// case removes exactly one action.
	fullGrant := []string{folder.ActionFoldersRead, folder.ActionFoldersWrite, folder.ActionFoldersDelete, dashboards.ActionDashboardsRead,
		dashboards.ActionDashboardsDelete, accesscontrol.ActionAlertingRuleDelete, accesscontrol.ActionVariablesDelete}

	for _, tc := range []struct {
		name    string
		uid     string
		without string
	}{
		{"delete access to alert rules", "rules", accesscontrol.ActionAlertingRuleDelete},
		{"delete access to dashboards", "dash", dashboards.ActionDashboardsDelete},
		{"delete access to variables", "vars", accesscontrol.ActionVariablesDelete},
		{"delete access to the folder itself", "self", folder.ActionFoldersDelete},
		{"write access to the folder", "write", folder.ActionFoldersWrite},
	} {
		t.Run("a delete without "+tc.name+" is rejected and leaves the folder untouched", func(t *testing.T) {
			name := "denied-" + tc.uid
			e := newEnv(t)
			e.createFolder("e2e-"+name+"-top", "")
			e.createFolder("e2e-"+name+"-a", "e2e-"+name+"-top")
			user := userOn(t, name, "e2e-"+name+"-top", slices.DeleteFunc(slices.Clone(fullGrant), func(a string) bool { return a == tc.without })...)

			before := e.getFolder("e2e-" + name + "-a")
			require.NotNil(t, before)
			zero := int64(0)
			err := user.Resource(folderGVR).Namespace(ns).Delete(t.Context(), "e2e-"+name+"-a", metav1.DeleteOptions{GracePeriodSeconds: &zero})
			require.True(t, apierrors.IsForbidden(err), "expected 403: %v", err)

			// The controller only acts on a folder the API has marked for deletion, so an unchanged folder
			// means it had nothing to act on and there is no need to run it or wait.
			after := e.getFolder("e2e-" + name + "-a")
			require.NotNil(t, after, "a rejected delete must not remove the folder")
			require.Equal(t, before.UID, after.UID)
			require.Equal(t, before.ResourceVersion, after.ResourceVersion, "a rejected delete must not modify the folder")
			require.Nil(t, after.DeletionTimestamp)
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
		user := userOn(t, "allowed", "e2e-allowed-top", fullGrant...)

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

	t.Run("a delete needs no access to the parent when the grant is scoped to the folder", func(t *testing.T) {
		e := newEnv(t)
		e.createFolder("e2e-scoped-top", "")
		e.createFolder("e2e-scoped-a", "e2e-scoped-top")
		e.createFolder("e2e-scoped-b", "e2e-scoped-a")
		e.createDashboards("e2e-scoped-b", "e2e-scoped-b1")
		e.waitIndexed("e2e-scoped-a", 1)
		e.waitIndexed("e2e-scoped-b", 1)
		// Granted on -a only: nothing on -top, so a check that required folders:write on the parent would fail.
		user := userOn(t, "scoped", "e2e-scoped-a", fullGrant...)

		startController(t, nil)
		zero := int64(0)
		require.NoError(t, user.Resource(folderGVR).Namespace(ns).Delete(t.Context(), "e2e-scoped-a", metav1.DeleteOptions{GracePeriodSeconds: &zero}))

		poll(t, func() bool { return e.getFolder("e2e-scoped-a") == nil })
		require.Nil(t, e.getFolder("e2e-scoped-b"))
		require.False(t, e.dashboardExists("e2e-scoped-b1"))
		require.NotNil(t, e.getFolder("e2e-scoped-top"), "the parent must be left alone")
	})
}

// signControllerToken signs the folder controller's access token. A token on behalf of a requester
// carries only its delegated permissions, so the test shows those are enough on their own.
func signControllerToken(signer jose.Signer, ns string, rest authnlib.AccessTokenClaims) (string, error) {
	rest.Namespace = ns
	if rest.Actor == nil {
		rest.Permissions = []string{
			"folder.grafana.app/folders:*", "dashboard.grafana.app/dashboards:*",
			"dashboard.grafana.app/librarypanels:get", "dashboard.grafana.app/librarypanels:delete",
		}
	}
	return jwt.Signed(signer).Claims(authnlib.Claims[authnlib.AccessTokenClaims]{
		Claims: jwt.Claims{
			Subject: "access-policy:folder-controller", Audience: jwt.Audience{"grafana"},
			IssuedAt: jwt.NewNumericDate(time.Now()), Expiry: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
		Rest: rest,
	}).Serialize()
}

// onBehalfOf marks child deletes to go on behalf of the requester, as the operator does. It skips the
// operator's exchange up front, which config_test.go covers.
func onBehalfOf(_ context.Context, subject *authnlib.TokenExchangeSubject) (func(context.Context) context.Context, error) {
	return func(ctx context.Context) context.Context { return clientauth.WithOnBehalfOf(ctx, subject) }, nil
}

// dashboardsDeletedBy returns who deleted each dashboard in the trash.
func (e *cascadeEnv) dashboardsDeletedBy() map[string]string {
	e.t.Helper()
	trash, err := e.dashes.List(e.ctx, metav1.ListOptions{LabelSelector: utils.LabelKeyGetTrash + "=true"})
	require.NoError(e.t, err)
	deletedBy := map[string]string{}
	for _, item := range trash.Items {
		deletedBy[item.GetName()] = item.GetAnnotations()[utils.AnnoKeyUpdatedBy]
	}
	return deletedBy
}

// oboSigner stands in for the token signer: an exchange that names a subject gets an on-behalf-of
// token, limited to the delegated permissions an operator's access policy grants for delete_as_requester.
type oboSigner struct {
	sign func(authnlib.AccessTokenClaims) (string, error)
}

func (s oboSigner) Exchange(_ context.Context, req authnlib.TokenExchangeRequest) (*authnlib.TokenExchangeResponse, error) {
	var rest authnlib.AccessTokenClaims
	if sub := req.Subject; sub != nil {
		rest.Actor = &authnlib.ActorClaims{Subject: sub.Sub, IDTokenClaims: authnlib.IDTokenClaims{
			Identifier: sub.Identifier, Type: claims.IdentityType(sub.Type), Namespace: sub.Namespace,
		}}
		rest.DelegatedPermissions = []string{
			"folder.grafana.app/folders:get", "folder.grafana.app/folders:update", "folder.grafana.app/folders:delete",
			"dashboard.grafana.app/dashboards:get", "dashboard.grafana.app/dashboards:delete",
			"dashboard.grafana.app/librarypanels:get", "dashboard.grafana.app/librarypanels:delete",
		}
	}
	token, err := s.sign(rest)
	if err != nil {
		return nil, err
	}
	return &authnlib.TokenExchangeResponse{Token: token}, nil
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
