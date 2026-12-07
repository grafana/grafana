import { type DashboardMutationAPI, type RestrictedGrafanaApisContextType } from '@grafana/data';
import { getAllowedRestrictedGrafanaApis } from '@grafana/data/internal';
import { config } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { alertingAlertRuleFormSchemaApi } from 'app/features/plugins/components/restrictedGrafanaApis/alerting/alertRuleFormSchema';

import { composerApi } from './composer/composerApi';
import { createExtensionSidebarApi } from './extensionSidebar/extensionSidebarApi';

const sharedApis: RestrictedGrafanaApisContextType = {
  alertingAlertRuleFormSchema: alertingAlertRuleFormSchemaApi.alertingAlertRuleFormSchema,
};

/** One `extensionSidebar` handle per plugin, so every root and the load-time listener of a plugin get the same one. */
const extensionSidebarApis = new Map<string, ReturnType<typeof createExtensionSidebarApi>>();

/**
 * The `extensionSidebar` API for `pluginId`, which moves only that plugin's sidebar. Always present; `canFloat()`
 * reports whether grafana.extensionSidebarFloating lets it float.
 */
export function getExtensionSidebarApi(pluginId: string) {
  let api = extensionSidebarApis.get(pluginId);
  if (!api) {
    api = createExtensionSidebarApi(pluginId);
    extensionSidebarApis.set(pluginId, api);
  }
  return api;
}

/** Whether Composer's flag is on now: Composer exists while it is. */
export function isComposerEnabled(): boolean {
  return getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaDashboardComposer, false);
}

/**
 * Every restricted API Grafana offers `pluginId`, before the allow and block lists pick a plugin's share. Composer exists
 * only while its flag is on.
 */
export function getRestrictedGrafanaApis({
  pluginId,
  composerEnabled,
  dashboardMutationAPI,
}: {
  pluginId: string;
  composerEnabled: boolean;
  dashboardMutationAPI?: DashboardMutationAPI;
}): RestrictedGrafanaApisContextType {
  return {
    ...sharedApis,
    extensionSidebar: getExtensionSidebarApi(pluginId),
    ...(dashboardMutationAPI ? { dashboardMutationAPI } : {}),
    ...(composerEnabled ? { composer: composerApi } : {}),
  };
}

/**
 * What `pluginId` gets at load, for `AppPlugin.onRestrictedApis`: the same objects RestrictedGrafanaApisProvider
 * provides its roots, under the same allow and block lists, with any feature flags as they are now. The id is
 * the one Grafana loads the module for, never one the plugin names. The Dashboard Mutation API is left out: it
 * acts on what the plugin's mounted roots show, so it stays with the provider.
 */
export function getRestrictedGrafanaApisAtLoad(pluginId: string): RestrictedGrafanaApisContextType {
  return getAllowedRestrictedGrafanaApis({
    pluginId,
    apis: getRestrictedGrafanaApis({ pluginId, composerEnabled: isComposerEnabled() }),
    apiAllowList: config.bootData.settings.pluginRestrictedAPIsAllowList,
    apiBlockList: config.bootData.settings.pluginRestrictedAPIsBlockList,
  });
}
