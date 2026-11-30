package appsettings

import (
	"context"
	"errors"
	"testing"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
)

// tenantService is one tenant's settings, with secrets it decrypts to its own values.
type tenantService struct {
	pluginsettings.Service
	ps        *pluginsettings.DTO
	decrypted map[string]string
	updates   []*pluginsettings.UpdateArgs
}

func (s *tenantService) GetPluginSettingByPluginID(context.Context, *pluginsettings.GetByPluginIDArgs) (*pluginsettings.DTO, error) {
	if s.ps == nil {
		return nil, pluginsettings.ErrPluginSettingNotFound
	}
	return s.ps, nil
}

func (s *tenantService) UpdatePluginSetting(_ context.Context, args *pluginsettings.UpdateArgs) error {
	s.updates = append(s.updates, args)
	s.ps = &pluginsettings.DTO{PluginID: args.PluginID, OrgID: args.OrgID, Enabled: args.Enabled, JSONData: args.JSONData}
	return nil
}

func (s *tenantService) DecryptedValues(context.Context, *pluginsettings.DTO) map[string]string {
	return s.decrypted
}

func tenantRequest(t *testing.T, namespace, requesterNamespace string) context.Context {
	ctx := request.WithNamespace(t.Context(), namespace)
	ctx = identity.WithRequester(ctx, &identity.StaticRequester{Type: types.TypeUser, UserUID: "u", Namespace: requesterNamespace, OrgID: 1})
	return pluginsettings.WithSecureContextShim(ctx)
}

func newTenants(services map[string]*tenantService) (TenantSettings, *[]string) {
	var resolved []string
	return func(ctx context.Context) (pluginsettings.Service, error) {
		ns := request.NamespaceValue(ctx)
		resolved = append(resolved, ns)
		svc, ok := services[ns]
		if !ok {
			return nil, errors.New("unknown tenant")
		}
		return svc, nil
	}, &resolved
}

func TestTenantSettingsStore_ReadsAndDecryptsPerTenant(t *testing.T) {
	services := map[string]*tenantService{
		"stacks-1": {ps: &pluginsettings.DTO{PluginID: "test-app", OrgID: 1, Enabled: true, SecureJSONData: map[string][]byte{"key": []byte("c1")}}, decrypted: map[string]string{"key": "one"}},
		"stacks-2": {ps: &pluginsettings.DTO{PluginID: "test-app", OrgID: 1, Enabled: true, SecureJSONData: map[string][]byte{"key": []byte("c2")}}, decrypted: map[string]string{"key": "two"}},
	}
	tenants, _ := newTenants(services)
	storage := NewTenantSettingsStore("test-app", tenants)

	for ns, want := range map[string]string{"stacks-1": "one", "stacks-2": "two"} {
		ctx := tenantRequest(t, ns, ns)
		obj, err := storage.Get(ctx, apppluginV0.INSTANCE_NAME, nil)
		require.NoError(t, err)
		require.Contains(t, obj.(*apppluginV0.Settings).Secure, "key")

		decrypt, ok := pluginsettings.StashedDecryptedSecureJSONLoader(ctx)
		require.True(t, ok)
		values, err := decrypt(ctx)
		require.NoError(t, err)
		require.Equal(t, map[string]string{"key": want}, values, "namespace %s", ns)
	}
}

func TestTenantSettingsStore_ChecksTheNamespaceBeforeResolving(t *testing.T) {
	tenants, resolved := newTenants(map[string]*tenantService{"stacks-1": {}})
	storage := NewTenantSettingsStore("test-app", tenants)

	_, err := storage.Get(tenantRequest(t, "stacks-1", "stacks-2"), apppluginV0.INSTANCE_NAME, nil)
	require.True(t, apierrors.IsForbidden(err), err)

	noUser := pluginsettings.WithSecureContextShim(request.WithNamespace(t.Context(), "stacks-1"))
	_, err = storage.Get(noUser, apppluginV0.INSTANCE_NAME, nil)
	require.True(t, apierrors.IsUnauthorized(err), err)

	// Decryption checks the namespace too, and returns no values.
	values := tenantSettings{pluginID: "test-app", tenant: tenants}.DecryptedValues(tenantRequest(t, "stacks-1", "stacks-2"), &pluginsettings.DTO{SecureJSONData: map[string][]byte{"key": []byte("c1")}})
	require.Empty(t, values)

	require.Empty(t, *resolved, "no tenant is resolved for a requester outside the namespace")

	// A requester with every namespace may use any of them.
	_, err = storage.Get(tenantRequest(t, "stacks-1", "*"), apppluginV0.INSTANCE_NAME, nil)
	require.NoError(t, err)
}

func TestTenantSettingsStore_ReturnsTheResolverError(t *testing.T) {
	tenants, _ := newTenants(map[string]*tenantService{})
	storage := NewTenantSettingsStore("test-app", tenants)

	_, err := storage.Get(tenantRequest(t, "stacks-9", "stacks-9"), apppluginV0.INSTANCE_NAME, nil)
	require.ErrorContains(t, err, "unknown tenant")
}

func TestTenantSettingsStore_WritesToTheTenantAndRejectsEnabledChanges(t *testing.T) {
	stack1 := &tenantService{ps: &pluginsettings.DTO{PluginID: "test-app", OrgID: 1, Enabled: true}}
	stack2 := &tenantService{}
	tenants, _ := newTenants(map[string]*tenantService{"stacks-1": stack1, "stacks-2": stack2})
	storage := NewTenantSettingsStore("test-app", tenants).(rest.Updater)
	ctx := tenantRequest(t, "stacks-1", "stacks-1")

	update := func(enabled bool, dryRun bool) error {
		obj := &apppluginV0.Settings{
			ObjectMeta: metav1.ObjectMeta{Name: apppluginV0.INSTANCE_NAME, Namespace: "stacks-1"},
			Spec:       apppluginV0.SettingsSpec{Enabled: enabled, JsonData: common.Unstructured{Object: map[string]any{"k": "v"}}},
		}
		opts := &metav1.UpdateOptions{}
		if dryRun {
			opts.DryRun = []string{metav1.DryRunAll}
		}
		_, _, err := storage.Update(ctx, apppluginV0.INSTANCE_NAME, rest.DefaultUpdatedObjectInfo(obj), nil, nil, false, opts)
		return err
	}

	require.NoError(t, update(true, false))
	require.Len(t, stack1.updates, 1)
	require.Equal(t, map[string]any{"k": "v"}, stack1.updates[0].JSONData)
	require.Empty(t, stack2.updates)

	for _, dryRun := range []bool{false, true} {
		err := update(false, dryRun)
		require.True(t, apierrors.IsBadRequest(err), "dryRun=%v: %v", dryRun, err)
	}
	require.Len(t, stack1.updates, 1)
	require.True(t, stack1.ps.Enabled)
}
