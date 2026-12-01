import { css } from '@emotion/css';
import { useMemo, useState } from 'react';

import { Trans, t } from '@grafana/i18n';
import { Box, EmptyState, LoadingBar, Text, useStyles2 } from '@grafana/ui';
import { type GrafanaPromRuleGroupDTO, PromRuleType } from 'app/types/unified-alerting-dto';

import { FolderListRow } from '../folder-browsing/FolderListRow';
import { RuleListSkeleton } from '../rule-row/RuleListSkeleton';
import { RuleRowList } from '../rule-row/RuleRowList';
import { InlineRequestError } from '../shared/InlineRequestError';
import { PagedFailureAlert } from '../shared/PagedFailureAlert';

import { ConvertGroupDrawer } from './ConvertGroupDrawer';
import { FitToWindowVirtualList } from './FitToWindowVirtualList';
import { LegacyGroupRow } from './LegacyGroupRow';
import {
  type LegacyGroupsListingArg,
  type LegacyGroupsPage,
  splitFolderPath,
  useLegacyGroupsListingInfiniteQuery,
} from './legacyGroupsApi';

// LoadingBar always fills its parent; width only sets its speed.
const LOADING_BAR_WIDTH = 1000;

interface LegacyGroupListProps {
  search: LegacyGroupsListingArg;
}

/** The legacy groups for one search, by folder. Mount it keyed by the search, so its state resets with it. */
export function LegacyGroupList({ search }: LegacyGroupListProps) {
  const styles = useStyles2(getStyles);

  // Kept here, not in the rows: the virtual list unmounts rows that scroll out of view.
  const [expanded, setExpanded] = useState<OpenGroupsByFolder>(new Map());

  // Here rather than in the row: a row scrolled out of the virtual window unmounts.
  const [converting, setConverting] = useState<{ group: GrafanaPromRuleGroupDTO; folderPath: string[] }>();
  const [createdFolders, setCreatedFolders] = useState<Record<string, string>>({});

  // currentData, not data: data still holds the previous search's result while a new one loads.
  const { currentData, isFetching, isError, error, hasNextPage, isFetchingNextPage, fetchNextPage, refetch } =
    useLegacyGroupsListingInfiniteQuery(search);

  const folders = useMemo(() => groupByFolder(currentData?.pages ?? []), [currentData]);
  const rows = useMemo(() => toListRows(folders, expanded), [folders, expanded]);

  const reloading = isFetching && !isFetchingNextPage && Boolean(currentData);
  const loadMore = hasNextPage && !isFetching && !isError ? fetchNextPage : undefined;

  const toggleFolder = (folderUid: string) => {
    setExpanded((prev) => {
      const updated = new Map(prev);
      if (!updated.delete(folderUid)) {
        updated.set(folderUid, new Set());
      }
      return updated;
    });
  };

  const toggleGroup = (folderUid: string, groupName: string) => {
    setExpanded((prev) => {
      const groups = new Set(prev.get(folderUid));
      if (!groups.delete(groupName)) {
        groups.add(groupName);
      }
      return new Map(prev).set(folderUid, groups);
    });
  };

  const onDrawerClose = (groupChanged: boolean) => {
    setConverting(undefined);
    if (groupChanged) {
      void refetch();
    }
  };

  if (!currentData) {
    return isError ? (
      <InlineRequestError
        title={t('alerting.gma-rule-list.legacy-groups.groups-error', 'Failed to load groups')}
        error={error}
        onRetry={() => void refetch()}
      />
    ) : (
      <RuleListSkeleton />
    );
  }

  return (
    <>
      {folders.length === 0 && !hasNextPage ? (
        <EmptyResult search={search} />
      ) : (
        <div className={styles.listArea}>
          {reloading && (
            <div className={styles.loadingBar}>
              <LoadingBar width={LOADING_BAR_WIDTH} />
            </div>
          )}
          <FitToWindowVirtualList
            items={rows}
            getKey={(row) => row.key}
            renderItem={(row) => (
              <ListRowContent
                row={row}
                onToggleFolder={toggleFolder}
                onToggleGroup={toggleGroup}
                onConvert={setConverting}
              />
            )}
            onEndReached={loadMore}
            aria-label={t('alerting.gma-rule-list.legacy-groups.list-label', 'Legacy evaluation groups by folder')}
            footer={
              <>
                {isFetchingNextPage && <RuleListSkeleton />}
                {isError && <PagedFailureAlert failure={{ kind: 'load-more', error }} onRetry={() => void refetch()} />}
              </>
            }
          />
        </div>
      )}
      {converting && (
        <ConvertGroupDrawer
          group={converting.group}
          folderPath={converting.folderPath}
          createdFolderUid={createdFolders[groupKey(converting.group)]}
          onFolderCreated={(uid) => setCreatedFolders((prev) => ({ ...prev, [groupKey(converting.group)]: uid }))}
          onClose={onDrawerClose}
        />
      )}
    </>
  );
}

type FolderUid = string;
type GroupName = string;
/** A folder in the map is open; its set holds the names of its open groups. */
type OpenGroupsByFolder = Map<FolderUid, Set<GroupName>>;

interface LegacyGroupsFolder {
  uid: string;
  /** Titles from the outermost folder down to this one. */
  path: string[];
  groups: GrafanaPromRuleGroupDTO[];
}

type ListRow =
  | { kind: 'folder'; key: string; folder: LegacyGroupsFolder; open: boolean }
  | { kind: 'group'; key: string; folder: LegacyGroupsFolder; group: GrafanaPromRuleGroupDTO; open: boolean };

interface ListRowContentProps {
  row: ListRow;
  onToggleFolder: (folderUid: string) => void;
  onToggleGroup: (folderUid: string, groupName: string) => void;
  onConvert: (target: { group: GrafanaPromRuleGroupDTO; folderPath: string[] }) => void;
}

function ListRowContent({ row, onToggleFolder, onToggleGroup, onConvert }: ListRowContentProps) {
  if (row.kind === 'group') {
    return (
      <Box paddingLeft={2.5}>
        <RuleRowList>
          <LegacyGroupRow
            group={row.group}
            showRules={row.open}
            onToggle={() => onToggleGroup(row.folder.uid, row.group.name)}
            onConvert={() => onConvert({ group: row.group, folderPath: row.folder.path })}
          />
        </RuleRowList>
      </Box>
    );
  }
  return (
    <RuleRowList>
      <FolderListRow
        folderUid={row.folder.uid}
        title={row.folder.path.at(-1) ?? row.folder.uid}
        parents={row.folder.path.slice(0, -1)}
        count={
          <Text color="secondary" variant="bodySmall">
            {t('alerting.gma-rule-list.legacy-groups.folder-group-count', '', {
              count: row.folder.groups.length,
              defaultValue_one: '{{count}} group',
              defaultValue_other: '{{count}} groups',
            })}
          </Text>
        }
        expanded={row.open}
        onToggle={() => onToggleFolder(row.folder.uid)}
      />
    </RuleRowList>
  );
}

function EmptyResult({ search }: { search: LegacyGroupsListingArg }) {
  if (!search.groupName && !search.folder) {
    return (
      <EmptyState
        variant="completed"
        message={t('alerting.gma-rule-list.legacy-groups.no-groups', 'No legacy groups with alert rules')}
      />
    );
  }
  return (
    <EmptyState variant="not-found" message={t('alerting.gma-rule-list.legacy-groups.no-match', 'No groups match')}>
      {search.groupName && !search.folder && (
        <Trans i18nKey="alerting.gma-rule-list.legacy-groups.no-match-hint">
          Looking for a folder? Use the folder filter.
        </Trans>
      )}
    </EmptyState>
  );
}

/** Folder rows, each followed by its groups when open, so large folders are virtualised too. */
function toListRows(folders: LegacyGroupsFolder[], expanded: OpenGroupsByFolder): ListRow[] {
  return folders.flatMap((folder): ListRow[] => {
    const openGroups = expanded.get(folder.uid);
    const folderRow: ListRow = { kind: 'folder', key: folder.uid, folder, open: Boolean(openGroups) };
    if (!openGroups) {
      return [folderRow];
    }
    const groupRows = folder.groups.map(
      (group): ListRow => ({
        kind: 'group',
        key: `${folder.uid}/${group.name}`,
        folder,
        group,
        open: openGroups.has(group.name),
      })
    );
    return [folderRow, ...groupRows];
  });
}

function groupKey(group: GrafanaPromRuleGroupDTO) {
  return `${group.folderUid}/${group.name}`;
}

/** Folders with at least one alert rule, in API order: by full path with alertingRuleGroupSortByFolderFullpath. */
function groupByFolder(pages: LegacyGroupsPage[]): LegacyGroupsFolder[] {
  const byUid = new Map<string, LegacyGroupsFolder>();
  for (const group of pages.flatMap((page) => page.groups)) {
    if (!group.rules.some((rule) => rule.type !== PromRuleType.Recording)) {
      continue;
    }
    let folder = byUid.get(group.folderUid);
    if (!folder) {
      folder = { uid: group.folderUid, path: splitFolderPath(group.file), groups: [] };
      byUid.set(group.folderUid, folder);
    }
    folder.groups.push(group);
  }
  return [...byUid.values()];
}

const getStyles = () => ({
  listArea: css({
    position: 'relative',
  }),
  // Over the list, so showing it moves nothing.
  loadingBar: css({
    position: 'absolute',
    top: 0,
    left: 0,
    right: 0,
    zIndex: 1,
  }),
});
