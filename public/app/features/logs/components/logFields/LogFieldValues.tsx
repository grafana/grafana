import { css } from '@emotion/css';
import { useMemo, useState } from 'react';

import { type DataFrame, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, Stack, Text, useStyles2 } from '@grafana/ui';

import { PercentageBar } from './PercentageBar';
import { getFieldValueStats } from './getFieldValueStats';

const TOP_VALUES_COUNT = 5;

interface LogFieldValuesProps {
  dataFrames: DataFrame[];
  name: string;
}

export const LogFieldValues = ({ dataFrames, name }: LogFieldValuesProps) => {
  const styles = useStyles2(getStyles);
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
      gap: theme.spacing(1),
      justifyContent: 'space-between',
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
