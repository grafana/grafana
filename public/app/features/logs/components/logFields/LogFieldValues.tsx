import { css } from '@emotion/css';
import { useMemo, useState } from 'react';

import { type DataFrame, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, IconButton, Stack, Text, useStyles2 } from '@grafana/ui';

import { AsyncIconButton } from '../panel/AsyncIconButton';
import { getIconButtonStyles } from '../panel/activeIconButtonStyles';

import { PercentageBar } from './PercentageBar';
import { getFieldValueStats } from './getFieldValueStats';

const TOP_VALUES_COUNT = 5;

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
  const [showAll, setShowAll] = useState(false);
  const values = useMemo(() => getFieldValueStats(dataFrames, name), [dataFrames, name]);
  const visibleValues = showAll ? values : values.slice(0, TOP_VALUES_COUNT);

  if (!values.length) {
    return <Text color="secondary">{t('logs.log-fields.no-values', 'No values')}</Text>;
  }

  return (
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
      {values.length > TOP_VALUES_COUNT && (
        <div>
          <Button fill="outline" onClick={() => setShowAll(!showAll)} size="sm" variant="secondary">
            {showAll
              ? t('logs.log-fields.show-fewer-values', 'Show fewer values')
              : t('logs.log-fields.show-all-values', 'Show all {{total}} values', { total: values.length })}
          </Button>
        </div>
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
