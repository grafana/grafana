import { SafeDynamicImport } from 'app/core/components/DynamicImports/SafeDynamicImport';
import { type RouteDescriptor } from 'app/core/navigation/types';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { SEND_PAGE_PATH } from './bundle/types';
import { isSettingsHubEnabled } from './hub/enabled';
import { SETTINGS_HUB_ROOT } from './types';

const canManagePlugins = () => contextSrv.evaluatePermission([AccessControlAction.PluginsWrite]);

const overview = SafeDynamicImport(() =>
  import(/* webpackChunkName: "UnifiedSettings" */ './hub/SettingsOverviewPage').then((module) => ({
    default: module.SettingsOverviewPage,
  }))
);

const send = SafeDynamicImport(() =>
  import(/* webpackChunkName: "UnifiedSettings" */ './bundle/SendSettingsPage').then((module) => ({
    default: module.SendSettingsPage,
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
    { path: SEND_PAGE_PATH, roles: canManagePlugins, component: send },
    { path: `${SETTINGS_HUB_ROOT}/:pluginId`, roles: canManagePlugins, component: destination },
    { path: `${SETTINGS_HUB_ROOT}/:pluginId/:pageId`, roles: canManagePlugins, component: destination },
  ];
}
