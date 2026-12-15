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

// namespaceService is one namespace's settings, with secrets it decrypts to its own values.
type namespaceService struct {
	pluginsettings.Service
	ps        *pluginsettings.DTO
	decrypted map[string]string
	updates   []*pluginsettings.UpdateArgs
}

func (s *namespaceService) GetPluginSettingByPluginID(context.Context, *pluginsettings.GetByPluginIDArgs) (*pluginsettings.DTO, error) {
	if s.ps == nil {
		return nil, pluginsettings.ErrPluginSettingNotFound
	}
	return s.ps, nil
}

func (s *namespaceService) UpdatePluginSetting(_ context.Context, args *pluginsettings.UpdateArgs) error {
	s.updates = append(s.updates, args)
	s.ps = &pluginsettings.DTO{PluginID: args.PluginID, OrgID: args.OrgID, Enabled: args.Enabled, JSONData: args.JSONData}
	return nil
}

func (s *namespaceService) DecryptedValues(context.Context, *pluginsettings.DTO) map[string]string {
	return s.decrypted
}

func namespacedRequest(t *testing.T, namespace, requesterNamespace string) context.Context {
	ctx := request.WithNamespace(t.Context(), namespace)
	ctx = identity.WithRequester(ctx, &identity.StaticRequester{Type: types.TypeUser, UserUID: "u", Namespace: requesterNamespace, OrgID: 1})
	return pluginsettings.WithSecureContextShim(ctx)
}

func newNamespaces(services map[string]*namespaceService) (NamespaceSettings, *[]string) {
	var resolved []string
	return func(ctx context.Context) (pluginsettings.Service, error) {
		ns := request.NamespaceValue(ctx)
		resolved = append(resolved, ns)
		svc, ok := services[ns]
		if !ok {
			return nil, errors.New("unknown namespace")
		}
		return svc, nil
	}, &resolved
}

func TestNamespacedSettingsStore_ReadsAndDecryptsPerNamespace(t *testing.T) {
	services := map[string]*namespaceService{
		"stacks-1": {ps: &pluginsettings.DTO{PluginID: "test-app", OrgID: 1, Enabled: true, SecureJSONData: map[string][]byte{"key": []byte("c1")}}, decrypted: map[string]string{"key": "one"}},
		"stacks-2": {ps: &pluginsettings.DTO{PluginID: "test-app", OrgID: 1, Enabled: true, SecureJSONData: map[string][]byte{"key": []byte("c2")}}, decrypted: map[string]string{"key": "two"}},
	}
	resolve, _ := newNamespaces(services)
	storage := NewNamespacedSettingsStore("test-app", resolve)

	for ns, want := range map[string]string{"stacks-1": "one", "stacks-2": "two"} {
		ctx := namespacedRequest(t, ns, ns)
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

func TestNamespacedSettingsStore_ChecksTheNamespaceBeforeResolving(t *testing.T) {
	resolve, resolved := newNamespaces(map[string]*namespaceService{"stacks-1": {}})
	storage := NewNamespacedSettingsStore("test-app", resolve)

	_, err := storage.Get(namespacedRequest(t, "stacks-1", "stacks-2"), apppluginV0.INSTANCE_NAME, nil)
	require.True(t, apierrors.IsForbidden(err), err)

	noUser := pluginsettings.WithSecureContextShim(request.WithNamespace(t.Context(), "stacks-1"))
	_, err = storage.Get(noUser, apppluginV0.INSTANCE_NAME, nil)
	require.True(t, apierrors.IsUnauthorized(err), err)

	// Decryption checks the namespace too, and returns no values.
	values := namespacedSettings{pluginID: "test-app", resolve: resolve}.DecryptedValues(namespacedRequest(t, "stacks-1", "stacks-2"), &pluginsettings.DTO{SecureJSONData: map[string][]byte{"key": []byte("c1")}})
	require.Empty(t, values)

	require.Empty(t, *resolved, "no service is resolved for a requester outside the namespace")

	// A requester with every namespace may use any of them.
	_, err = storage.Get(namespacedRequest(t, "stacks-1", "*"), apppluginV0.INSTANCE_NAME, nil)
	require.True(t, apierrors.IsNotFound(err), err)
}

func TestNamespacedSettingsStore_ReturnsTheResolverError(t *testing.T) {
	resolve, _ := newNamespaces(map[string]*namespaceService{})
	storage := NewNamespacedSettingsStore("test-app", resolve)

	_, err := storage.Get(namespacedRequest(t, "stacks-9", "stacks-9"), apppluginV0.INSTANCE_NAME, nil)
	require.ErrorContains(t, err, "unknown namespace")
}

func TestNamespacedSettingsStore_WritesToTheNamespaceAndRejectsDeletion(t *testing.T) {
	stack1 := &namespaceService{ps: &pluginsettings.DTO{PluginID: "test-app", OrgID: 1, Enabled: true}}
	stack2 := &namespaceService{}
	resolve, _ := newNamespaces(map[string]*namespaceService{"stacks-1": stack1, "stacks-2": stack2})
	storage := NewNamespacedSettingsStore("test-app", resolve)
	ctx := namespacedRequest(t, "stacks-1", "stacks-1")
	obj := &apppluginV0.Settings{
		ObjectMeta: metav1.ObjectMeta{Name: apppluginV0.INSTANCE_NAME, Namespace: "stacks-1"},
		Spec:       common.Unstructured{Object: map[string]any{"k": "v"}},
	}
	_, _, err := storage.Update(ctx, apppluginV0.INSTANCE_NAME, rest.DefaultUpdatedObjectInfo(obj), nil, nil, false, &metav1.UpdateOptions{})
	require.NoError(t, err)
	require.Len(t, stack1.updates, 1)
	require.Equal(t, map[string]any{"k": "v"}, stack1.updates[0].JSONData)
	require.Empty(t, stack2.updates)

	for _, dryRun := range [][]string{nil, {metav1.DryRunAll}} {
		_, _, err := storage.Delete(ctx, apppluginV0.INSTANCE_NAME, nil, &metav1.DeleteOptions{DryRun: dryRun})
		require.True(t, apierrors.IsBadRequest(err), "dryRun=%v: %v", dryRun, err)
	}
	require.Len(t, stack1.updates, 1)
	require.True(t, stack1.ps.Enabled)
}

func TestNamespacedSettingsStore_CreatesMissingButDoesNotEnableDisabledSettings(t *testing.T) {
	for _, verb := range []string{"create", "update"} {
		t.Run(verb, func(t *testing.T) {
			stack := &namespaceService{}
			resolve, _ := newNamespaces(map[string]*namespaceService{"stacks-1": stack})
			storage := NewNamespacedSettingsStore("test-app", resolve)
			ctx := namespacedRequest(t, "stacks-1", "stacks-1")
			obj := &apppluginV0.Settings{
				ObjectMeta: metav1.ObjectMeta{Name: apppluginV0.INSTANCE_NAME, Namespace: "stacks-1"},
				Spec:       common.Unstructured{Object: map[string]any{"k": "v"}},
			}
			write := func(dryRun []string) error {
				if verb == "create" {
					_, err := storage.Create(ctx, obj, nil, &metav1.CreateOptions{DryRun: dryRun})
					return err
				}
				_, _, err := storage.Update(ctx, apppluginV0.INSTANCE_NAME, rest.DefaultUpdatedObjectInfo(obj), nil, nil, false, &metav1.UpdateOptions{DryRun: dryRun})
				return err
			}
			require.NoError(t, write([]string{metav1.DryRunAll}))
			require.Empty(t, stack.updates)
			require.NoError(t, write(nil))
			require.Len(t, stack.updates, 1)
			require.True(t, stack.ps.Enabled)

			stack.ps.Enabled = false
			for _, dryRun := range [][]string{nil, {metav1.DryRunAll}} {
				err := write(dryRun)
				require.True(t, apierrors.IsBadRequest(err), "dryRun=%v: %v", dryRun, err)
			}
			require.Len(t, stack.updates, 1)
			require.False(t, stack.ps.Enabled)
		})
	}
}

func TestNamespacedSettingsStore_AutoEnabledPreservesLegacyFlag(t *testing.T) {
	stack := &namespaceService{ps: &pluginsettings.DTO{PluginID: "test-app", OrgID: 1, Enabled: false}}
	resolve, _ := newNamespaces(map[string]*namespaceService{"stacks-1": stack})
	storage := NewNamespacedSettingsStore("test-app", resolve).(*settingsStorage)
	storage.setAutoEnabled(true)
	ctx := namespacedRequest(t, "stacks-1", "stacks-1")
	obj, err := storage.Get(ctx, apppluginV0.INSTANCE_NAME, nil)
	require.NoError(t, err)
	obj.(*apppluginV0.Settings).Spec.Object["k"] = "v"
	_, _, err = storage.Update(ctx, apppluginV0.INSTANCE_NAME, rest.DefaultUpdatedObjectInfo(obj), nil, nil, false, &metav1.UpdateOptions{})
	require.NoError(t, err)
	require.Len(t, stack.updates, 1)
	require.False(t, stack.ps.Enabled)
	require.Equal(t, map[string]any{"k": "v"}, stack.ps.JSONData)
}
