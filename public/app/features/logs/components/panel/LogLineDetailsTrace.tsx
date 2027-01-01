import { css } from '@emotion/css';
import { useEffect, useMemo, useState } from 'react';
import { isObservable, lastValueFrom } from 'rxjs';

import {
  type DataFrame,
  type DataQuery,
  type DataQueryRequest,
  type DataSourceApi,
  type GrafanaTheme2,
  type TimeRange,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { reportInteraction, getDataSourceInstance } from '@grafana/runtime';
import { Icon, Spinner, Tooltip, useStyles2 } from '@grafana/ui';
import { TraceView } from 'app/features/explore/TraceView/TraceView';
import { transformDataFrames } from 'app/features/explore/TraceView/utils/transform';

interface TempoQuery extends DataQuery {
  query?: string;
  queryType?: string;
  tableType?: string;
  filters: unknown[];
}

import { useLogListContext } from './LogListContext';
import { getTraceIdFromTraceQlQuery, type EmbeddedInternalLink } from './links';

interface Props {
  traceRef: EmbeddedInternalLink;
  timeRange: TimeRange;
  timeZone: string;
}

export const LogLineDetailsTrace = ({ timeRange, timeZone, traceRef }: Props) => {
  const [dataSource, setDataSource] = useState<DataSourceApi | null>(null);
  const [scrollElement, setScrollElement] = useState<HTMLDivElement | null>(null);
  const [dataFrames, setDataFrames] = useState<DataFrame[] | null | undefined>(undefined);
  const { app } = useLogListContext();
  const styles = useStyles2(getStyles);

  useEffect(() => {
    setDataSource(null);
    getDataSourceInstance(traceRef.dsUID).then((dataSource) => {
      if (dataSource) {
        setDataSource(dataSource);
      } else {
        setDataFrames(null);
      }
    });
  }, [traceRef.dsUID]);

  useEffect(() => {
    if (!dataSource) {
      return;
    }
    setDataFrames(undefined);
    // Tempo only returns renderable trace spans for a bare trace ID, so unwrap `{ trace:id = "..." }` lookups.
    const traceQuery = getTraceIdFromTraceQlQuery(traceRef.query) ?? traceRef.query;
    const request: DataQueryRequest<TempoQuery> = {
      app,
      requestId: `log-details-trace-${traceQuery}`,
      targets: [
        {
          query: traceQuery,
          queryType: 'traceql',
          refId: `log-details-trace-${traceQuery}`,
          tableType: 'traces',
          filters: [],
        },
      ],
      interval: '',
      intervalMs: 0,
      range: timeRange,
      scopedVars: {},
      timezone: timeZone,
      startTime: Date.now(),
    };
    const query = dataSource.query(request);
    if (isObservable(query)) {
      lastValueFrom(query)
        .then((response) => {
          setDataFrames(response.data?.length ? response.data : null);
        })
        .catch(() => {
          setDataFrames(null);
        });
    }
  }, [app, dataSource, timeRange, timeZone, traceRef.query]);

  const traceProp = useMemo(() => (dataFrames?.length ? transformDataFrames(dataFrames[0]) : undefined), [dataFrames]);

  useEffect(() => {
    if (dataSource && Array.isArray(dataFrames) && traceProp) {
      reportInteraction('logs_log_line_details_trace_displayed');
    } else if (dataFrames === null) {
      reportInteraction('logs_log_line_details_trace_display_failed');
    }
  }, [dataFrames, dataSource, traceProp]);

  return (
    <div>
      {dataSource && Array.isArray(dataFrames) && traceProp && (
        <div className={styles.traceContainer} ref={setScrollElement}>
          {scrollElement && (
            <TraceView
              dataFrames={dataFrames}
              traceProp={traceProp}
              datasource={dataSource}
              timeRange={timeRange}
              scrollElement={scrollElement}
            />
          )}
        </div>
      )}
      {dataFrames === null && (
        <div className={styles.message}>
          <Tooltip
            content={t(
              'logs.log-line-details.trace.error-tooltip',
              'The trace could have been sampled or be temporarily unavailable.'
            )}
          >
            <Icon name="info-circle" />
          </Tooltip>
          {t('logs.log-line-details.trace.error-message', 'Could not retrieve trace.')}
        </div>
      )}
      {dataFrames === undefined && (
        <div className={styles.message}>
          <Spinner />
          {t('logs.log-line-details.trace.loading-message', 'Loading trace...')}
        </div>
      )}
    </div>
  );
};

const getStyles = (theme: GrafanaTheme2) => ({
  traceContainer: css({
    maxHeight: '70vh',
    overflowY: 'auto',
  }),
  message: css({
    display: 'flex',
    gap: theme.spacing(1),
    alignItems: 'center',
  }),
});
