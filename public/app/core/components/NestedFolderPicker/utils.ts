import { t } from '@grafana/i18n';
import { type ManagerKind } from 'app/features/apiserver/types';
import { type DashboardsTreeItem } from 'app/features/browse-dashboards/types';

type RowIdentity = Pick<DashboardsTreeItem, 'item' | 'sectionPath'>;

/** A folder can be listed more than once in a section and again in the tree, so a row in a section is keyed by its path. */
export function getRowKey({ item, sectionPath }: RowIdentity) {
  return sectionPath ? `${sectionPath}/${item.uid}` : item.uid;
}

/** The section path of the rows listed under this one. */
export function getChildSectionPath(row: RowIdentity) {
  return row.sectionPath ? getRowKey(row) : undefined;
}

export const getRootFolderItem = (): DashboardsTreeItem => ({
  isOpen: true,
  level: 0,
  item: {
    kind: 'folder' as const,
    title: t('browse-dashboards.folder-picker.root-title', 'Dashboards'),
    uid: '',
  },
});

export const getCustomRootFolderItem = ({
  title,
  managedBy,
  managerId,
  uid,
}: {
  title: string;
  managedBy?: ManagerKind;
  managerId?: string;
  uid: string;
}): DashboardsTreeItem => ({
  isOpen: true,
  level: 0,
  item: {
    kind: 'folder' as const,
    title,
    uid,
    managedBy,
    managerId,
  },
});
