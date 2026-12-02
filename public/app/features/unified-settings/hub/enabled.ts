import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

/**
 * Whether the hub is on for this user. It lives in Administration's section nav, so it needs that flag too, and
 * the permission the schema list is served under.
 */
export function isSettingsHubEnabled(): boolean {
  const flags = getFeatureFlagClient();
  return (
    flags.getBooleanValue(FlagKeys.GrafanaNavigationAdminSubNav, false) &&
    flags.getBooleanValue(FlagKeys.GrafanaUnifiedSettings, false) &&
    contextSrv.hasPermission(AccessControlAction.PluginsWrite)
  );
}

/** Whether the settings pages the hub replaces are hidden. Only with the hub on, so nothing becomes unreachable. */
export function isLegacySettingsHidden(): boolean {
  return (
    isSettingsHubEnabled() &&
    getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaUnifiedSettingsHideLegacy, false)
  );
}
