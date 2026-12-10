import { css } from '@emotion/css';
import { useCallback, useId, useMemo, useState } from 'react';

import { textUtil, type GrafanaTheme2 } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import {
  type CellProps,
  type Column,
  type ComboboxOption,
  FilterInput,
  Icon,
  IconButton,
  InteractiveTable,
  Link,
  LinkButton,
  MultiCombobox,
  Spinner,
  Stack,
  Tooltip,
  useStyles2,
} from '@grafana/ui';
import {
  type Repository,
  useGetRepositoryFilesQuery,
  useGetRepositoryResourcesQuery,
} from 'app/api/clients/provisioning/v0alpha1';
import { useQueryParams } from 'app/core/hooks/useQueryParams';
import { findKindByResource, useKinds } from 'app/core/kinds/coreKinds';

import { type FlatTreeItem, type TreeItem } from '../types';
import { getRepoFileUrl, getRepoHrefForProvider } from '../utils/git';
import {
  buildTree,
  filterByStatusAndResources,
  filterTree,
  flattenTree,
  getIconName,
  getResourceFilterKey,
  getStatusCategory,
  getTypeLabel,
  type StatusCategory,
  mergeFilesAndResources,
} from '../utils/treeUtils';

interface ResourceTreeViewProps {
  repo: Repository;
}

type TreeCell<T extends keyof FlatTreeItem = keyof FlatTreeItem> = CellProps<FlatTreeItem, FlatTreeItem[T]>;

function getGrafanaLink(item: TreeItem) {
  const route = item.resourceName && item.kind?.getRoute?.(item.resourceName, item.resourceTitle);
  return route ? textUtil.sanitizeUrl(route) : undefined;
}

export function ResourceTreeView({ repo }: ResourceTreeViewProps) {
  const styles = useStyles2(getStyles);
  const name = repo.metadata?.name ?? '';

  const filesQuery = useGetRepositoryFilesQuery({ name });
  const resourcesQuery = useGetRepositoryResourcesQuery({ name });

  const [searchQuery, setSearchQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<StatusCategory[]>([]);
  const statusFilterLabelId = useId();
  const [queryParams, updateQueryParams] = useQueryParams();
  const resourceFilter = useMemo(() => [queryParams['resource'] ?? []].flat().map(String), [queryParams]);
  const resourceFilterLabelId = useId();
  // Folder paths that are currently unfolded. Only the repository root (empty path) starts unfolded.
  const [expandedPaths, setExpandedPaths] = useState<Set<string>>(new Set(['']));
  const kinds = useKinds();

  const isLoading = filesQuery.isLoading || resourcesQuery.isLoading;

  const statusFilterOptions: Array<ComboboxOption<StatusCategory>> = useMemo(
    () => [
      { label: t('provisioning.resource-tree.status-filter-synced', 'Synced'), value: 'synced' },
      { label: t('provisioning.resource-tree.status-filter-pending', 'Not in sync'), value: 'pending' },
      { label: t('provisioning.resource-tree.status-filter-warning', 'Warnings'), value: 'warning' },
    ],
    []
  );

  const resourceFilterOptions: Array<ComboboxOption<string>> = useMemo(() => {
    const options = resourcesQuery.data?.items?.map(({ group, resource }) => {
      const kind = findKindByResource(group, resource, kinds);
      const value = getResourceFilterKey(kind, group, resource);
      return { label: kind?.getPluralLabel() ?? resource, description: value, value };
    });
    return Array.from(new Map(options?.map((option) => [option.value, option])).values());
  }, [resourcesQuery.data?.items, kinds]);

  const tree = useMemo(() => {
    const files = filesQuery.data?.items ?? [];
    const resources = resourcesQuery.data?.items ?? [];

    const merged = mergeFilesAndResources(files, resources, kinds);
    const built = buildTree(merged, kinds);

    // Filter by status before search: status filtering relies on the aggregate folder statuses
    // computed by buildTree, which filterTree would leave stale after pruning hidden children.
    const filtered = filterByStatusAndResources(built, statusFilter, resourceFilter);

    return searchQuery ? filterTree(filtered, searchQuery) : filtered;
  }, [filesQuery.data?.items, resourcesQuery.data?.items, searchQuery, statusFilter, resourceFilter, kinds]);

  // A search or a filter narrows the tree, so ignore the folded state while any is
  // active to keep every matching item visible instead of hidden inside a collapsed folder.
  const isFiltering = !!searchQuery || statusFilter.length > 0 || resourceFilter.length > 0;
  const flatItems = useMemo(
    () => flattenTree(tree, isFiltering ? undefined : expandedPaths),
    [tree, expandedPaths, isFiltering]
  );

  const handleToggleExpand = useCallback((path: string) => {
    setExpandedPaths((prev) => {
      const next = new Set(prev);
      if (next.has(path)) {
        next.delete(path);
      } else {
        next.add(path);
      }
      return next;
    });
  }, []);

  const columns: Array<Column<FlatTreeItem>> = useMemo(
    () => [
      {
        id: 'title',
        header: t('provisioning.resource-tree.header-title', 'Title'),
        cell: ({ row: { original } }: TreeCell) => {
          const { item, level, isExpandable, isExpanded } = original;
          const iconName = getIconName(item);
          const link = getGrafanaLink(item);
          // Label the fold toggle by the item's own title so screen readers announce which
          // folder is being expanded/collapsed without needing a separate translated string.
          // Encode the path so ids stay whitespace-free — aria-labelledby is a space-separated
          // list, and folder paths may contain spaces.
          const titleId = `resource-tree-item-${encodeURIComponent(item.path)}`;

          return (
            <div className={styles.titleCell} style={{ paddingLeft: level * 24 }}>
              {isExpandable ? (
                <IconButton
                  name={isExpanded ? 'angle-down' : 'angle-right'}
                  size="sm"
                  onClick={() => handleToggleExpand(item.path)}
                  // A search or filter forces every folder open, so the toggle can't
                  // change what's shown.
                  disabled={isFiltering}
                  aria-expanded={isExpanded}
                  aria-labelledby={titleId}
                />
              ) : (
                <span className={styles.expandSpacer} />
              )}
              <Icon name={iconName} className={styles.icon} />
              {link ? (
                <Link id={titleId} href={link}>
                  {item.title}
                </Link>
              ) : (
                <span id={titleId}>{item.title}</span>
              )}
            </div>
          );
        },
      },
      {
        id: 'type',
        header: t('provisioning.resource-tree.header-type', 'Type'),
        cell: ({ row: { original } }: TreeCell) => {
          return <span>{getTypeLabel(original.item)}</span>;
        },
      },
      {
        id: 'status',
        header: t('provisioning.resource-tree.header-status', 'Status'),
        cell: ({ row: { original } }: TreeCell) => {
          const category = getStatusCategory(original.item);
          if (category === 'warning') {
            return (
              <Tooltip
                content={t('provisioning.resource-tree.missing-folder-metadata', 'Missing folder metadata file')}
              >
                <Icon
                  name="exclamation-triangle"
                  className={styles.warningIcon}
                  aria-label={t('provisioning.resource-tree.missing-folder-metadata', 'Missing folder metadata file')}
                />
              </Tooltip>
            );
          }
          if (!category) {
            return null;
          }
          return (
            <Icon
              name={category === 'synced' ? 'check-circle' : 'sync'}
              className={category === 'synced' ? styles.syncedIcon : undefined}
              title={
                category === 'synced'
                  ? t('provisioning.resource-tree.status-synced', 'Synced')
                  : t('provisioning.resource-tree.status-pending', 'Pending')
              }
            />
          );
        },
      },
      {
        id: 'hash',
        header: t('provisioning.resource-tree.header-hash', 'Hash'),
        cell: ({ row: { original } }: TreeCell) => {
          const { hash } = original.item;
          if (!hash) {
            return null;
          }
          return (
            <span title={hash} className={styles.hash}>
              {hash.substring(0, 7)}
            </span>
          );
        },
      },
      {
        id: 'actions',
        header: '',
        cell: ({ row: { original } }: TreeCell) => {
          const { item } = original;
          const isDotKeepFile = item.path.endsWith('.keep') || item.path.endsWith('.gitkeep');
          if (isDotKeepFile) {
            return null;
          }

          const viewLink = getGrafanaLink(item);
          let sourceLink: string | undefined = undefined;
          if (!item.path) {
            const repoHref = getRepoHrefForProvider(repo.spec);
            sourceLink = repoHref ? textUtil.sanitizeUrl(repoHref) : undefined;
          } else if (item.hasFile && repo.spec?.type) {
            const spec = repo.spec;
            const config = spec.github || spec.githubEnterprise || spec.gitlab || spec.bitbucket;
            if (config) {
              const rawSourceLink = getRepoFileUrl({
                repoType: spec.type,
                url: config.url,
                branch: config.branch,
                filePath: item.metadataPath ?? item.path,
                pathPrefix: config.path,
              });
              sourceLink = rawSourceLink ? textUtil.sanitizeUrl(rawSourceLink) : undefined;
            }
          }

          return (
            <Stack direction="row" gap={1}>
              <LinkButton href={viewLink} size="sm" variant="secondary" disabled={!viewLink}>
                <Trans i18nKey="provisioning.resource-tree.view">View</Trans>
              </LinkButton>
              <LinkButton href={sourceLink} size="sm" variant="secondary" target="_blank" disabled={!sourceLink}>
                <Trans i18nKey="provisioning.resource-tree.source">Source</Trans>
              </LinkButton>
            </Stack>
          );
        },
      },
    ],
    [handleToggleExpand, isFiltering, repo.spec, styles]
  );

  if (isLoading) {
    return (
      <Stack justifyContent="center" alignItems="center">
        <Spinner />
      </Stack>
    );
  }

  return (
    <Stack direction="column" gap={2}>
      <Stack direction="row" gap={2} alignItems="flex-start">
        <div className={styles.searchInput}>
          <FilterInput
            placeholder={t('provisioning.resource-tree.search-placeholder', 'Search by path or title')}
            autoFocus={true}
            value={searchQuery}
            onChange={setSearchQuery}
          />
        </div>
        {/* MultiCombobox forwards aria-labelledby (not aria-label), so label it via a hidden element. */}
        <span id={statusFilterLabelId} className="sr-only">
          {t('provisioning.resource-tree.status-filter-aria-label', 'Filter by status')}
        </span>
        <MultiCombobox
          prefixIcon="filter"
          options={statusFilterOptions}
          value={statusFilter}
          onChange={(options) => setStatusFilter(options.map((option) => option.value))}
          isClearable
          width={30}
          placeholder={t('provisioning.resource-tree.status-filter-placeholder', 'Filter by status')}
          aria-labelledby={statusFilterLabelId}
        />
        <span id={resourceFilterLabelId} className="sr-only">
          {t('provisioning.resource-tree.resource-filter-aria-label', 'Filter by resource type')}
        </span>
        <MultiCombobox
          prefixIcon="filter"
          options={resourceFilterOptions}
          value={resourceFilter}
          onChange={(options) => updateQueryParams({ resource: options.map((option) => option.value) }, true)}
          isClearable
          width={30}
          placeholder={t('provisioning.resource-tree.resource-filter-placeholder', 'Filter by resource type')}
          aria-labelledby={resourceFilterLabelId}
        />
      </Stack>
      <InteractiveTable
        columns={columns}
        data={flatItems}
        pageSize={25}
        // Folding rows or clearing a search can shrink the list below the current page; reset to
        // the first page so users aren't stranded on a now-empty page.
        autoResetPage={true}
        getRowId={(item: FlatTreeItem) => item.item.path}
      />
    </Stack>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  searchInput: css({
    flexGrow: 1,
  }),
  titleCell: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(1),
  }),
  // Keeps rows without a fold control aligned with the chevron on foldable rows.
  expandSpacer: css({
    display: 'inline-block',
    width: theme.spacing(2),
    flexShrink: 0,
  }),
  icon: css({
    color: theme.colors.text.secondary,
    flexShrink: 0,
  }),
  hash: css({
    fontFamily: theme.typography.fontFamilyMonospace,
    fontSize: theme.typography.bodySmall.fontSize,
    color: theme.colors.text.secondary,
  }),
  syncedIcon: css({
    color: theme.colors.success.text,
  }),
  warningIcon: css({
    color: theme.colors.warning.text,
  }),
});
