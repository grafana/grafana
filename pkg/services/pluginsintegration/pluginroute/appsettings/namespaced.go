package appsettings

import (
	"context"
	"errors"

	claims "github.com/grafana/authlib/types"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
)

// NamespaceSettings returns the plugin settings service for the namespace in
// the request context.
type NamespaceSettings func(ctx context.Context) (pluginsettings.Service, error)

// NewNamespacedSettingsStore serves one plugin's settings for many namespaces,
// each with its own settings service, with the same objects as
// NewLegacySettingsStore. Reads, writes and decryption each use the service
// resolve returns for the request.
//
// It rejects writes that change the stored spec.enabled, and creates settings
// only with spec.enabled set to true. PluginStateChangedEvent subscribers in
// the Grafana instance that owns the namespace do not see its writes.
func NewNamespacedSettingsStore(pluginID string, resolve NamespaceSettings) grafanarest.Storage {
	s := newLegacySettingsStore(pluginID, pluginID, namespacedSettings{pluginID: pluginID, resolve: resolve})
	s.rejectEnabledChanges = true
	return s
}

type namespacedSettings struct {
	pluginID string
	resolve  NamespaceSettings
}

var (
	_ LegacySettingsReader = namespacedSettings{}
	_ legacySettingsWriter = namespacedSettings{}
)

// service resolves the namespace's settings service after checking that the
// requester may use the namespace.
func (n namespacedSettings) service(ctx context.Context) (pluginsettings.Service, error) {
	ns := request.NamespaceValue(ctx)
	if ns == "" {
		return nil, apierrors.NewBadRequest("a namespace is required")
	}
	user, err := identity.GetRequester(ctx)
	if err != nil {
		return nil, apierrors.NewUnauthorized("a requester is required")
	}
	if !claims.NamespaceMatches(user.GetNamespace(), ns) {
		gr := schema.GroupResource{Group: n.pluginID, Resource: apppluginV0.APP_RESOURCE_NAME}
		return nil, apierrors.NewForbidden(gr, apppluginV0.INSTANCE_NAME, errors.New("namespace access denied"))
	}
	svc, err := n.resolve(ctx)
	if err != nil {
		return nil, err
	}
	if svc == nil {
		return nil, errors.New("no plugin settings service for the namespace")
	}
	return svc, nil
}

func (n namespacedSettings) GetPluginSettingByPluginID(ctx context.Context, args *pluginsettings.GetByPluginIDArgs) (*pluginsettings.DTO, error) {
	svc, err := n.service(ctx)
	if err != nil {
		return nil, err
	}
	return svc.GetPluginSettingByPluginID(ctx, args)
}

func (n namespacedSettings) UpdatePluginSetting(ctx context.Context, args *pluginsettings.UpdateArgs) error {
	svc, err := n.service(ctx)
	if err != nil {
		return err
	}
	return svc.UpdatePluginSetting(ctx, args)
}

// DecryptedValues returns no values when the namespace's service cannot be
// resolved, as pluginsettings.Service does when decryption fails.
func (n namespacedSettings) DecryptedValues(ctx context.Context, ps *pluginsettings.DTO) map[string]string {
	svc, err := n.service(ctx)
	if err != nil {
		logger.FromContext(ctx).Error("Failed to resolve the namespace to decrypt plugin settings", "plugin", n.pluginID, "error", err)
		return map[string]string{}
	}
	return svc.DecryptedValues(ctx, ps)
}
