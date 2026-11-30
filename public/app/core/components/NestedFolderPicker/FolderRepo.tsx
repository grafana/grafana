import { memo } from 'react';

import { ManagedItemBadge } from 'app/features/provisioning/components/ManagedItemBadge';
import { ensureFolderPathTrailingSlash } from 'app/features/provisioning/components/utils/path';
import { type ManagedResourceItem } from 'app/features/provisioning/utils/managedResource';

export interface Props {
  folder?: ManagedResourceItem;
  /** When true, a menu button next to the badge exposes repository actions (source folder, repository admin). Opt-in so the folder picker dropdown stays non-interactive. */
  enableRepositoryLink?: boolean;
  /** The folder's path within its repository (`grafana.app/sourcePath`); with `enableRepositoryLink`, the menu links to it. */
  sourcePath?: string;
  /** Whether the current user could edit this folder. Only users who could otherwise edit get the read-only variant; the managed badge is shown to everyone. */
  canEdit?: boolean;
}

/** The managed badge of a folder; see {@link ManagedItemBadge}. */
export const FolderRepo = memo(function FolderRepo({
  folder,
  enableRepositoryLink = false,
  sourcePath,
  canEdit = false,
}: Props) {
  return (
    <ManagedItemBadge
      item={folder}
      canEdit={canEdit}
      enableRepositoryLink={enableRepositoryLink}
      // Trailing slash marks the path as a directory, so the source link points at the
      // provider's tree view instead of a blob view.
      sourcePath={sourcePath ? ensureFolderPathTrailingSlash(sourcePath) : undefined}
    />
  );
});
