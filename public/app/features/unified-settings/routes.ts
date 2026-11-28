import { SafeDynamicImport } from 'app/core/components/DynamicImports/SafeDynamicImport';
import { type RouteDescriptor } from 'app/core/navigation/types';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { isSettingsHubEnabled } from './hub/enabled';
import { SETTINGS_HUB_ROOT } from './types';

const canManagePlugins = () => contextSrv.evaluatePermission([AccessControlAction.PluginsWrite]);

const overview = SafeDynamicImport(() =>
  import(/* webpackChunkName: "UnifiedSettings" */ './hub/SettingsOverviewPage').then((module) => ({
    default: module.SettingsOverviewPage,
  }))
);

const destination = SafeDynamicImport(() =>
  import(/* webpackChunkName: "UnifiedSettings" */ './hub/SettingsDestinationPage').then((module) => ({
    default: module.SettingsDestinationPage,
  }))
);

export function getUnifiedSettingsRoutes(): RouteDescriptor[] {
  if (!isSettingsHubEnabled()) {
    return [];
  }

  return [
    { path: SETTINGS_HUB_ROOT, roles: canManagePlugins, component: overview },
    { path: `${SETTINGS_HUB_ROOT}/:pluginId`, roles: canManagePlugins, component: destination },
    { path: `${SETTINGS_HUB_ROOT}/:pluginId/:pageId`, roles: canManagePlugins, component: destination },
  ];
}
