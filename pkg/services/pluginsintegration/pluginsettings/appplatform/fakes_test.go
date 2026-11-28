package appplatform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"google.golang.org/grpc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8srequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/client-go/dynamic"

	"github.com/grafana/grafana-app-sdk/resource"
	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	"github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/bus"
	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/storage/unified/migrations/contract"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// fakeRegistry holds the installed plugins.
type fakeRegistry map[string]*plugins.Plugin

func (r fakeRegistry) Plugin(_ context.Context, id, _ string) (*plugins.Plugin, bool) {
	p, ok := r[id]
	return p, ok
}

func (r fakeRegistry) Plugins(context.Context) []*plugins.Plugin {
	return slices.Collect(maps.Values(r))
}

func app(id string) *plugins.Plugin {
	return &plugins.Plugin{JSONData: plugins.JSONData{ID: id, Type: plugins.TypeApp}}
}

// fakeModes resolves the storage mode of each plugin's settings.
type fakeModes map[string]contract.StorageMode

func (m fakeModes) GetStorageMode(_ context.Context, gr schema.GroupResource) (contract.StorageMode, error) {
	return m[gr.Group], nil
}

func (fakeModes) GetFloorVersion(schema.GroupResource) (string, bool) { return "", false }

// legacyRecorder is the SQL service, counting its writes.
type legacyRecorder struct {
	mu sync.Mutex
	*pluginsettings.FakePluginSettings
	updates  []*pluginsettings.UpdateArgs
	versions []*pluginsettings.UpdatePluginVersionArgs
}

func newLegacy(plugins map[string]*pluginsettings.DTO) *legacyRecorder {
	if plugins == nil {
		plugins = map[string]*pluginsettings.DTO{}
	}
	return &legacyRecorder{FakePluginSettings: &pluginsettings.FakePluginSettings{Plugins: plugins}}
}

func (l *legacyRecorder) GetPluginSettings(ctx context.Context, args *pluginsettings.GetArgs) ([]*pluginsettings.InfoDTO, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.FakePluginSettings.GetPluginSettings(ctx, args)
}

func (l *legacyRecorder) GetPluginSettingByPluginID(ctx context.Context, args *pluginsettings.GetByPluginIDArgs) (*pluginsettings.DTO, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.FakePluginSettings.GetPluginSettingByPluginID(ctx, args)
}

func (l *legacyRecorder) UpdatePluginSetting(ctx context.Context, args *pluginsettings.UpdateArgs) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.updates = append(l.updates, args)
	return l.FakePluginSettings.UpdatePluginSetting(ctx, args)
}

func (l *legacyRecorder) UpdatePluginSettingPluginVersion(ctx context.Context, args *pluginsettings.UpdatePluginVersionArgs) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.versions = append(l.versions, args)
	return l.FakePluginSettings.UpdatePluginSettingPluginVersion(ctx, args)
}

func (l *legacyRecorder) DecryptedValues(ps *pluginsettings.DTO) map[string]string {
	out := map[string]string{}
	for k, v := range ps.SecureJSONData {
		// SQL keeps a cleared value as an empty string.
		if len(v) == 0 {
			out[k] = ""
			continue
		}
		out[k] = "legacy:" + string(v)
	}
	return out
}

func (l *legacyRecorder) updateCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.updates)
}

// unifiedAPI is a settings API over unified storage: secure values get
// inline names, omitted ones are kept, and writes need the current
// resource version.
type unifiedAPI struct {
	mu      sync.Mutex
	objects map[string]*apppluginV0.Settings // by namespace
	values  map[string]string                // secure value name -> plaintext
	next    int
	writes  []apiWrite
	err     error
	lists   []*resourcepb.ResourceKey
	// others are the stored settings of other plugins, by namespace.
	others map[string][]*apppluginV0.Settings
}

type apiWrite struct {
	verb         string
	namespace    string
	fieldManager string
	requester    identity.Requester
	// secure is what the write sent, before storage resolved it.
	secure resource.InlineSecureValues
}

// List answers as unified storage does for the shared collection: objects in
// the shared group, named by plugin ID.
func (a *unifiedAPI) List(_ context.Context, req *resourcepb.ListRequest, _ ...grpc.CallOption) (*resourcepb.ListResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.lists = append(a.lists, req.Options.Key)
	if req.Options.Key.Group != apppluginV0.GROUP || req.Options.Key.Resource != apppluginV0.APP_RESOURCE_NAME {
		return &resourcepb.ListResponse{}, nil
	}
	stored := append([]*apppluginV0.Settings{}, a.others[req.Options.Key.Namespace]...)
	if obj, ok := a.objects[req.Options.Key.Namespace]; ok {
		obj = obj.DeepCopy()
		obj.Name = pluginID
		stored = append(stored, obj)
	}
	resp := &resourcepb.ListResponse{}
	for _, obj := range stored {
		obj = obj.DeepCopy()
		obj.APIVersion = apppluginV0.GROUP + "/" + apppluginV0.VERSION
		obj.Kind = "Settings"
		value, err := json.Marshal(obj)
		if err != nil {
			return nil, err
		}
		resp.Items = append(resp.Items, &resourcepb.ResourceWrapper{Value: value})
	}
	return resp, nil
}

func newUnifiedAPI() *unifiedAPI {
	return &unifiedAPI{objects: map[string]*apppluginV0.Settings{}, values: map[string]string{}}
}

// clients serves every plugin from the same store, enough for one plugin per test.
func (a *unifiedAPI) resource(_ context.Context, _ string, namespace string) (dynamic.ResourceInterface, error) {
	return &unifiedResource{api: a, namespace: namespace}, nil
}

func (a *unifiedAPI) put(namespace string, obj *apppluginV0.Settings) {
	a.mu.Lock()
	defer a.mu.Unlock()
	obj = obj.DeepCopy()
	obj.Namespace = namespace
	obj.Name = apppluginV0.INSTANCE_NAME
	obj.ResourceVersion = "1"
	secure := resource.InlineSecureValues{}
	for k, v := range obj.Secure {
		if !v.Create.IsZero() {
			a.next++
			name := "inline-" + strconv.Itoa(a.next)
			a.values[name] = v.Create.DangerouslyExposeAndConsumeValue()
			v = resource.InlineSecureValue{Name: name}
		}
		secure[k] = v
	}
	obj.Secure = secure
	a.objects[namespace] = obj
}

func (a *unifiedAPI) stored(namespace string) *apppluginV0.Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	if obj, ok := a.objects[namespace]; ok {
		return obj.DeepCopy()
	}
	return nil
}

func (a *unifiedAPI) Decrypt(_ context.Context, group, _ string, names ...string) (map[string]decrypt.DecryptResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if group != apppluginV0.GROUP {
		return nil, fmt.Errorf("unexpected owner group %q", group)
	}
	out := map[string]decrypt.DecryptResult{}
	for _, name := range names {
		if v, ok := a.values[name]; ok {
			exposed := secretv1beta1.NewExposedSecureValue(v)
			out[name] = decrypt.NewDecryptResultValue(&exposed)
		}
	}
	return out, nil
}

type unifiedResource struct {
	dynamic.ResourceInterface
	api       *unifiedAPI
	namespace string
}

var settingsGR = apppluginV0.SettingsResourceInfo.GroupResource()

func (r *unifiedResource) Get(_ context.Context, name string, _ metav1.GetOptions, _ ...string) (*unstructured.Unstructured, error) {
	r.api.mu.Lock()
	defer r.api.mu.Unlock()
	if r.api.err != nil {
		return nil, r.api.err
	}
	obj, ok := r.api.objects[r.namespace]
	if !ok || name != apppluginV0.INSTANCE_NAME {
		return nil, apierrors.NewNotFound(settingsGR, name)
	}
	return mustUnstructured(obj), nil
}

func (r *unifiedResource) Create(ctx context.Context, u *unstructured.Unstructured, opts metav1.CreateOptions, _ ...string) (*unstructured.Unstructured, error) {
	return r.save(ctx, "create", u, opts.FieldManager)
}

func (r *unifiedResource) Update(ctx context.Context, u *unstructured.Unstructured, opts metav1.UpdateOptions, _ ...string) (*unstructured.Unstructured, error) {
	return r.save(ctx, "update", u, opts.FieldManager)
}

func (r *unifiedResource) save(ctx context.Context, verb string, u *unstructured.Unstructured, fieldManager string) (*unstructured.Unstructured, error) {
	obj, err := fromUnstructured(u)
	if err != nil {
		return nil, err
	}
	requester, _ := identity.GetRequester(ctx)
	r.api.mu.Lock()
	defer r.api.mu.Unlock()
	r.api.writes = append(r.api.writes, apiWrite{verb: verb, namespace: r.namespace, fieldManager: fieldManager, requester: requester, secure: maps.Clone(obj.Secure)})
	current, exists := r.api.objects[r.namespace]
	switch {
	case verb == "create" && exists:
		return nil, apierrors.NewAlreadyExists(settingsGR, obj.Name)
	case verb == "update" && !exists:
		return nil, apierrors.NewNotFound(settingsGR, obj.Name)
	case verb == "update" && current.ResourceVersion != obj.ResourceVersion:
		return nil, apierrors.NewConflict(settingsGR, obj.Name, fmt.Errorf("stale resource version"))
	}

	secure := resource.InlineSecureValues{}
	if exists {
		maps.Copy(secure, current.Secure)
	}
	for k, v := range obj.Secure {
		switch {
		case v.Remove:
			if _, ok := secure[k]; !ok {
				return nil, apierrors.NewBadRequest("cannot remove a secure value that does not exist: " + k)
			}
			delete(secure, k)
		case !v.Create.IsZero():
			r.api.next++
			name := "inline-" + strconv.Itoa(r.api.next)
			r.api.values[name] = v.Create.DangerouslyExposeAndConsumeValue()
			secure[k] = resource.InlineSecureValue{Name: name}
		case v.Name != "":
			secure[k] = v
		}
	}
	if len(secure) == 0 {
		secure = nil
	}
	obj.Secure = secure
	version := 1
	if exists {
		version, _ = strconv.Atoi(current.ResourceVersion)
		version++
	}
	obj.ResourceVersion = strconv.Itoa(version)
	r.api.objects[r.namespace] = obj
	return mustUnstructured(obj), nil
}

// mustUnstructured answers as the API server does, which always sets the kind.
func mustUnstructured(obj runtime.Object) *unstructured.Unstructured {
	data, err := json.Marshal(obj)
	if err != nil {
		panic(err)
	}
	u := &unstructured.Unstructured{}
	if err := json.Unmarshal(data, &u.Object); err != nil {
		panic(err)
	}
	u.SetAPIVersion(pluginID + "/" + apppluginV0.VERSION)
	u.SetKind("Settings")
	return u
}

// testTracer is created outside synctest bubbles, which its goroutines would outlive.
var testTracer = tracing.InitializeTracerForTest()

// storageClients serves the settings API from a rest.Storage, as the API
// server does, so a test can put the dual writer behind it.
type storageClients struct {
	store grafanarest.Storage
}

func (c storageClients) resource(_ context.Context, _ string, namespace string) (dynamic.ResourceInterface, error) {
	return &storageResource{store: c.store, namespace: namespace}, nil
}

type storageResource struct {
	dynamic.ResourceInterface
	store     grafanarest.Storage
	namespace string
}

func (r *storageResource) ctx(ctx context.Context) context.Context {
	return k8srequest.WithNamespace(ctx, r.namespace)
}

func (r *storageResource) Get(ctx context.Context, name string, opts metav1.GetOptions, _ ...string) (*unstructured.Unstructured, error) {
	obj, err := r.store.Get(r.ctx(ctx), name, &opts)
	if err != nil {
		return nil, err
	}
	return mustUnstructured(obj), nil
}

func (r *storageResource) Create(ctx context.Context, u *unstructured.Unstructured, opts metav1.CreateOptions, _ ...string) (*unstructured.Unstructured, error) {
	obj, err := fromUnstructured(u)
	if err != nil {
		return nil, err
	}
	created, err := r.store.Create(r.ctx(ctx), obj, nil, &opts)
	if err != nil {
		return nil, err
	}
	return mustUnstructured(created), nil
}

func (r *storageResource) Update(ctx context.Context, u *unstructured.Unstructured, opts metav1.UpdateOptions, _ ...string) (*unstructured.Unstructured, error) {
	obj, err := fromUnstructured(u)
	if err != nil {
		return nil, err
	}
	updated, _, err := r.store.Update(r.ctx(ctx), obj.Name, rest.DefaultUpdatedObjectInfo(obj), nil, nil, false, &opts)
	if err != nil {
		return nil, err
	}
	return mustUnstructured(updated), nil
}

type fakeOrgs []int64

func (o fakeOrgs) Search(context.Context, *org.SearchOrgsQuery) ([]*org.OrgDTO, error) {
	out := make([]*org.OrgDTO, 0, len(o))
	for _, id := range o {
		out = append(out, &org.OrgDTO{ID: id})
	}
	return out, nil
}

type fakeRouter struct {
	ready atomic.Bool
}

func (r *fakeRouter) Ready(context.Context) error {
	if r.ready.Load() {
		return nil
	}
	return errors.New("initial reconcile not complete")
}

type testService struct {
	*Service
	legacy *legacyRecorder
	events *[]*pluginsettings.PluginStateChangedEvent
}

func newTestService(legacy *legacyRecorder, registry pluginRegistry, modes fakeModes, clients clientProvider, decrypter decrypt.DecryptService) testService {
	events := &[]*pluginsettings.PluginStateChangedEvent{}
	b := bus.ProvideBus(testTracer)
	b.AddEventListener(func(_ context.Context, e *pluginsettings.PluginStateChangedEvent) error {
		*events = append(*events, e)
		return nil
	})
	svc := &Service{
		legacy:     legacy,
		enabled:    true,
		plugins:    registry,
		modes:      modes,
		clients:    clients,
		decrypter:  decrypter,
		cache:      localcache.New(0, 0),
		events:     b,
		orgs:       fakeOrgs{1, 2},
		namespacer: request.GetNamespaceMapper(nil),
		log:        log.NewNopLogger(),
	}
	if lister, ok := clients.(storeLister); ok {
		svc.unified = lister
	}
	return testService{Service: svc, legacy: legacy, events: events}
}
