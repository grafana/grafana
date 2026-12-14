package appsettings

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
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
	list.Items = append(list.Items, *empty)
	return list, nil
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
