import { type ResourceCount, type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';
import { CORE_KINDS, findKindByResource } from 'app/core/kinds/coreKinds';
import { ancestorsOf } from 'app/features/browse-dashboards/state/utils';
import { type BrowseDashboardsState } from 'app/features/browse-dashboards/types';
import { type DashboardViewItem } from 'app/features/search/types';

import { type RepoWorkflows } from '../types';

import { isItemManagedByRepository } from './managedResource';
import { getResourceFilterKey } from './treeUtils';

export function getRepositoryResourcesUrl(name: string, { group, resource }: ResourceCount): string {
  const key = getResourceFilterKey(findKindByResource(group, resource), group, resource);
  return `${CORE_KINDS.repository.getRoute(name)}?tab=resources&resource=${key}`;
}

export function getRepositoryOverviewUrl(name: string): string {
  return `${CORE_KINDS.repository.getRoute(name)}/?tab=overview`;
}

export function getRepositoryEditUrl(name: string): string {
  return `${CORE_KINDS.repository.getRoute(name)}/edit`;
}

export function getFileStatusUrl(repositoryName: string, path: string, ref?: string): string {
  const url = `${CORE_KINDS.repository.getRoute(repositoryName)}/file/${path}`;
  return ref === undefined ? url : `${url}?${new URLSearchParams({ ref }).toString()}`;
}

export function getFileHistoryUrl(repositoryName: string, path: string): string {
  return `${CORE_KINDS.repository.getRoute(repositoryName)}/history/${path}`;
}

export function getIsReadOnlyWorkflows(workflows?: RepoWorkflows): boolean {
  // Repository is considered read-only if it has no workflows defined (workflows are required for write operations)
  return workflows?.length === 0;
}

export function getIsReadOnlyRepo(repository: RepositoryView | undefined): boolean {
  if (!repository) {
    return false;
  }

  return getIsReadOnlyWorkflows(repository.workflows);
}

/** The root provisioned folder (managed by ManagerKind.Repo) that holds the item: the item itself when it is that folder. */
export function getItemRootProvisionedFolder(
  item: DashboardViewItem,
  rootItems: DashboardViewItem[],
  childrenByParentUID: BrowseDashboardsState['childrenByParentUID']
): DashboardViewItem | undefined {
  if (isItemManagedByRepository(item) && !item.parentUID && item.kind === 'folder') {
    return item;
  }

  for (const ancestor of ancestorsOf(item, rootItems, childrenByParentUID)) {
    if (isItemManagedByRepository(ancestor) && !ancestor.parentUID) {
      return ancestor;
    }
  }

  return undefined;
}

/**
 * Finds the repository name for an item by traversing up the tree to find the root provisioned folder (managed by ManagerKind.Repo)
 * This should be an edge case where user have multiple provisioned folders and try to managing resources on root folder
 */
export function getItemRepositoryUid(
  item: DashboardViewItem,
  rootItems: DashboardViewItem[],
  childrenByParentUID: BrowseDashboardsState['childrenByParentUID']
): string {
  // For root provisioned folders, the UID is the repository name
  return getItemRootProvisionedFolder(item, rootItems, childrenByParentUID)?.uid ?? 'non_provisioned';
}
