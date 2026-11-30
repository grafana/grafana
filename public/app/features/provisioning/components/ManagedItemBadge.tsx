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
  /** A folder DTO or search hit; nothing is rendered when it has no manager. */
  item?: ManagedResourceItem;
  /** Whether the current user could edit the item. Only users who could otherwise edit get the read-only variant; the managed badge is shown to everyone. */
  canEdit?: boolean;
  /** When true, a repository-managed item gets a menu with its repository actions (source, repository admin). */
  enableRepositoryLink?: boolean;
  /** The item's path within its repository (`grafana.app/sourcePath`); with `enableRepositoryLink`, the menu links to it. */
  sourcePath?: string;
}

/**
 * Managed badge for a flattened list item (folder DTO, search hit). A repository-managed item
 * resolves its repository; a plugin-managed folder is read-only unless the plugin allows edits.
 * Anything else gets no badge.
 */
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
  // The item's manager id names the repository directly, so no resource has to be fetched per row.
  // Items from the legacy APIs carry no id: `includeInstance` keeps the settings lookup alive for
  // them so instance-managed setups still hide the badge, and they fall back to the generic badge.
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
