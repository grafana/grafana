import { css, cx } from '@emotion/css';
import { useVirtualizer } from '@tanstack/react-virtual';
import { useCallback, useMemo, useRef, useState } from 'react';
import { useMeasure } from 'react-use';

import { type DataQueryError, type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { Trans, t } from '@grafana/i18n';
import { type SceneQueryRunner } from '@grafana/scenes';
import {
  Alert,
  Box,
  Button,
  EmptyState,
  LoadingBar,
  ScrollContainer,
  Stack,
  Text,
  useSplitter,
  useStyles2,
} from '@grafana/ui';

import { WorkbenchProvider } from './WorkbenchContext';
import { type ExpansionState, type FlatRow, flattenWorkbenchRows } from './flattenWorkbenchRows';
import { AlertRuleRow } from './rows/AlertRuleRow';
import { FolderGroupRow } from './rows/FolderGroupRow';
import { GroupRow } from './rows/GroupRow';
import { InstanceRow } from './rows/InstanceRow';
import {
  AlertRuleInstancesLoader,
  GenericRowSkeleton,
  NoInstancesRow,
  type RuleInstances,
} from './scene/AlertRuleInstances';
import { SummaryChartReact } from './scene/SummaryChart';
import { LabelsColumn } from './scene/filters/LabelsColumn';
import { type Domain, type Filter, type WorkbenchRow } from './types';

type WorkbenchProps = {
  domain: Domain;
  data: WorkbenchRow[];
  groupBy?: string[];
  filterBy?: Filter[];
  queryRunner: SceneQueryRunner;
  isInitialLoading?: boolean;
  isRefreshing?: boolean;
  hasActiveFilters?: boolean;
  error?: DataQueryError;
};

const initialSize = 2 / 3;

const ROW_ESTIMATE_HEIGHT = 40;
// Kept small because every overscanned row mounts its own chart.
const OVERSCAN = 3;

const INITIAL_EXPANSION: ExpansionState = { mode: 'default', groups: new Map(), openRules: new Set() };

function renderFlatRow(
  row: FlatRow,
  leftColumnWidth: number,
  enableFolderMeta: boolean,
  onToggle: () => void
): React.ReactElement {
  switch (row.type) {
    case 'group':
      return row.row.metadata.label === 'grafana_folder' ? (
        <FolderGroupRow
          row={row.row}
          leftColumnWidth={leftColumnWidth}
          depth={row.depth}
          isOpen={row.isOpen}
          onToggle={onToggle}
        />
      ) : (
        <GroupRow
          row={row.row}
          leftColumnWidth={leftColumnWidth}
          depth={row.depth}
          isOpen={row.isOpen}
          onToggle={onToggle}
        />
      );
    case 'alertRule':
      return (
        <AlertRuleRow
          row={row.row}
          leftColumnWidth={leftColumnWidth}
          depth={row.depth}
          enableFolderMeta={enableFolderMeta}
          isOpen={row.isOpen}
          onToggle={onToggle}
        />
      );
    case 'instance':
      return (
        <InstanceRow
          instance={row.instance}
          commonLabels={row.commonLabels}
          leftColumnWidth={leftColumnWidth}
          ruleUID={row.ruleUID}
          depth={row.depth}
        />
      );
    case 'instancesLoading':
      return <GenericRowSkeleton width={leftColumnWidth} depth={row.depth} />;
    case 'noInstances':
      return <NoInstancesRow width={leftColumnWidth} ruleUID={row.ruleUID} depth={row.depth} />;
  }
}

interface WorkbenchRowListProps {
  rows: FlatRow[];
  scrollRef: React.RefObject<HTMLDivElement | null>;
  leftColumnWidth: number;
  enableFolderMeta: boolean;
  onToggleRow: (row: FlatRow) => void;
}

/** Owns the virtualizer so that scrolling re-renders only the rows, not the splitter and toolbar around them. */
function WorkbenchRowList({ rows, scrollRef, leftColumnWidth, enableFolderMeta, onToggleRow }: WorkbenchRowListProps) {
  const styles = useStyles2(getStyles);
  // The virtualizer rebuilds the measurements of every row when getItemKey changes, so it must only change with the rows.
  const getItemKey = useCallback((index: number) => rows[index]?.key ?? index, [rows]);
  const virtualizer = useVirtualizer({
    count: rows.length,
    getItemKey,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_ESTIMATE_HEIGHT,
    overscan: OVERSCAN,
  });

  return (
    <div className={styles.virtualList} style={{ height: virtualizer.getTotalSize() }}>
      {virtualizer.getVirtualItems().map((virtualItem) => {
        const row = rows[virtualItem.index];
        return (
          <div
            key={virtualItem.key}
            ref={virtualizer.measureElement}
            data-index={virtualItem.index}
            className={styles.virtualRow}
            style={{ transform: `translateY(${virtualItem.start}px)` }}
          >
            {row && renderFlatRow(row, leftColumnWidth, enableFolderMeta, () => onToggleRow(row))}
          </div>
        );
      })}
    </div>
  );
}

function toggleRow(expansion: ExpansionState, row: FlatRow): ExpansionState {
  if (row.type === 'group') {
    return { ...expansion, groups: new Map(expansion.groups).set(row.key, !row.isOpen) };
  }
  const openRules = new Set(expansion.openRules);
  if (openRules.has(row.key)) {
    openRules.delete(row.key);
  } else {
    openRules.add(row.key);
  }
  return { ...expansion, openRules };
}

function WorkbenchEmptyState({ hasActiveFilters }: { hasActiveFilters: boolean }) {
  return (
    <Box display="flex" grow={1} alignItems="center" justifyContent="center" minHeight="400px">
      <EmptyState
        variant="not-found"
        message={hasActiveFilters ? 'No matching instances found' : 'No firing or pending instances'}
      >
        {hasActiveFilters ? (
          <Trans i18nKey="alerting.triage.no-matching-instances-with-filters">
            No alert instances match your current set of filters for the selected time range.
          </Trans>
        ) : (
          <Trans i18nKey="alerting.triage.no-firing-or-pending-instances">
            You have no alert instances in a firing or pending state for the selected time range.
          </Trans>
        )}
      </EmptyState>
    </Box>
  );
}

function WorkbenchQueryError({ error }: { error: DataQueryError }) {
  // Not having the "query" permission on the data source holding alert state history is by far the
  // most common way this query fails, and the message the API returns for it doesn't say how to fix it.
  const isPermissionError = error.status === 403;

  return (
    <Box display="flex" grow={1} alignItems="center" justifyContent="center" minHeight="400px">
      <Alert severity="error" title={t('alerting.triage.query-error-title', 'Unable to load alert instances')}>
        <Stack direction="column" gap={1}>
          {isPermissionError ? (
            <Trans i18nKey="alerting.triage.query-error-forbidden">
              This page reads alert state history from a Prometheus data source, and you do not have permission to query
              it. Ask an administrator to grant you the query permission for that data source.
            </Trans>
          ) : (
            <Trans i18nKey="alerting.triage.query-error-generic">
              The query for alert instances failed, so we cannot tell which alerts are firing or pending.
            </Trans>
          )}
          {error.message && (
            <Text variant="bodySmall" color="secondary">
              {error.message}
            </Text>
          )}
        </Stack>
      </Alert>
    </Box>
  );
}

/**
 * The workbench displays groups of alerts, each group containing metadata and a chart.
 * Alerts can be arbitrarily grouped by any number of labels. By default all instances are grouped by alertname.
 *
 * The page consist of a left column with metadata for the row and a right column with charts.
 * Below is a rough layout of the page:
 *
 * The page is divided into two columns, the size of these columns is determined by the splitter.
 * There is a useMeasure hook to measure the size of the left column, which is used to set the width of the group items.
 * We do this because each row needs to be a flex container such that if the height of the left colorn changes, the
 * right column will also change its height accordingly. This would not be possible if we used a simplified column layout.
 *
 * This also means we draw the rows _on top_ of the splitter, in other words the contents of the splitter are empty
 * and we only use it to determine the width of the left column of the rows that are overlayed on top.
 *
 * Each group is a row with a left and a right column. Each row consists of two cells (the left and the right cell).
 * The left cell contains the metadata for the group, the right cell contains the chart.
 ┌─────────────────────────┐ ┌───────────────────────────────────┐
 │┌ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─│─│─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ┐│
 │                                                               │
 ││                                                Row          ││
 │                                                               │
 │└ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─│─│─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ┘│
 │┌ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─│─│─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ┐│
 │ ┌──────────────────────┐    ┌───────────────────────────────┐ │
 │││          Cell        │    │              Cell             │││
 │ └──────────────────────┘    └───────────────────────────────┘ │
 │└ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─│─│─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ┘│
 │                         │ │                                   │
 │                         │││                                   │
 │                         │││                                   │
 │                         │││                                   │
 │                         │ │                                   │
 │                         │ │                                   │
│                         │ │                                   │
└─────────────────────────┘ └───────────────────────────────────┘
 */
export function Workbench({
  domain,
  data,
  queryRunner,
  groupBy,
  isInitialLoading = false,
  isRefreshing = false,
  hasActiveFilters = false,
  error,
}: WorkbenchProps) {
  const styles = useStyles2(getStyles);

  const [allExpanded, setAllExpanded] = useState(true);
  const [expansion, setExpansion] = useState(INITIAL_EXPANSION);
  const [instancesByRule, setInstancesByRule] = useState(() => new Map<string, RuleInstances>());

  const toggleExpandAll = () => {
    if (allExpanded) {
      setExpansion({ mode: 'collapsed', groups: new Map(), openRules: new Set() });
    } else {
      // Expand all only opens groups; a rule's instances are opened one rule at a time.
      setExpansion((prev) => ({ mode: 'expanded', groups: new Map(), openRules: prev.openRules }));
    }
    setAllExpanded(!allExpanded);
  };

  const handleInstancesChange = useCallback((ruleKey: string, instances: RuleInstances | undefined) => {
    setInstancesByRule((prev) => {
      if (prev.get(ruleKey) === instances) {
        return prev;
      }
      const next = new Map(prev);
      if (instances) {
        next.set(ruleKey, instances);
      } else {
        next.delete(ruleKey);
      }
      return next;
    });
  }, []);

  const { flatRows, expandedRules } = useMemo(
    () => flattenWorkbenchRows(data, expansion, instancesByRule),
    [data, expansion, instancesByRule]
  );

  // Calculate once: show folder metadata only if not grouping by grafana_folder
  const enableFolderMeta = !groupBy?.includes('grafana_folder');

  const hasNoRows = data.length === 0;
  // A failed query means we don't know what is firing, so showing "no alerts" here would be a lie.
  const queryError = hasNoRows ? error : undefined;
  const showEmptyState = !isInitialLoading && !queryError && hasNoRows;
  const showData = data.length > 0;
  // splitter for template and payload editor
  const splitter = useSplitter({
    direction: 'row',
    // if Grafana Alertmanager, split 2/3 : 1/3, otherwise 100/0 because there is no payload editor
    initialSize: initialSize,
    dragPosition: 'middle',
  });

  // this will measure the size of the left most column of the splitter, so we can use it to set the width of the group items
  const [leftColumnRef, leftColumnRect] = useMeasure<HTMLDivElement>();
  const leftColumnWidth = leftColumnRect.width;
  const [rightColumnRef, rightColumnRect] = useMeasure<HTMLDivElement>();
  const rightColumnWidth = rightColumnRect.width;

  const scrollRef = useRef<HTMLDivElement | null>(null);
  const handleToggleRow = useCallback((row: FlatRow) => setExpansion((prev) => toggleRow(prev, row)), []);

  if (queryError) {
    return (
      <Stack gap={0} grow={1} width="100%" height="100%">
        <LabelsColumn />
        <WorkbenchQueryError error={queryError} />
      </Stack>
    );
  }

  if (showEmptyState) {
    return (
      <Stack gap={0} grow={1} width="100%" height="100%">
        <LabelsColumn />
        <WorkbenchEmptyState hasActiveFilters={hasActiveFilters} />
      </Stack>
    );
  }

  return (
    <Stack gap={0} grow={1} width="100%" height="100%">
      {/* always-visible labels column */}
      <LabelsColumn />
      {/* main workbench: summary chart on top, splitter + overlaid content below */}
      <div className={styles.mainContainer}>
        <div className={styles.summaryContainer}>
          <SummaryChartReact />
        </div>
        {/* splitter + overlaid content fill the remaining height, so the resize handle never reaches the summary */}
        <div className={styles.splitterOverlayWrapper}>
          {/* dummy splitter to handle flex width of group items */}
          <div {...splitter.containerProps}>
            <div {...splitter.primaryProps}>
              <div ref={leftColumnRef} className={cx(styles.flexFull, styles.minColumnWidth)} />
            </div>
            <div {...splitter.splitterProps} />
            <div {...splitter.secondaryProps}>
              <div ref={rightColumnRef} className={cx(styles.flexFull, styles.minColumnWidth)} />
            </div>
          </div>
          {/* content goes here */}
          <div
            data-testid={selectors.pages.Alerting.Triage.groupsContainer}
            className={cx(splitter.containerProps.className, styles.groupsContainer)}
          >
            {groupBy && groupBy.length > 0 && (
              <div className={styles.expandCollapseToolbar}>
                <Button
                  variant="secondary"
                  size="sm"
                  icon={allExpanded ? 'table-collapse-all' : 'table-expand-all'}
                  onClick={toggleExpandAll}
                >
                  {allExpanded ? (
                    <Trans i18nKey="alerting.triage.collapse-all">Collapse all</Trans>
                  ) : (
                    <Trans i18nKey="alerting.triage.expand-all">Expand all</Trans>
                  )}
                </Button>
                <span style={{ position: 'absolute', right: `calc(100% - ${leftColumnWidth}px)`, textAlign: 'right' }}>
                  <Text variant="bodySmall" color="secondary">
                    <Trans
                      i18nKey="alerting.triage.showing-groups-count"
                      values={{ count: data.length }}
                      tOptions={{
                        defaultValue_one: 'Showing {{count}} groups',
                        defaultValue_other: 'Showing {{count}} groups',
                      }}
                    >
                      {'Showing {{count}} groups'}
                    </Trans>
                  </Text>
                </span>
              </div>
            )}
            <div className={styles.virtualizedContainer}>
              <WorkbenchProvider
                leftColumnWidth={leftColumnWidth}
                rightColumnWidth={rightColumnWidth}
                domain={domain}
                queryRunner={queryRunner}
              >
                {expandedRules.map((rule) => (
                  <AlertRuleInstancesLoader
                    key={rule.key}
                    ruleKey={rule.key}
                    ruleUID={rule.ruleUID}
                    groupLabels={rule.groupLabels}
                    onChange={handleInstancesChange}
                  />
                ))}
                <ScrollContainer
                  ref={scrollRef}
                  height="100%"
                  width="100%"
                  scrollbarWidth="none"
                  showScrollIndicators={showData}
                >
                  {isRefreshing && (
                    <div className={styles.loadingBarContainer}>
                      <LoadingBar width={leftColumnWidth + rightColumnWidth} />
                    </div>
                  )}
                  {isInitialLoading && (
                    <>
                      <GenericRowSkeleton key="skeleton-1" width={leftColumnWidth} depth={0} />
                      <GenericRowSkeleton key="skeleton-2" width={leftColumnWidth} depth={0} />
                      <GenericRowSkeleton key="skeleton-3" width={leftColumnWidth} depth={0} />
                    </>
                  )}
                  {showData && (
                    <WorkbenchRowList
                      rows={flatRows}
                      scrollRef={scrollRef}
                      leftColumnWidth={leftColumnWidth}
                      enableFolderMeta={enableFolderMeta}
                      onToggleRow={handleToggleRow}
                    />
                  )}
                </ScrollContainer>
              </WorkbenchProvider>
            </div>
          </div>
        </div>
      </div>
    </Stack>
  );
}

const getStyles = (theme: GrafanaTheme2) => {
  return {
    groupsContainer: css({
      position: 'absolute',
      width: '100%',
      height: '100%',

      display: 'flex',
      flexDirection: 'column',
    }),
    virtualizedContainer: css({
      display: 'flex',
      flex: 1,
      wordBreak: 'break-all', // make very long rule names render higher rows
      overflow: 'hidden', // Let AutoSizer handle the overflow
    }),
    mainContainer: css({
      display: 'flex',
      flexDirection: 'column',
      flex: 1,
      minWidth: 0,
      height: '100%',
    }),
    splitterOverlayWrapper: css({
      position: 'relative',
      display: 'flex',
      flex: 1,
      minWidth: 0,
    }),
    summaryContainer: css({
      flexShrink: 0,
      width: '100%',
      height: theme.spacing(20),
      marginBottom: theme.spacing(2),
    }),
    virtualList: css({
      // ScrollContainer lays out a flex column; without this the list shrinks to the scroll area and never scrolls.
      flexShrink: 0,
      position: 'relative',
    }),
    virtualRow: css({
      position: 'absolute',
      top: 0,
      left: 0,
      width: '100%',
    }),
    loadingBarContainer: css({
      position: 'sticky',
      top: 0,
      zIndex: 1,
    }),
    headerContainer: css({}),
    expandCollapseToolbar: css({
      position: 'relative',
      display: 'flex',
      alignItems: 'center',
      gap: theme.spacing(0.5),
      marginBottom: theme.spacing(1),
    }),
    flexFull: css({
      flex: 1,
    }),
    minColumnWidth: css({
      minWidth: 300,
    }),
  };
};
