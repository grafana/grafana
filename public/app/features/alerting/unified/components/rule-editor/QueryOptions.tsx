import { css } from '@emotion/css';
import { type ChangeEvent, useEffect, useState } from 'react';

import { type GrafanaTheme2, type RelativeTimeRange, getDefaultRelativeTimeRange, rangeUtil } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import {
  Button,
  Field,
  Icon,
  Input,
  RelativeTimeRangePicker,
  Stack,
  Toggletip,
  clearButtonStyles,
  useStyles2,
} from '@grafana/ui';
import { type AlertQuery } from 'app/types/unified-alerting-dto';

import { TimeRangeLabel } from '../TimeRangeLabel';

import { type AlertQueryOptions } from './QueryWrapper';

const DEFAULT_MAX_DATA_POINTS = 43200;
const DEFAULT_MIN_INTERVAL = '1s';

export interface QueryOptionsProps {
  query: AlertQuery;
  queryOptions: AlertQueryOptions;
  onChangeTimeRange?: (timeRange: RelativeTimeRange, index: number) => void;
  onChangeQueryOptions: (options: AlertQueryOptions, index: number) => void;
  index: number;
}

export const QueryOptions = ({
  query,
  queryOptions,
  onChangeTimeRange,
  onChangeQueryOptions,
  index,
}: QueryOptionsProps) => {
  const styles = useStyles2(getStyles);

  const [showOptions, setShowOptions] = useState(false);
  const [localMaxDataPoints, setLocalMaxDataPoints] = useState(queryOptions?.maxDataPoints?.toString() ?? '');
  const [localMinInterval, setLocalMinInterval] = useState(queryOptions?.minInterval ?? '');
  const [intervalError, setIntervalError] = useState<string | undefined>(undefined);

  useEffect(() => {
    setLocalMaxDataPoints(queryOptions.maxDataPoints?.toString() ?? '');
    setLocalMinInterval(queryOptions.minInterval ?? '');
    setIntervalError(undefined);
  }, [queryOptions.maxDataPoints, queryOptions.minInterval]);

  const handleMinIntervalChange = (value: string) => {
    setLocalMinInterval(value);
    setIntervalError(undefined);
  };

  const resetOptions = () => {
    setLocalMaxDataPoints(queryOptions?.maxDataPoints?.toString() ?? '');
    setLocalMinInterval(queryOptions?.minInterval ?? '');
    setIntervalError(undefined);
  };

  const applyOptions = () => {
    let validatedMaxDataPoints: number | undefined = queryOptions.maxDataPoints;
    let validatedMinInterval: string | undefined = queryOptions.minInterval;
    let nextLocalMaxDataPoints = localMaxDataPoints;

    const maxDataPointsNumber = parseInt(localMaxDataPoints, 10);
    if (!isNaN(maxDataPointsNumber) && maxDataPointsNumber !== 0) {
      validatedMaxDataPoints = maxDataPointsNumber;
    } else {
      validatedMaxDataPoints = undefined;
      nextLocalMaxDataPoints = '';
    }

    if (localMinInterval !== '') {
      try {
        rangeUtil.intervalToMs(localMinInterval);
        validatedMinInterval = localMinInterval;
      } catch (e) {
        setIntervalError(
          t('alerting.query-options.invalid-interval-error', 'Invalid interval format. Examples: 1s, 5m, 1h')
        );
        return;
      }
    } else {
      validatedMinInterval = undefined;
    }

    setLocalMaxDataPoints(nextLocalMaxDataPoints);
    setIntervalError(undefined);

    onChangeQueryOptions(
      {
        maxDataPoints: validatedMaxDataPoints,
        minInterval: validatedMinInterval,
      },
      index
    );

    setShowOptions(false);
  };

  const separator = <span>, </span>;

  return (
    <>
      <Toggletip
        content={
          <Stack direction="column" gap={2}>
            {onChangeTimeRange && (
              <Stack direction="row" justifyContent="flex-start">
                <Field label={t('alerting.query-options.label-time-range', 'Time Range')} noMargin>
                  <RelativeTimeRangePicker
                    timeRange={query.relativeTimeRange ?? getDefaultRelativeTimeRange()}
                    onChange={(range) => onChangeTimeRange(range, index)}
                  />
                </Field>
              </Stack>
            )}
            <MaxDataPointsOption value={localMaxDataPoints} onChange={setLocalMaxDataPoints} />
            <MinIntervalOption
              value={localMinInterval}
              onChange={handleMinIntervalChange}
              invalid={!!intervalError}
              error={intervalError}
            />
            <Stack direction="row" justifyContent="flex-end">
              <Button size="sm" onClick={applyOptions}>
                <Trans i18nKey="alerting.query-options.apply-button">Apply</Trans>
              </Button>
            </Stack>
          </Stack>
        }
        closeButton={true}
        placement="bottom-start"
        show={showOptions}
        onOpen={() => setShowOptions(true)}
        onClose={() => {
          resetOptions();
          setShowOptions(false);
        }}
      >
        <button type="button" className={styles.actionLink}>
          <Trans i18nKey="alerting.query-options.button-options">Options</Trans>{' '}
          {showOptions ? <Icon name="angle-right" /> : <Icon name="angle-down" />}
        </button>
      </Toggletip>

      <div className={styles.staticValues}>
        <span>
          <TimeRangeLabel relativeTimeRange={query.relativeTimeRange ?? getDefaultRelativeTimeRange()} />
        </span>

        {queryOptions.maxDataPoints && (
          <>
            {separator}
            <Trans
              i18nKey="alerting.query-options.max-data-points"
              values={{ maxDataPoints: queryOptions.maxDataPoints }}
            >
              MD = {'{{maxDataPoints}}'}
            </Trans>
          </>
        )}
        {queryOptions.minInterval && (
          <>
            {separator}
            <Trans i18nKey="alerting.query-options.min-interval" values={{ minInterval: queryOptions.minInterval }}>
              Min. Interval = {'{{minInterval}}'}
            </Trans>
          </>
        )}
      </div>
    </>
  );
};

export function MaxDataPointsOption({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  return (
    <Field
      label={t('alerting.max-data-points-option.label-max-data-points', 'Max data points')}
      description={t(
        'alerting.max-data-points-option.tooltip-max-data-points',
        'Per series, used directly by some data sources and to calculate auto interval'
      )}
      noMargin
    >
      <Input
        type="number"
        width={10}
        placeholder={DEFAULT_MAX_DATA_POINTS.toString()}
        spellCheck={false}
        onChange={(e: ChangeEvent<HTMLInputElement>) => onChange(e.target.value)}
        value={value}
      />
    </Field>
  );
}

export function MinIntervalOption({
  value,
  onChange,
  invalid,
  error,
}: {
  value: string;
  onChange: (value: string) => void;
  invalid?: boolean;
  error?: string;
}) {
  return (
    <Field
      label={t('alerting.min-interval-option.label-interval', 'Interval')}
      description={
        <Trans i18nKey="alerting.min-interval-option.tooltip-interval">
          Recommended to be set to write frequency, for example <code>1m</code> if your data is written every minute.
        </Trans>
      }
      invalid={invalid}
      error={error}
      noMargin
    >
      <Input
        type="text"
        width={10}
        placeholder={DEFAULT_MIN_INTERVAL}
        spellCheck={false}
        onChange={(e: ChangeEvent<HTMLInputElement>) => onChange(e.target.value)}
        value={value}
      />
    </Field>
  );
}

const getStyles = (theme: GrafanaTheme2) => {
  const clearButton = clearButtonStyles(theme);

  return {
    staticValues: css({
      color: theme.colors.text.secondary,
      marginRight: theme.spacing(1),
    }),

    actionLink: css(clearButton, {
      color: theme.colors.text.link,
      cursor: 'pointer',

      '&:hover': {
        textDecoration: 'underline',
      },
    }),
  };
};
