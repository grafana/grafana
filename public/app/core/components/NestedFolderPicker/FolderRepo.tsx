import { memo } from 'react';

import { ManagerKind } from 'app/features/apiserver/types';
import { ManagedResourceBadge } from 'app/features/provisioning/components/ManagedResourceBadge';
import { ensureFolderPathTrailingSlash } from 'app/features/provisioning/components/utils/path';
import {
  RepoViewStatus,
  useGetResourceRepositoryView,
} from 'app/features/provisioning/hooks/useGetResourceRepositoryView';
import {
  isItemManagedByRepository,
  isPluginManagedFolderReadOnly,
  isTopPluginManagedFolder,
  type ManagedResourceItem,
} from 'app/features/provisioning/utils/managedResource';

export interface Props {
  folder?: ManagedResourceItem & { kind: string };
  /** The folder's parent in a tree: a plugin's badge only shows on its topmost folder. */
  parent?: ManagedResourceItem;
  /** When true, a menu button next to the badge exposes repository actions (source folder, repository admin). Opt-in so the folder picker dropdown stays non-interactive. */
  enableRepositoryLink?: boolean;
  /** The folder's path within its repository (`grafana.app/sourcePath`); with `enableRepositoryLink`, the menu links to it. */
  sourcePath?: string;
  /** Whether the current user could edit this folder. Only users who could otherwise edit get the read-only variant; the managed badge is shown to everyone. */
  canEdit?: boolean;
  /** Whether a plugin that doesn't allow edits gets the read-only variant. Off in the folder picker, where that doesn't restrict saving into the folder. */
  showPluginLock?: boolean;
}

export const FolderRepo = memo(function FolderRepo({
  folder,
  parent,
  enableRepositoryLink = false,
  sourcePath,
  canEdit = false,
  showPluginLock = true,
}: Props) {
  const showBadge = isItemManagedByRepository(folder);
  // The item's manager id names the repository directly, so no folder resource has to be fetched
  // per row. Items from the legacy folder APIs carry no id: `includeInstance` keeps the settings
  // lookup alive for them so instance-managed setups still hide the badge, and they fall back to
  // the generic repository badge.
  const { isReadOnlyRepo, repository, status, isInstanceManaged } = useGetResourceRepositoryView({
    name: showBadge ? folder?.managerId : undefined,
    includeInstance: showBadge,
  });

  if (isTopPluginManagedFolder(folder, parent)) {
    return (
      <ManagedResourceBadge
        managerKind={ManagerKind.Plugin}
        name={folder?.managerId}
        isReadOnly={showPluginLock && canEdit && isPluginManagedFolderReadOnly(folder)}
      />
    );
  }

  if (!showBadge || isInstanceManaged) {
    return null;
  }

  return (
    <ManagedResourceBadge
      managerKind={ManagerKind.Repo}
      name={repository?.title || repository?.name}
      isOrphaned={status === RepoViewStatus.Orphaned}
      isReadOnly={canEdit && isReadOnlyRepo}
      repositoryName={enableRepositoryLink ? repository?.name : undefined}
      // Trailing slash marks the path as a directory, so the source link points at the
      // provider's tree view instead of a blob view.
      sourcePath={enableRepositoryLink && sourcePath ? ensureFolderPathTrailingSlash(sourcePath) : undefined}
    />
  );
});
