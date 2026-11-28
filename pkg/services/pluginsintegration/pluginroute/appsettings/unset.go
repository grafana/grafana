package appsettings

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/registry/rest"

	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
)

// settingsResource is what the settings resource serves: reads and writes,
// never deletes. Legacy settings could not be deleted, and a delete would
// drop the object, managed secrets included, past every lock admission holds.
type settingsResource interface {
	rest.Storage
	rest.Scoper
	rest.SingularNameProvider
	rest.Getter
	rest.Lister
	rest.CreaterUpdater
}

// servedSettings serves the settings of a plugin whose settings were never
// written as the legacy store does: reads return an empty object, and the
// first write, a PUT or a PATCH, creates it. Unified storage has no object
// until then, and would answer 404.
type servedSettings struct {
	store    grafanarest.Storage
	pluginID string
}

// unifiedExtras is what the unified store serves beyond settingsResource
// that the settings resource keeps.
type unifiedExtras interface {
	rest.Watcher
	rest.ResetFieldsStrategy
	rest.StorageVersionProvider
}

// newServedSettings wraps store, keeping the optional interfaces it serves
// other than deletes: the API server installs verbs and features by what the
// storage implements.
func newServedSettings(store grafanarest.Storage, pluginID string) settingsResource {
	s := &servedSettings{store: store, pluginID: pluginID}
	if inner, ok := store.(unifiedExtras); ok {
		return struct {
			*servedSettings
			rest.Watcher
			rest.ResetFieldsStrategy
			rest.StorageVersionProvider
		}{s, inner, inner, inner}
	}
	return s
}

func (s *servedSettings) New() runtime.Object     { return s.store.New() }
func (s *servedSettings) NewList() runtime.Object { return s.store.NewList() }
func (s *servedSettings) Destroy()                { s.store.Destroy() }
func (s *servedSettings) NamespaceScoped() bool   { return s.store.NamespaceScoped() }
func (s *servedSettings) GetSingularName() string { return s.store.GetSingularName() }
func (s *servedSettings) ConvertToTable(ctx context.Context, obj runtime.Object, opts runtime.Object) (*metav1.Table, error) {
	return s.store.ConvertToTable(ctx, obj, opts)
}
func (s *servedSettings) Create(ctx context.Context, obj runtime.Object, createValidation rest.ValidateObjectFunc, opts *metav1.CreateOptions) (runtime.Object, error) {
	return s.store.Create(ctx, obj, createValidation, opts)
}

func (s *servedSettings) unset(ctx context.Context) (*apppluginV0.Settings, error) {
	nsInfo, err := request.NamespaceInfoFrom(ctx, true)
	if err != nil {
		return nil, err
	}
	return unsetSettings(nsInfo, s.pluginID), nil
}

func (s *servedSettings) Get(ctx context.Context, name string, opts *metav1.GetOptions) (runtime.Object, error) {
	obj, err := s.store.Get(ctx, name, opts)
	if name == apppluginV0.INSTANCE_NAME && apierrors.IsNotFound(err) {
		return s.unset(ctx)
	}
	return obj, err
}

func (s *servedSettings) List(ctx context.Context, opts *internalversion.ListOptions) (runtime.Object, error) {
	list, err := s.store.List(ctx, opts)
	if err != nil {
		return list, err
	}
	settings, ok := list.(*apppluginV0.SettingsList)
	if !ok || len(settings.Items) > 0 || (opts != nil && opts.Continue != "") {
		return list, nil
	}
	obj, err := s.unset(ctx)
	if err != nil {
		return nil, err
	}
	out := singletonList(obj, opts)
	out.ResourceVersion = settings.ResourceVersion
	return out, nil
}

// Update creates the object when it does not exist yet. The update is applied
// to the empty object reads return, so a PATCH works on it as on a stored one,
// and the result goes through creation, with its validation.
func (s *servedSettings) Update(ctx context.Context, name string, objInfo rest.UpdatedObjectInfo, createValidation rest.ValidateObjectFunc, updateValidation rest.ValidateObjectUpdateFunc, forceAllowCreate bool, options *metav1.UpdateOptions) (runtime.Object, bool, error) {
	if name != apppluginV0.INSTANCE_NAME {
		return s.store.Update(ctx, name, objInfo, createValidation, updateValidation, forceAllowCreate, options)
	}
	if _, err := s.store.Get(ctx, name, &metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		return s.store.Update(ctx, name, objInfo, createValidation, updateValidation, forceAllowCreate, options)
	}
	unset, err := s.unset(ctx)
	if err != nil {
		return nil, false, err
	}
	obj, err := objInfo.UpdatedObject(ctx, unset)
	if err != nil {
		return nil, false, err
	}
	m, err := meta.Accessor(obj)
	if err != nil {
		return nil, false, err
	}
	// Storage assigns both on creation, and refuses an object that has a version.
	m.SetUID("")
	m.SetResourceVersion("")
	createOptions := &metav1.CreateOptions{}
	if options != nil {
		createOptions.DryRun = options.DryRun
		createOptions.FieldManager = options.FieldManager
		createOptions.FieldValidation = options.FieldValidation
	}
	created, err := s.store.Create(ctx, obj, createValidation, createOptions)
	return created, err == nil, err
}
