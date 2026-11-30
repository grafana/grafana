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

// TenantSettings returns the plugin settings service of the tenant that the
// request context's namespace names. Each tenant needs its own service, since
// a service caches decrypted values by row ID.
type TenantSettings func(ctx context.Context) (pluginsettings.Service, error)

// NewTenantSettingsStore serves one plugin's settings from many tenants'
// databases, with the same objects as NewLegacySettingsStore. Reads, writes and
// decryption each use the service tenant returns for the request.
//
// It rejects writes that change spec.enabled. Saving them publishes
// PluginStateChangedEvent, whose subscribers run only in the tenant's own
// Grafana, so the change would not reach them.
func NewTenantSettingsStore(pluginID string, tenant TenantSettings) grafanarest.Storage {
	s := newLegacySettingsStore(pluginID, pluginID, tenantSettings{pluginID: pluginID, tenant: tenant})
	s.rejectEnabledChanges = true
	return s
}

type tenantSettings struct {
	pluginID string
	tenant   TenantSettings
}

var (
	_ LegacySettingsReader = tenantSettings{}
	_ legacySettingsWriter = tenantSettings{}
	_ contextDecrypter     = tenantSettings{}
)

// service resolves the tenant's service after checking that the requester may
// use the namespace: a cross-tenant read would expose another tenant's secrets.
func (t tenantSettings) service(ctx context.Context) (pluginsettings.Service, error) {
	ns := request.NamespaceValue(ctx)
	if ns == "" {
		return nil, apierrors.NewBadRequest("a namespace is required")
	}
	user, err := identity.GetRequester(ctx)
	if err != nil {
		return nil, apierrors.NewUnauthorized("a requester is required")
	}
	if !claims.NamespaceMatches(user.GetNamespace(), ns) {
		gr := schema.GroupResource{Group: t.pluginID, Resource: apppluginV0.APP_RESOURCE_NAME}
		return nil, apierrors.NewForbidden(gr, apppluginV0.INSTANCE_NAME, errors.New("namespace access denied"))
	}
	svc, err := t.tenant(ctx)
	if err != nil {
		return nil, err
	}
	if svc == nil {
		return nil, errors.New("no plugin settings service for the tenant")
	}
	return svc, nil
}

func (t tenantSettings) GetPluginSettingByPluginID(ctx context.Context, args *pluginsettings.GetByPluginIDArgs) (*pluginsettings.DTO, error) {
	svc, err := t.service(ctx)
	if err != nil {
		return nil, err
	}
	return svc.GetPluginSettingByPluginID(ctx, args)
}

func (t tenantSettings) UpdatePluginSetting(ctx context.Context, args *pluginsettings.UpdateArgs) error {
	svc, err := t.service(ctx)
	if err != nil {
		return err
	}
	return svc.UpdatePluginSetting(ctx, args)
}

func (t tenantSettings) decryptedValues(ctx context.Context, ps *pluginsettings.DTO) (map[string]string, error) {
	svc, err := t.service(ctx)
	if err != nil {
		return nil, err
	}
	return svc.DecryptedValues(ps), nil
}

// DecryptedValues cannot choose a tenant without a context. The settings store
// calls decryptedValues instead.
func (tenantSettings) DecryptedValues(*pluginsettings.DTO) map[string]string {
	return map[string]string{}
}
