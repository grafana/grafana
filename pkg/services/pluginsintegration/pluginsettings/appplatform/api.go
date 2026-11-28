package appplatform

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/util/retry"

	"github.com/grafana/grafana-app-sdk/resource"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/apiserver/restcfg"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/plugincontext"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/settingsschema"
)

// clientProvider returns the client of one plugin's settings in one namespace.
type clientProvider interface {
	resource(ctx context.Context, pluginID, namespace string) (dynamic.ResourceInterface, error)
}

const (
	routerPollInterval = 100 * time.Millisecond
	routerWaitTimeout  = 2 * time.Minute
)

// routedClients reach the settings API through the loopback rest config, whose
// requests carry a requester and so go through the router, the only server of
// app plugin settings.
type routedClients struct {
	restConfig restcfg.RestConfigProvider
	router     RouterReadiness
	// routerReady stays set once the router first serves: from then on it
	// keeps the plugin groups, even while its readiness fails.
	routerReady atomic.Bool

	mu     sync.Mutex
	client dynamic.Interface
}

func newRoutedClients(restConfig restcfg.RestConfigProvider, router RouterReadiness) *routedClients {
	return &routedClients{restConfig: restConfig, router: router}
}

func (c *routedClients) resource(ctx context.Context, pluginID, namespace string) (dynamic.ResourceInterface, error) {
	client, err := c.dynamic(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.awaitRouter(ctx); err != nil {
		return nil, err
	}
	gvr := schema.GroupVersionResource{Group: pluginID, Version: apppluginV0.VERSION, Resource: apppluginV0.APP_RESOURCE_NAME}
	return client.Resource(gvr).Namespace(namespace), nil
}

func (c *routedClients) dynamic(ctx context.Context) (dynamic.Interface, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client != nil {
		return c.client, nil
	}
	cfg, err := c.restConfig.GetRestConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings API rest config: %w", err)
	}
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("settings API client: %w", err)
	}
	c.client = client
	return client, nil
}

// awaitRouter waits for the router's first reconcile, which loads the settings
// APIs. Until then in-process requests reach the embedded API server, which
// does not serve them; startup writers such as provisioning can get there first.
func (c *routedClients) awaitRouter(ctx context.Context) error {
	if c.routerReady.Load() {
		return nil
	}
	if c.router.Ready(ctx) == nil {
		c.routerReady.Store(true)
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, routerWaitTimeout)
	defer cancel()
	ticker := time.NewTicker(routerPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("the router does not serve the settings API yet: %w", ctx.Err())
		case <-ticker.C:
			if c.router.Ready(ctx) == nil {
				c.routerReady.Store(true)
				return nil
			}
		}
	}
}

// apiError keeps the settings API's status error reachable with errors.As, so
// the legacy handler can answer with its status and causes.
func apiError(pluginID string, err error) error {
	return fmt.Errorf("plugin %s settings API: %w", pluginID, err)
}

// get reads the settings of pluginID in orgID as the service: legacy readers
// read settings on behalf of Grafana, not of a user.
func (s *Service) get(ctx context.Context, pluginID string, orgID int64) (*apppluginV0.Settings, error) {
	ctx = identity.WithServiceIdentityContext(ctx, orgID)
	client, err := s.clients.resource(ctx, pluginID, s.namespacer(orgID))
	if err != nil {
		return nil, apiError(pluginID, err)
	}
	obj, err := getSettings(ctx, client)
	if apierrors.IsNotFound(err) {
		return nil, pluginsettings.ErrPluginSettingNotFound
	}
	if err != nil {
		return nil, apiError(pluginID, err)
	}
	return obj, nil
}

func getSettings(ctx context.Context, client dynamic.ResourceInterface) (*apppluginV0.Settings, error) {
	u, err := client.Get(ctx, apppluginV0.INSTANCE_NAME, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return fromUnstructured(u)
}

func fromUnstructured(u *unstructured.Unstructured) (*apppluginV0.Settings, error) {
	data, err := u.MarshalJSON()
	if err != nil {
		return nil, err
	}
	obj := &apppluginV0.Settings{}
	if err := json.Unmarshal(data, obj); err != nil {
		return nil, fmt.Errorf("decoding settings: %w", err)
	}
	return obj, nil
}

// toUnstructured keeps the plaintext of secure values to create: their JSON
// encoding redacts it, and the client must send it to the API.
func toUnstructured(obj *apppluginV0.Settings) (*unstructured.Unstructured, error) {
	withoutSecure := *obj
	withoutSecure.Secure = nil
	data, err := json.Marshal(&withoutSecure)
	if err != nil {
		return nil, err
	}
	u := &unstructured.Unstructured{}
	if err := u.UnmarshalJSON(data); err != nil {
		return nil, err
	}
	if len(obj.Secure) == 0 {
		return u, nil
	}
	secure := make(map[string]any, len(obj.Secure))
	for key, value := range obj.Secure {
		entry := map[string]any{}
		if !value.Create.IsZero() {
			entry["create"] = string(value.Create)
		}
		if value.Name != "" {
			entry["name"] = value.Name
		}
		if value.Remove {
			entry["remove"] = true
		}
		secure[key] = entry
	}
	u.Object["secure"] = secure
	return u, nil
}

// toDTO maps settings read from the API to what legacy readers expect. Secure
// keys carry their secure value names, which DecryptedValues resolves; keys
// the migration left in SQL carry legacySecretName until they are copied.
func toDTO(obj *apppluginV0.Settings, orgID int64, pluginID string) *pluginsettings.DTO {
	dto := &pluginsettings.DTO{
		OrgID:            orgID,
		PluginID:         pluginID,
		PluginVersion:    obj.Annotations[pluginsettings.AnnoKeyPluginVersion],
		JSONData:         obj.Spec.JsonData.Object,
		Enabled:          obj.Spec.Enabled,
		Updated:          obj.CreationTimestamp.Time,
		SecureValueNames: true,
	}
	if meta, err := utils.MetaAccessor(obj); err == nil {
		if updated, err := meta.GetUpdatedTimestamp(); err == nil && updated != nil {
			dto.Updated = *updated
		}
	}
	if dto.JSONData == nil {
		dto.JSONData = map[string]any{}
	}
	dto.SecureJSONData = make(map[string][]byte, len(obj.Secure))
	for key, value := range obj.Secure {
		if value.Name != "" {
			dto.SecureJSONData[key] = []byte(value.Name)
		}
	}
	// An unreadable list is taken as empty: the keys it meant are unknown.
	pending, _ := pendingLegacySecrets(obj)
	for _, key := range pending {
		dto.SecureJSONData[key] = []byte(legacySecretName)
	}
	return dto
}

// writeContext runs a write as its caller, as the legacy handler's own checks
// did. Manager writes, and writes without a caller such as provisioning, run
// as the service, which admission accepts as the manager.
func writeContext(ctx context.Context, args *pluginsettings.UpdateArgs) context.Context {
	if args.Manager == nil {
		if requester, err := identity.GetRequester(ctx); err == nil && requester != nil {
			return ctx
		}
	}
	return identity.WithServiceIdentityContext(ctx, args.OrgID)
}

// write saves args through the settings API, creating the object when it does
// not exist. unified is whether the object lives in unified storage, where its
// annotations and secure value names persist.
func (s *Service) write(ctx context.Context, args *pluginsettings.UpdateArgs, unified bool) error {
	ctx = writeContext(ctx, args)
	namespace := s.namespacer(args.OrgID)
	client, err := s.clients.resource(ctx, args.PluginID, namespace)
	if err != nil {
		return apiError(args.PluginID, err)
	}

	var stateChanged bool
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		current, err := getSettings(ctx, client)
		switch {
		case apierrors.IsNotFound(err):
			current = nil
		case err != nil:
			return err
		}
		// Values the migration left in SQL are copied first, so a write that
		// clears or replaces one acts on the object's own value.
		if unified && current != nil && current.Annotations[pluginsettings.AnnoKeyLegacySecrets] != "" {
			if err := s.copyPluginLegacySecrets(ctx, args.OrgID, args.PluginID); err != nil {
				s.log.FromContext(ctx).Warn("Failed to copy legacy plugin secure values before a write", "orgId", args.OrgID, "pluginId", args.PluginID, "error", err)
			} else if current, err = getSettings(ctx, client); err != nil {
				return err
			}
		}
		obj := buildWrite(args, current, namespace, unified)
		u, err := toUnstructured(obj)
		if err != nil {
			return err
		}
		fieldManager := ""
		if args.Manager != nil {
			fieldManager = args.Manager.Identity
		}
		if current == nil {
			_, err = client.Create(ctx, u, metav1.CreateOptions{FieldManager: fieldManager})
		} else {
			_, err = client.Update(ctx, u, metav1.UpdateOptions{FieldManager: fieldManager})
		}
		stateChanged = current == nil || current.Spec.Enabled != args.Enabled
		return err
	})
	if err != nil {
		return apiError(args.PluginID, err)
	}

	// SQL publishes this on its writes, which unified storage replaces.
	if unified && stateChanged {
		if err := s.events.Publish(ctx, &pluginsettings.PluginStateChangedEvent{
			PluginId: args.PluginID,
			OrgId:    args.OrgID,
			Enabled:  args.Enabled,
		}); err != nil {
			s.log.FromContext(ctx).Error("Failed to publish plugin state change", "pluginId", args.PluginID, "error", err)
		}
	}
	return nil
}

// buildWrite maps a legacy write onto the settings object. jsonData is
// replaced, as in SQL. A non-empty secure value is created and an empty one
// removed; keys not written keep their stored values, sent by name in Unified
// mode. The stored annotations are kept, so a user write does not release a
// managed object.
func buildWrite(args *pluginsettings.UpdateArgs, current *apppluginV0.Settings, namespace string, unified bool) *apppluginV0.Settings {
	obj := &apppluginV0.Settings{
		TypeMeta: metav1.TypeMeta{
			APIVersion: args.PluginID + "/" + apppluginV0.VERSION,
			Kind:       apppluginV0.SettingsResourceInfo.GroupVersionKind().Kind,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      apppluginV0.INSTANCE_NAME,
			Namespace: namespace,
		},
	}
	var stored map[string]any
	var storedSecure resource.InlineSecureValues
	if current != nil {
		obj.ResourceVersion = current.ResourceVersion
		obj.Labels = maps.Clone(current.Labels)
		obj.Annotations = maps.Clone(current.Annotations)
		stored = current.Spec.JsonData.Object
		storedSecure = current.Secure
	}
	if obj.Annotations == nil {
		obj.Annotations = map[string]string{}
	}

	jsonData := args.JSONData
	secure := resource.InlineSecureValues{}
	for key, value := range args.SecureJSONData {
		switch {
		case value != "":
			secure[key] = resource.InlineSecureValue{Create: resource.NewSecretValue(value)}
		// Unified storage rejects removing a value it does not have; the
		// legacy store saves an empty one, as SQL did.
		case !unified || storedSecure[key].Name != "":
			secure[key] = resource.InlineSecureValue{Remove: true}
		}
	}

	if m := args.Manager; m != nil {
		if unified {
			jsonData = mergeManaged(stored, settingsschema.ParseManagedKeys(obj.Annotations[settingsschema.AnnoKeyManagedKeys]), args.JSONData)
			// Secrets the manager set before and no longer sets are removed.
			for _, key := range settingsschema.ParseManagedKeys(obj.Annotations[settingsschema.AnnoKeyManagedSecrets]) {
				if _, written := args.SecureJSONData[key]; !written && storedSecure[key].Name != "" {
					secure[key] = resource.InlineSecureValue{Remove: true}
				}
			}
		}
		obj.Annotations[utils.AnnoKeyManagerKind] = string(m.Kind)
		obj.Annotations[utils.AnnoKeyManagerIdentity] = m.Identity
		if m.AllowsEdits {
			obj.Annotations[utils.AnnoKeyManagerAllowsEdits] = "true"
		} else {
			delete(obj.Annotations, utils.AnnoKeyManagerAllowsEdits)
		}
		obj.Annotations[settingsschema.AnnoKeyManagedKeys] = settingsschema.FormatManagedKeys(slices.Collect(maps.Keys(args.JSONData)))
		var managedSecrets []string
		for key, value := range args.SecureJSONData {
			if value != "" {
				managedSecrets = append(managedSecrets, key)
			}
		}
		obj.Annotations[settingsschema.AnnoKeyManagedSecrets] = settingsschema.FormatManagedKeys(managedSecrets)
	}

	if args.PluginVersion != "" {
		obj.Annotations[pluginsettings.AnnoKeyPluginVersion] = args.PluginVersion
	} else {
		delete(obj.Annotations, pluginsettings.AnnoKeyPluginVersion)
	}
	if len(obj.Annotations) == 0 {
		obj.Annotations = nil
	}
	// Kept values are sent by name, so the object admission sees lists every
	// secure value it will have. In DualWrite the stored names are the legacy
	// store's projections, which must never be written to unified storage, so
	// they are left out and kept by omission.
	if unified {
		for key, value := range storedSecure {
			if _, written := secure[key]; !written && value.Name != "" {
				secure[key] = resource.InlineSecureValue{Name: value.Name}
			}
		}
	}

	obj.Spec.Enabled = args.Enabled
	obj.Spec.JsonData = common.Unstructured{Object: jsonData}
	if len(secure) > 0 {
		obj.Secure = secure
	}
	return obj
}

// mergeManaged replaces what a manager set before with what it sets now, and
// keeps the keys others set.
func mergeManaged(stored map[string]any, managedBefore []string, written map[string]any) map[string]any {
	merged := make(map[string]any, len(stored)+len(written))
	for key, value := range stored {
		if !slices.Contains(managedBefore, key) {
			merged[key] = value
		}
	}
	maps.Copy(merged, written)
	return merged
}

// updatePluginVersion records the plugin version whose dashboards were
// imported. Without settings there is nothing to record, as in SQL.
func (s *Service) updatePluginVersion(ctx context.Context, args *pluginsettings.UpdatePluginVersionArgs) error {
	ctx = identity.WithServiceIdentityContext(ctx, args.OrgID)
	client, err := s.clients.resource(ctx, args.PluginID, s.namespacer(args.OrgID))
	if err != nil {
		return apiError(args.PluginID, err)
	}
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		u, err := client.Get(ctx, apppluginV0.INSTANCE_NAME, metav1.GetOptions{})
		if err != nil {
			return err
		}
		annotations := u.GetAnnotations()
		if annotations[pluginsettings.AnnoKeyPluginVersion] == args.PluginVersion {
			return nil
		}
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[pluginsettings.AnnoKeyPluginVersion] = args.PluginVersion
		u.SetAnnotations(annotations)
		_, err = client.Update(ctx, u, metav1.UpdateOptions{})
		return err
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return apiError(args.PluginID, err)
	}
	plugincontext.InvalidateSettingsCache(s.cache, args.PluginID)
	return nil
}
