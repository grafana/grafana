import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Badge, Checkbox, Icon, IconButton, Text, useStyles2 } from '@grafana/ui';
import { getSvgSize } from '@grafana/ui/internal';
import { Indent } from 'app/core/components/Indent/Indent';

import { resourceKey } from './hooks/useMigrationData';
import { type FolderNode } from './tree';
import { unsupportedKindIcon, unsupportedKindLabel } from './unsupported';

const CHEVRON_SIZE = 'md';
const ICON_SIZE = 'sm';
const INDENT_SPACING = { xs: 1, md: 3 } as const;

interface FolderEntryProps {
  node: FolderNode;
  /** Nesting level; only root entries show the ancestor breadcrumb. */
  depth: number;
  /** UIDs of the expanded folders, shared by the whole tree. */
  expanded: Set<string>;
  selectedFolderUids: Set<string>;
  onToggleExpanded: (uid: string) => void;
  /** For each folder, the folders in its subtree (itself included) that hold resources. */
  subtreeUids: Map<string, string[]>;
  onSetFolderSelected: (uid: string, selected: boolean) => void;
  /**
   * True when a folder above this one is ticked. The migration takes that folder with everything
   * beneath it, so this folder cannot be left out.
   */
  coveredByAncestor?: boolean;
}

/**
 * A folder in the Resources to migrate tree. Only folders can be selected: ticking one selects every
 * resource nested inside, and the resources are shown but cannot be ticked on their own. A folder
 * with no resources of its own is ticked when everything beneath it is. A folder that holds
 * unsupported resources, or sits under one that does, carries a warning but can still be selected;
 * the unsupported resources are not migrated.
 */
export function FolderEntry({
  node,
  depth,
  expanded,
  selectedFolderUids,
  onToggleExpanded,
  subtreeUids,
  onSetFolderSelected,
  coveredByAncestor = false,
}: FolderEntryProps) {
  const styles = useStyles2(getStyles);
  const { row: folder, children } = node;
  const { warning, unsupportedResources } = folder;
  const isExpanded = expanded.has(folder.uid);
  const coveredUids = subtreeUids.get(folder.uid) ?? [];
  // A folder with resources of its own has its own state. A folder that only
  // holds subfolders is ticked when everything beneath it is.
  const isSelected =
    folder.resourceCount > 0
      ? selectedFolderUids.has(folder.uid)
      : coveredUids.length > 0 && coveredUids.every((uid) => selectedFolderUids.has(uid));

  return (
    <>
      <div className={styles.row}>
        <div className={styles.checkboxCell}>
          {coveredUids.length > 0 ? (
            <Checkbox
              value={isSelected}
              disabled={coveredByAncestor}
              onChange={() => onSetFolderSelected(folder.uid, !isSelected)}
              aria-label={t('provisioning.migrate.resources-select-folder', 'Select folder {{folder}}', {
                folder: folder.title,
              })}
            />
          ) : (
            <span className={styles.checkboxSpacer} />
          )}
        </div>
        <Indent level={depth} spacing={INDENT_SPACING} />
        <IconButton
          size={CHEVRON_SIZE}
          className={styles.chevron}
          name={isExpanded ? 'angle-down' : 'angle-right'}
          aria-label={
            isExpanded
              ? t('provisioning.migrate.resources-collapse', 'Collapse {{folder}}', { folder: folder.title })
              : t('provisioning.migrate.resources-expand', 'Expand {{folder}}', { folder: folder.title })
          }
          onClick={() => onToggleExpanded(folder.uid)}
        />
        <div className={styles.iconNameContainer}>
          <Icon size={ICON_SIZE} name={isExpanded ? 'folder-open' : 'folder'} />
          <Text truncate>{folder.title}</Text>
          {node.subtreeCount > 0 && (
            <Text variant="bodySmall" color="secondary" truncate>
              {t('provisioning.migrate.resources-folder-summary', '', {
                count: node.subtreeCount,
                defaultValue_one: '{{count}} resource',
                defaultValue_other: '{{count}} resources',
              })}
            </Text>
          )}
          {depth === 0 && folder.path.length > 0 && (
            <Text variant="bodySmall" color="secondary" truncate>
              {folder.path.join(' / ')}
            </Text>
          )}
          {warning === 'unsupported' && (
            <Badge
              color="orange"
              icon="exclamation-triangle"
              text={t('provisioning.migrate.badge-unsupported', 'Contains unsupported resources')}
            />
          )}
          {warning === 'parent' && (
            <Badge
              color="darkgrey"
              icon="info-circle"
              text={t('provisioning.migrate.badge-parent-unsupported', 'Parent contains unsupported resources')}
            />
          )}
        </div>
      </div>
      {isExpanded && (
        <>
          {children.map((child) => (
            <FolderEntry
              key={child.row.uid}
              node={child}
              depth={depth + 1}
              expanded={expanded}
              selectedFolderUids={selectedFolderUids}
              onToggleExpanded={onToggleExpanded}
              subtreeUids={subtreeUids}
              onSetFolderSelected={onSetFolderSelected}
              coveredByAncestor={coveredByAncestor || (folder.resourceCount > 0 && isSelected)}
            />
          ))}
          {folder.directResources.map((resource) => (
            <div key={`resource-${resourceKey(resource)}`} className={styles.row}>
              <div className={styles.checkboxCell}>
                <span className={styles.checkboxSpacer} />
              </div>
              <Indent level={depth + 1} spacing={INDENT_SPACING} />
              <span className={styles.chevronSpacer} />
              <div className={styles.iconNameContainer}>
                <span className={styles.mutedIcon}>
                  <Icon size={ICON_SIZE} name={resource.kind.icon} />
                </span>
                <Text truncate color="disabled">
                  {resource.title}
                </Text>
              </div>
            </div>
          ))}
          {unsupportedResources?.byKind.map((kind) => (
            <div key={`unsupported-${kind.key}`} className={styles.row}>
              <div className={styles.checkboxCell}>
                <span className={styles.checkboxSpacer} />
              </div>
              <Indent level={depth + 1} spacing={INDENT_SPACING} />
              <span className={styles.chevronSpacer} />
              <div className={styles.iconNameContainer}>
                <span className={styles.mutedIcon}>
                  <Icon size={ICON_SIZE} name={unsupportedKindIcon(kind.key)} />
                </span>
                <Text truncate color="disabled">
                  {unsupportedKindLabel(kind)}
                </Text>
                <Text variant="bodySmall" color="warning">
                  {t('provisioning.migrate.not-supported', 'Not supported')}
                </Text>
              </div>
            </div>
          ))}
        </>
      )}
    </>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  row: css({
    display: 'flex',
    alignItems: 'center',
    height: 36,
    padding: theme.spacing(0, 1),
    gap: theme.spacing(1),
    borderBottom: `1px solid ${theme.colors.border.weak}`,
    '&:hover': {
      backgroundColor: theme.colors.action.hover,
    },
  }),
  checkboxCell: css({
    display: 'flex',
    alignItems: 'center',
  }),
  // Same width as a checkbox so rows without one still line up.
  checkboxSpacer: css({
    paddingLeft: theme.spacing(2),
  }),
  chevron: css({
    marginRight: theme.spacing(1),
    width: getSvgSize(CHEVRON_SIZE),
  }),
  // Same width as the chevron so resource names line up with folder names.
  chevronSpacer: css({
    paddingLeft: `calc(${getSvgSize(CHEVRON_SIZE)}px + ${theme.spacing(1)})`,
  }),
  iconNameContainer: css({
    alignItems: 'center',
    display: 'flex',
    gap: theme.spacing(1),
    overflow: 'hidden',
    minWidth: 0,
  }),
  mutedIcon: css({
    display: 'inline-flex',
    color: theme.colors.text.disabled,
  }),
});
