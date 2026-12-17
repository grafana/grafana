import { css, cx } from '@emotion/css';
import { type ChangeEvent, type UIEvent, useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { type DataFrame, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, Icon, IconButton, Input, RadioButtonGroup, Stack, Text, useStyles2 } from '@grafana/ui';

import { AsyncIconButton } from '../panel/AsyncIconButton';
import { getIconButtonStyles } from '../panel/activeIconButtonStyles';

import { PercentageBar } from './PercentageBar';
import { getFieldValueStats } from './getFieldValueStats';

const TOP_VALUES_COUNT = 5;
const PAGE_SIZE = 25;
const LOAD_MORE_THRESHOLD_PX = 40;

type SortBy = 'count' | 'alphabetical';

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
const compactNumber = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1, notation: 'compact' });

/**
 * The same callbacks the log line details use to filter by a value.
 */
export interface LogFieldValueFilters {
  isLabelFilterActive?: (key: string, value: string, refId?: string) => Promise<boolean>;
  onClickFilterLabel?: (key: string, value: string, frame?: DataFrame) => void;
  onClickFilterOutLabel?: (key: string, value: string, frame?: DataFrame) => void;
}

interface LogFieldValuesProps {
  dataFrames: DataFrame[];
  // Narrows the values, on top of the search inside the list
  filterQuery?: string;
  filters?: LogFieldValueFilters;
  name: string;
}

export const LogFieldValues = ({ dataFrames, filterQuery, filters, name }: LogFieldValuesProps) => {
  const styles = useStyles2(getStyles);
  const iconButtonStyles = useStyles2(getIconButtonStyles);
  const [expanded, setExpanded] = useState(false);
  const [pages, setPages] = useState(1);
  const [search, setSearch] = useState('');
  const [sortBy, setSortBy] = useState<SortBy>('count');
  const [expandedValue, setExpandedValue] = useState<string | null>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const values = useMemo(() => getFieldValueStats(dataFrames, name), [dataFrames, name]);
  const totalLines = useMemo(() => dataFrames.reduce((total, frame) => total + frame.length, 0), [dataFrames]);
  const matchingValues = useMemo(() => {
    const queries = [filterQuery ?? '', search.trim()].filter(Boolean).map((query) => query.toLowerCase());
    const matches = queries.length
      ? values.filter(({ value }) => queries.every((query) => value.toLowerCase().includes(query)))
      : values;
    return sortBy === 'alphabetical' ? [...matches].sort((a, b) => collator.compare(a.value, b.value)) : matches;
  }, [filterQuery, search, sortBy, values]);
  const visibleValues = expanded
    ? matchingValues.slice(0, pages * PAGE_SIZE)
    : matchingValues.slice(0, TOP_VALUES_COUNT);

  // A tall viewport can fit a whole page without overflowing, and then there is nothing to scroll to load the next one
  useEffect(() => {
    const list = listRef.current;
    if (expanded && list && list.scrollHeight <= list.clientHeight && pages * PAGE_SIZE < matchingValues.length) {
      setPages((current) => current + 1);
    }
  }, [expanded, matchingValues.length, pages]);

  const resetList = () => {
    setPages(1);
    listRef.current?.scrollTo({ top: 0 });
  };

  const onScroll = useCallback(
    (event: UIEvent<HTMLDivElement>) => {
      const { clientHeight, scrollHeight, scrollTop } = event.currentTarget;
      if (scrollHeight - scrollTop - clientHeight < LOAD_MORE_THRESHOLD_PX) {
        setPages((current) => (current * PAGE_SIZE < matchingValues.length ? current + 1 : current));
      }
    },
    [matchingValues.length]
  );

  const toggleExpanded = () => {
    setExpanded(!expanded);
    setSearch('');
    setSortBy('count');
    setExpandedValue(null);
    setPages(1);
  };

  const onSearchChange = (event: ChangeEvent<HTMLInputElement>) => {
    setSearch(event.currentTarget.value);
    resetList();
  };

  const onSortChange = (value: SortBy) => {
    setSortBy(value);
    resetList();
  };

  if (!values.length) {
    return <Text color="secondary">{t('logs.log-fields.no-values', 'No values')}</Text>;
  }

  return (
    <div className={styles.card}>
      <Stack direction="column" gap={1}>
        {expanded && (
          <Stack alignItems="center" gap={1} wrap="wrap">
            <div className={styles.search}>
              <Input
                aria-label={t('logs.log-fields.search-values-placeholder', 'Search loaded values')}
                onChange={onSearchChange}
                placeholder={t('logs.log-fields.search-values-placeholder', 'Search loaded values')}
                prefix={<Icon name="search" />}
                value={search}
              />
            </div>
            <RadioButtonGroup
              onChange={onSortChange}
              options={[
                { label: t('logs.log-fields.sort-count', 'Count'), value: 'count' },
                { label: t('logs.log-fields.sort-alphabetical', 'A-Z'), value: 'alphabetical' },
              ]}
              size="sm"
              value={sortBy}
            />
          </Stack>
        )}
        <div
          className={expanded ? styles.scrollList : undefined}
          onScroll={expanded ? onScroll : undefined}
          ref={listRef}
        >
          <Stack direction="column" gap={0.5}>
            {!visibleValues.length && (
              <Text color="secondary">{t('logs.log-fields.no-matching-values', 'No matching values')}</Text>
            )}
            {visibleValues.map(({ proportion, value }) => (
              <div className={styles.row} key={value}>
                <button
                  aria-expanded={expandedValue === value}
                  className={cx(styles.value, expandedValue === value && styles.valueExpanded)}
                  onClick={() => setExpandedValue(expandedValue === value ? null : value)}
                  title={value}
                  type="button"
                >
                  {value}
                </button>
                <PercentageBar percent={proportion * 100} />
                <div className={styles.actions}>
                  {filters?.onClickFilterLabel && (
                    <AsyncIconButton
                      isActive={
                        filters.isLabelFilterActive
                          ? // async, so a callback that returns a plain boolean still gives AsyncIconButton a promise
                            async () => filters.isLabelFilterActive!(name, value, dataFrames[0]?.refId)
                          : undefined
                      }
                      name="filter-plus"
                      onClick={() => filters.onClickFilterLabel!(name, value, dataFrames[0])}
                      tooltipSuffix=""
                    />
                  )}
                  {filters?.onClickFilterOutLabel && (
                    <IconButton
                      className={iconButtonStyles.iconButton}
                      name="filter-minus"
                      onClick={() => filters.onClickFilterOutLabel!(name, value, dataFrames[0])}
                      tooltip={t('logs.log-line-details.fields.filter-out', 'Filter out value')}
                    />
                  )}
                </div>
              </div>
            ))}
          </Stack>
        </div>
        {values.length > TOP_VALUES_COUNT && (
          <div>
            <Button onClick={toggleExpanded} size="sm" variant="secondary">
              {expanded
                ? t('logs.log-fields.show-fewer-values', 'Show top {{total}} only', { total: TOP_VALUES_COUNT })
                : t('logs.log-fields.show-all-values', 'Show all {{total}} values', { total: values.length })}
            </Button>
          </div>
        )}
        {expanded && (
          <Text color="secondary" variant="bodySmall">
            {t(
              'logs.log-fields.values-shown',
              'Showing {{shown}} of {{total}} values · based on the last {{lines}} lines · click a long value to expand it',
              {
                lines: totalLines.toLocaleString(),
                shown: visibleValues.length,
                total: compactNumber.format(matchingValues.length),
              }
            )}
          </Text>
        )}
      </Stack>
    </div>
  );
};

function getStyles(theme: GrafanaTheme2) {
  return {
    row: css({
      alignItems: 'center',
      display: 'flex',
      gap: theme.spacing(0.5),
      justifyContent: 'space-between',
    }),
    card: css({
      background: theme.colors.background.secondary,
      border: `1px solid ${theme.colors.border.medium}`,
      borderRadius: theme.shape.radius.default,
      padding: theme.spacing(1),
    }),
    search: css({
      flex: 1,
      minWidth: theme.spacing(12),
    }),
    scrollList: css({
      height: '30vh',
      overflowX: 'hidden',
      overflowY: 'auto',
      paddingRight: theme.spacing(0.5),
      scrollbarWidth: 'thin',
    }),
    actions: css({
      display: 'flex',
      flexShrink: 0,
    }),
    value: css({
      background: 'none',
      border: 'none',
      color: theme.colors.text.primary,
      cursor: 'pointer',
      flex: 1,
      fontSize: theme.typography.bodySmall.fontSize,
      minWidth: 0,
      overflow: 'hidden',
      padding: 0,
      textAlign: 'left',
      textOverflow: 'ellipsis',
      whiteSpace: 'nowrap',
    }),
    valueExpanded: css({
      overflowWrap: 'anywhere',
      whiteSpace: 'normal',
    }),
  };
}
