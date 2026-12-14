package appsettings

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/apiserver/pkg/registry/rest"

	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
)

// lifecycleStorage keeps the lifecycle of the settings the same for every
// storage: the settings of an installed plugin exist until they are deleted,
// and only creating them installs the plugin. The settings of an auto-enabled
// plugin always exist, even when none are saved, and are never deleted.
type lifecycleStorage struct {
	grafanarest.Storage
	pluginID    string
	autoEnabled bool
}

var (
	_ grafanarest.Storage = (*lifecycleStorage)(nil)
	_ rest.Watcher        = (*lifecycleStorage)(nil)
)

func (s *lifecycleStorage) Create(ctx context.Context, obj runtime.Object, validate rest.ValidateObjectFunc, opts *metav1.CreateOptions) (runtime.Object, error) {
	if s.autoEnabled {
		return nil, apierrors.NewAlreadyExists(schema.GroupResource{Group: s.pluginID, Resource: apppluginV0.APP_RESOURCE_NAME}, apppluginV0.INSTANCE_NAME)
	}
	return s.Storage.Create(ctx, obj, validate, opts)
}

func (s *lifecycleStorage) Get(ctx context.Context, name string, opts *metav1.GetOptions) (runtime.Object, error) {
	obj, err := s.Storage.Get(ctx, name, opts)
	if s.autoEnabled && apierrors.IsNotFound(err) && name == apppluginV0.INSTANCE_NAME {
		return s.empty(ctx)
	}
	return obj, err
}

func (s *lifecycleStorage) List(ctx context.Context, opts *internalversion.ListOptions) (runtime.Object, error) {
	obj, err := s.Storage.List(ctx, opts)
	if err != nil {
		return nil, err
	}
	list, ok := obj.(*apppluginV0.SettingsList)
	if !s.autoEnabled || !ok || len(list.Items) > 0 {
		return obj, nil
	}
	empty, err := s.empty(ctx)
	if err != nil {
		return nil, err
	}
	if opts != nil {
		if opts.LabelSelector != nil && !opts.LabelSelector.Matches(labels.Set(empty.Labels)) {
			return obj, nil
		}
		if opts.FieldSelector != nil && !opts.FieldSelector.Matches(fields.Set{"metadata.name": empty.Name, "metadata.namespace": empty.Namespace}) {
			return obj, nil
		}
	}
	// An empty result also means the saved settings were filtered out by the
	// selectors, so only synthesize when nothing is saved at all.
	if _, err := s.Storage.Get(ctx, apppluginV0.INSTANCE_NAME, &metav1.GetOptions{}); err == nil {
		return obj, nil
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}
	list.Items = append(list.Items, *empty)
	return list, nil
}

// Update lets a client read-modify-write the synthetic settings of an
// auto-enabled plugin, including patches applied to its default configuration.
func (s *lifecycleStorage) Update(ctx context.Context, name string, objInfo rest.UpdatedObjectInfo, createValidation rest.ValidateObjectFunc, updateValidation rest.ValidateObjectUpdateFunc, forceAllowCreate bool, options *metav1.UpdateOptions) (runtime.Object, bool, error) {
	if s.autoEnabled && name == apppluginV0.INSTANCE_NAME {
		empty, err := s.empty(ctx)
		if err != nil {
			return nil, false, err
		}
		objInfo = &syntheticVersionInfo{
			UpdatedObjectInfo: objInfo,
			empty:             empty,
			resource:          schema.GroupResource{Group: s.pluginID, Resource: apppluginV0.APP_RESOURCE_NAME},
		}
	}
	return s.Storage.Update(ctx, name, objInfo, createValidation, updateValidation, forceAllowCreate, options)
}

type syntheticVersionInfo struct {
	rest.UpdatedObjectInfo
	empty    *apppluginV0.Settings
	resource schema.GroupResource
}

func (i *syntheticVersionInfo) Preconditions() *metav1.Preconditions {
	preconditions := i.UpdatedObjectInfo.Preconditions()
	if preconditions == nil || preconditions.UID == nil || *preconditions.UID != i.empty.UID {
		return preconditions
	}
	// Dry-run storage checks preconditions before UpdatedObject can supply the
	// synthetic object. Check its UID inside UpdatedObject instead.
	copy := *preconditions
	copy.UID = nil
	return &copy
}

func (i *syntheticVersionInfo) UpdatedObject(ctx context.Context, oldObj runtime.Object) (runtime.Object, error) {
	old, err := meta.Accessor(oldObj)
	if err != nil {
		return nil, err
	}
	synthetic := old.GetResourceVersion() == "" || old.GetResourceVersion() == "0"
	if old.GetResourceVersion() == "" {
		oldObj = i.empty.DeepCopy()
		old = oldObj.(*apppluginV0.Settings)
	}
	if preconditions := i.UpdatedObjectInfo.Preconditions(); preconditions != nil && preconditions.UID != nil && *preconditions.UID != old.GetUID() {
		return nil, apierrors.NewConflict(i.resource, i.empty.Name, fmt.Errorf("settings UID does not match the update precondition"))
	}
	obj, err := i.UpdatedObjectInfo.UpdatedObject(ctx, oldObj)
	if err != nil || obj == nil {
		return obj, err
	}
	acc, err := meta.Accessor(obj)
	if err != nil {
		return nil, err
	}
	if acc.GetResourceVersion() != "0" {
		return obj, nil
	}
	// Kubernetes treats version "0" as unconditional. Only drop it for the
	// synthetic object from this update attempt, never for saved settings.
	if !synthetic {
		return nil, apierrors.NewConflict(i.resource, i.empty.Name, fmt.Errorf("settings have been saved since the synthetic object was read"))
	}
	acc.SetResourceVersion("")
	return obj, nil
}

func (s *lifecycleStorage) Delete(ctx context.Context, name string, validate rest.ValidateObjectFunc, options *metav1.DeleteOptions) (runtime.Object, bool, error) {
	if s.autoEnabled {
		return nil, false, errAutoEnabledDelete
	}
	return s.Storage.Delete(ctx, name, validate, options)
}

func (s *lifecycleStorage) DeleteCollection(ctx context.Context, validate rest.ValidateObjectFunc, options *metav1.DeleteOptions, listOptions *internalversion.ListOptions) (runtime.Object, error) {
	if s.autoEnabled {
		return nil, errAutoEnabledDelete
	}
	if c, ok := s.Storage.(rest.CollectionDeleter); ok {
		return c.DeleteCollection(ctx, validate, options, listOptions)
	}
	return nil, apierrors.NewMethodNotSupported(apppluginV0.SettingsResourceInfo.GroupResource(), "deletecollection")
}

func (s *lifecycleStorage) Watch(ctx context.Context, opts *internalversion.ListOptions) (watch.Interface, error) {
	if w, ok := s.Storage.(rest.Watcher); ok {
		return w.Watch(ctx, opts)
	}
	return nil, apierrors.NewMethodNotSupported(apppluginV0.SettingsResourceInfo.GroupResource(), "watch")
}

func (s *lifecycleStorage) empty(ctx context.Context) (*apppluginV0.Settings, error) {
	nsInfo, err := request.NamespaceInfoFrom(ctx, true)
	if err != nil {
		return nil, err
	}
	return newEmptySettings(nsInfo, s.pluginID), nil
}
