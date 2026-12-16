import { css } from '@emotion/css';
import { type UIEvent, useCallback, useMemo, useState } from 'react';

import { type DataFrame, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, IconButton, Stack, Text, useStyles2 } from '@grafana/ui';

import { AsyncIconButton } from '../panel/AsyncIconButton';
import { getIconButtonStyles } from '../panel/activeIconButtonStyles';

import { PercentageBar } from './PercentageBar';
import { getFieldValueStats } from './getFieldValueStats';

const TOP_VALUES_COUNT = 5;
const PAGE_SIZE = 25;
const LOAD_MORE_THRESHOLD_PX = 40;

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
  filters?: LogFieldValueFilters;
  name: string;
}

export const LogFieldValues = ({ dataFrames, filters, name }: LogFieldValuesProps) => {
  const styles = useStyles2(getStyles);
  const iconButtonStyles = useStyles2(getIconButtonStyles);
  const [expanded, setExpanded] = useState(false);
  const [pages, setPages] = useState(1);
  const values = useMemo(() => getFieldValueStats(dataFrames, name), [dataFrames, name]);
  const visibleValues = expanded ? values.slice(0, pages * PAGE_SIZE) : values.slice(0, TOP_VALUES_COUNT);

  const onScroll = useCallback(
    (event: UIEvent<HTMLDivElement>) => {
      const { clientHeight, scrollHeight, scrollTop } = event.currentTarget;
      if (scrollHeight - scrollTop - clientHeight < LOAD_MORE_THRESHOLD_PX) {
        setPages((current) => (current * PAGE_SIZE < values.length ? current + 1 : current));
      }
    },
    [values.length]
  );

  const toggleExpanded = () => {
    setExpanded(!expanded);
    setPages(1);
  };

  if (!values.length) {
    return <Text color="secondary">{t('logs.log-fields.no-values', 'No values')}</Text>;
  }

  return (
    <Stack direction="column" gap={0.5}>
      <div className={expanded ? styles.scrollList : undefined} onScroll={expanded ? onScroll : undefined}>
        <Stack direction="column" gap={0.5}>
          {visibleValues.map(({ proportion, value }) => (
            <div className={styles.row} key={value}>
              <span className={styles.value} title={value}>
                {value}
              </span>
              <PercentageBar percent={Math.round(proportion * 100)} />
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
          <Button fill="outline" onClick={toggleExpanded} size="sm" variant="secondary">
            {expanded
              ? t('logs.log-fields.show-fewer-values', 'Show top {{total}} only', { total: TOP_VALUES_COUNT })
              : t('logs.log-fields.show-all-values', 'Show all {{total}} values', { total: values.length })}
          </Button>
        </div>
      )}
      {expanded && (
        <Text color="secondary" variant="bodySmall">
          {t('logs.log-fields.values-shown', 'Showing {{shown}} of {{total}} values', {
            shown: visibleValues.length,
            total: values.length,
          })}
        </Text>
      )}
    </Stack>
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
    scrollList: css({
      height: '30vh',
      overflowY: 'auto',
      paddingRight: theme.spacing(0.5),
      scrollbarWidth: 'thin',
    }),
    actions: css({
      display: 'flex',
      flexShrink: 0,
    }),
    value: css({
      flex: 1,
      fontSize: theme.typography.bodySmall.fontSize,
      minWidth: 0,
      overflow: 'hidden',
      textOverflow: 'ellipsis',
      whiteSpace: 'nowrap',
    }),
  };
}
