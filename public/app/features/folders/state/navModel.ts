import { type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { config } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { getVirtualFolder } from 'app/api/clients/folder/v1beta1/virtualFolders';
import { contextSrv } from 'app/core/services/context_srv';
import { getNavSubTitle } from 'app/core/utils/navBarItem-translations';
import { isItemManagedByRepository } from 'app/features/provisioning/utils/managedResource';
import { AccessControlAction } from 'app/types/accessControl';
import { type FolderDTO, type FolderParent } from 'app/types/folders';

export const FOLDER_ID = 'manage-folder';

export const getDashboardsTabID = (folderUID: string) => `folder-dashboards-${folderUID}`;
export const getLibraryPanelsTabID = (folderUID: string) => `folder-library-panels-${folderUID}`;
export const getAlertingTabID = (folderUID: string) => `folder-alerting-${folderUID}`;
export const getVariablesTabID = (folderUID: string) => `folder-variables-${folderUID}`;
export const getDashboardPreferencesTabID = (folderUID: string) => `folder-dashboard-preferences-${folderUID}`;

const isProvisionedFolder = (folder: FolderDTO | FolderParent) =>
  'managedBy' in folder && isItemManagedByRepository(folder);

/** Whether a folder can have the Dashboard preferences tab, flag aside. */
export function canHaveDashboardPreferences(folder: FolderDTO | FolderParent): boolean {
  // The root and Shared with me folders aren't stored folders, so they have no folder tier.
  return !isProvisionedFolder(folder) && !getVirtualFolder(folder.uid);
}

export function buildNavModel(
  folder: FolderDTO | FolderParent,
  parentsArg?: FolderParent[],
  counts?: { panels: number; rules: number; variables: number }
): NavModelItem {
  const parents = parentsArg ?? ('parents' in folder ? folder.parents : undefined);
  const isProvisioned = isProvisionedFolder(folder);

  const model: NavModelItem = {
    icon: 'folder',
    id: FOLDER_ID,
    subTitle: getNavSubTitle('manage-folder'),
    url: folder.url,
    text: folder.title,
    children: [
      {
        active: false,
        icon: 'apps',
        id: getDashboardsTabID(folder.uid),
        text: t('browse-dashboards.manage-folder-nav.dashboards', 'Dashboards'),
        url: folder.url,
      },
    ],
  };

  if (parents && parents.length > 0) {
    const parent = parents[parents.length - 1];
    const remainingParents = parents.slice(0, parents.length - 1);
    model.parentItem = buildNavModel(parent, remainingParents);
  }

  if (!isProvisioned) {
    model.children!.push({
      active: false,
      icon: 'library-panel',
      id: getLibraryPanelsTabID(folder.uid),
      text: t('browse-dashboards.manage-folder-nav.panels', 'Panels'),
      url: `${folder.url}/library-panels`,
      tabCounter: counts ? counts.panels : undefined,
    });
  }

  if (
    !isProvisioned &&
    contextSrv.hasPermission(AccessControlAction.AlertingRuleRead) &&
    config.unifiedAlertingEnabled
  ) {
    model.children!.push({
      active: false,
      icon: 'bell',
      id: getAlertingTabID(folder.uid),
      text: t('browse-dashboards.manage-folder-nav.alert-rules', 'Alert rules'),
      url: `${folder.url}/alerting`,
      tabCounter: counts ? counts.rules : undefined,
    });
  }

  if (!isProvisioned && getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaDashboardGlobalVariables, true)) {
    model.children!.push({
      active: false,
      icon: 'gf-variable',
      id: getVariablesTabID(folder.uid),
      text: t('browse-dashboards.manage-folder-nav.variables', 'Variables'),
      url: `${folder.url}/variables`,
      tabCounter: counts ? counts.variables : undefined,
    });
  }

  if (
    canHaveDashboardPreferences(folder) &&
    getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaDashboardPreferences, false)
  ) {
    model.children!.push({
      active: false,
      icon: 'sliders-v-alt',
      id: getDashboardPreferencesTabID(folder.uid),
      text: t('browse-dashboards.manage-folder-nav.dashboard-preferences', 'Dashboard preferences'),
      url: `${folder.url}/dashboard-preferences`,
    });
  }

  return model;
}
