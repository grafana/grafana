import { ManagerKind } from 'app/features/apiserver/types';

import { RepoViewStatus, useGetResourceRepositoryView } from '../hooks/useGetResourceRepositoryView';
import {
  isItemManaged,
  isItemManagedByRepository,
  isPluginManagedFolder,
  isPluginManagedFolderReadOnly,
  type ManagedResourceItem,
} from '../utils/managedResource';

import { ManagedResourceBadge } from './ManagedResourceBadge';

interface ManagedItemBadgeProps {
  item?: ManagedResourceItem;
  /** Only users who could otherwise edit need the lock indicator. */
  canEdit?: boolean;
  /** Folder pickers keep the badge non-interactive unless they opt into the menu. */
  enableRepositoryLink?: boolean;
  sourcePath?: string;
}

export function ManagedItemBadge({
  item,
  canEdit = false,
  enableRepositoryLink = false,
  sourcePath,
}: ManagedItemBadgeProps) {
  if (!isItemManaged(item)) {
    return null;
  }

  if (isItemManagedByRepository(item)) {
    return (
      <RepositoryItemBadge
        managerId={item?.managerId}
        canEdit={canEdit}
        enableRepositoryLink={enableRepositoryLink}
        sourcePath={sourcePath}
      />
    );
  }

  if (isPluginManagedFolder(item)) {
    return (
      <ManagedResourceBadge
        managerKind={ManagerKind.Plugin}
        name={item?.managerId}
        isReadOnly={canEdit && isPluginManagedFolderReadOnly(item)}
      />
    );
  }

  return null;
}

interface RepositoryItemBadgeProps {
  managerId?: string;
  canEdit: boolean;
  enableRepositoryLink: boolean;
  sourcePath?: string;
}

function RepositoryItemBadge({ managerId, canEdit, enableRepositoryLink, sourcePath }: RepositoryItemBadgeProps) {
  // The item's manager id names the repository directly, so no folder resource has to be fetched
  // per row. Items from the legacy folder APIs carry no id: `includeInstance` keeps the settings
  // lookup alive for them so instance-managed setups still hide the badge, and they fall back to
  // the generic repository badge.
  const { isReadOnlyRepo, repository, status, isInstanceManaged } = useGetResourceRepositoryView({
    name: managerId,
    includeInstance: true,
  });

  if (isInstanceManaged) {
    return null;
  }

  return (
    <ManagedResourceBadge
      managerKind={ManagerKind.Repo}
      name={repository?.title || repository?.name}
      isOrphaned={status === RepoViewStatus.Orphaned}
      isReadOnly={canEdit && isReadOnlyRepo}
      repositoryName={enableRepositoryLink ? repository?.name : undefined}
      sourcePath={enableRepositoryLink ? sourcePath : undefined}
    />
  );
}
