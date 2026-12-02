package appplatform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/plugincontext"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/storage/unified/migrations/contract"
)

// legacySecretName stands, in a DTO's SecureJSONData, for a value still only
// in plugin_setting. Secure value names are Kubernetes names, which cannot
// hold an underscore or a colon, so it never names a real one.
const legacySecretName = "plugin_setting:legacy"

// pendingLegacySecrets returns the keys the migration listed whose values
// are not copied yet. A key the object has a value for was written after the
// migration, and that value replaces the one in SQL.
func pendingLegacySecrets(obj *apppluginV0.Settings) ([]string, error) {
	listed := obj.Annotations[pluginsettings.AnnoKeyLegacySecrets]
	if listed == "" {
		return nil, nil
	}
	var keys []string
	if err := json.Unmarshal([]byte(listed), &keys); err != nil {
		return nil, fmt.Errorf("invalid %s annotation: %w", pluginsettings.AnnoKeyLegacySecrets, err)
	}
	return slices.DeleteFunc(keys, func(key string) bool { return obj.Secure[key].Name != "" }), nil
}

// legacySecrets decrypts the secure values plugin_setting holds for a
// plugin. A key absent from the result is not in SQL; one that is there but
// could not be decrypted is an error, so it is never taken for cleared.
func (s *Service) legacySecrets(ctx context.Context, orgID int64, pluginID string, keys []string) (map[string]string, error) {
	row, err := s.legacy.GetPluginSettingByPluginID(ctx, &pluginsettings.GetByPluginIDArgs{PluginID: pluginID, OrgID: orgID})
	if errors.Is(err, pluginsettings.ErrPluginSettingNotFound) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading legacy settings: %w", err)
	}
	decrypted := s.legacy.DecryptedValues(row)
	values := make(map[string]string, len(keys))
	for _, key := range keys {
		if _, stored := row.SecureJSONData[key]; !stored {
			continue
		}
		value, ok := decrypted[key]
		if !ok {
			return nil, fmt.Errorf("legacy secure value %q could not be decrypted", key)
		}
		values[key] = value
	}
	return values, nil
}

// copyLegacySecrets copies, for every org, the secure values of the migrated
// settings of plugins read from unified storage.
func (s *Service) copyLegacySecrets(ctx context.Context) {
	s.log.Info("Copying legacy plugin secure values to the settings API")
	orgIDs, err := s.allOrgIDs(ctx)
	if err != nil {
		s.log.Error("Failed to copy legacy plugin secure values, retrying on next start", "error", err)
		return
	}
	var copied, failed, notInstalled, notUnified int
	for _, orgID := range orgIDs {
		if !s.ownsNamespace(orgID) {
			continue
		}
		objs, err := s.listStored(ctx, orgID)
		if err != nil {
			failed++
			s.log.Error("Failed to copy legacy plugin secure values, retrying on next start", "orgId", orgID, "error", err)
			continue
		}
		for _, obj := range objs {
			if obj.Annotations[pluginsettings.AnnoKeyLegacySecrets] == "" {
				continue
			}
			if p, ok := s.plugins.Plugin(ctx, obj.Name, ""); !ok || p.ID != obj.Name || !p.IsApp() {
				notInstalled++
				s.log.Debug("Not copying legacy plugin secure values: the app is not installed", "orgId", orgID, "pluginId", obj.Name)
				continue
			}
			// The plugin's settings API serves the object only in Unified
			// mode; the values are copied once it is.
			if s.mode(ctx, obj.Name) != contract.StorageModeUnified {
				notUnified++
				s.log.Debug("Not copying legacy plugin secure values: the settings are not in unified storage mode", "orgId", orgID, "pluginId", obj.Name)
				continue
			}
			if err := s.copyPluginLegacySecrets(ctx, orgID, obj.Name); err != nil {
				failed++
				s.log.Error("Failed to copy legacy plugin secure values, retrying on next start", "orgId", orgID, "pluginId", obj.Name, "error", err)
				continue
			}
			copied++
			s.log.Info("Copied legacy plugin secure values to the settings API", "orgId", orgID, "pluginId", obj.Name)
		}
	}
	s.log.Info("Finished copying legacy plugin secure values", "orgs", len(orgIDs), "copied", copied, "failed", failed,
		"skippedNotInstalled", notInstalled, "skippedNotUnified", notUnified)
}

// copyPluginLegacySecrets creates, through the settings API, the values the
// migration listed and removes the list in the same write. It writes as the
// service: admission lets only a service identity clear the list.
func (s *Service) copyPluginLegacySecrets(ctx context.Context, orgID int64, pluginID string) error {
	ctx = identity.WithServiceIdentityContext(ctx, orgID)
	client, err := s.clients.resource(ctx, pluginID, s.namespacer(orgID))
	if err != nil {
		return apiError(pluginID, err)
	}
	copied := false
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		current, err := getSettings(ctx, client)
		if err != nil {
			return err
		}
		if current.Annotations[pluginsettings.AnnoKeyLegacySecrets] == "" {
			return nil
		}
		pending, err := pendingLegacySecrets(current)
		if err != nil {
			return err
		}
		var values map[string]string
		if len(pending) > 0 {
			if values, err = s.legacySecrets(ctx, orgID, pluginID, pending); err != nil {
				return err
			}
		}

		obj := current.DeepCopy()
		delete(obj.Annotations, pluginsettings.AnnoKeyLegacySecrets)
		// Kept values are sent by name, so admission sees every value the
		// object will have.
		secure := resource.InlineSecureValues{}
		for key, value := range current.Secure {
			if value.Name != "" {
				secure[key] = resource.InlineSecureValue{Name: value.Name}
			}
		}
		for _, key := range pending {
			// SQL keeps cleared values as empty strings; the API has no such value.
			if value := values[key]; value != "" {
				secure[key] = resource.InlineSecureValue{Create: resource.NewSecretValue(value)}
			}
		}
		obj.Secure = nil
		if len(secure) > 0 {
			obj.Secure = secure
		}
		u, err := toUnstructured(obj)
		if err != nil {
			return err
		}
		_, err = client.Update(ctx, u, metav1.UpdateOptions{})
		copied = err == nil
		return err
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return apiError(pluginID, err)
	}
	if copied {
		plugincontext.InvalidateSettingsCache(s.cache, pluginID)
	}
	return nil
}

// withLegacySecrets resolves, among decrypted values, the keys still in SQL.
func (s *Service) withLegacySecrets(ctx context.Context, ps *pluginsettings.DTO, values map[string]string) (map[string]string, error) {
	var keys []string
	for key, name := range ps.SecureJSONData {
		if string(name) == legacySecretName {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return values, nil
	}
	legacy, err := s.legacySecrets(ctx, ps.OrgID, ps.PluginID, keys)
	if err != nil {
		return nil, err
	}
	// Cleared values stay, empty, as the SQL service returns them: a key
	// missing from the result is one that could not be decrypted.
	maps.Copy(values, legacy)
	return values, nil
}
