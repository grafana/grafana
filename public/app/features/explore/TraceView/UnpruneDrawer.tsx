import { css } from '@emotion/css';
import { useEffect, useMemo, useState } from 'react';
import { from, isObservable } from 'rxjs';

import {
  CoreApp,
  type DataFrame,
  type DataQuery,
  type DataQueryRequest,
  type DataSourceApi,
  type DataSourceJsonData,
  type GrafanaTheme2,
  type SplitOpen,
  type TimeRange,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { toDataQueryError } from '@grafana/runtime';
import { Alert, Drawer, Spinner, useStyles2 } from '@grafana/ui';

import { TraceView } from './TraceView';
import { type UnpruneTarget } from './components/utils/summary-span';
import { transformDataFrames } from './utils/transform';

interface TempoUnpruneQuery extends DataQuery {
  query: string;
  queryType: 'traceId';
  spanPruning: boolean;
  filterQuery: string;
  keepHierarchy: boolean;
  matchDepth: number;
}

export function buildUnpruneQuery(traceId: string, parentSpanId: string): TempoUnpruneQuery {
  return {
    refId: 'unprune',
    queryType: 'traceId',
    query: traceId,
    // must be explicit: the Tempo plugin's Trace ID tab defaults spanPruning to true when undefined
    spanPruning: false,
    filterQuery: `{ span:id = "${parentSpanId}" }`,
    keepHierarchy: false,
    matchDepth: -1,
  };
}

interface Props {
  traceId: string;
  target: UnpruneTarget;
  datasource: DataSourceApi<DataQuery, DataSourceJsonData, {}>;
  timeRange: TimeRange;
  splitOpenFn: SplitOpen;
  onClose: () => void;
}

export function UnpruneDrawer({ traceId, target, datasource, timeRange, splitOpenFn, onClose }: Props) {
  const styles = useStyles2(getStyles);
  const [frames, setFrames] = useState<DataFrame[] | undefined>(undefined);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | undefined>(undefined);
  const [scrollElement, setScrollElement] = useState<HTMLDivElement | null>(null);

  useEffect(() => {
    const request: DataQueryRequest<TempoUnpruneQuery> = {
      app: CoreApp.Explore,
      requestId: `trace-unprune-${target.parentSpanId}`,
      targets: [buildUnpruneQuery(traceId, target.parentSpanId)],
      interval: '',
      intervalMs: 0,
      range: timeRange,
      scopedVars: {},
      timezone: 'browser',
      startTime: Date.now(),
    };
    const result = datasource.query(request);
    const subscription = (isObservable(result) ? result : from(result)).subscribe({
      next: (response) => {
        if (response.error) {
          setError(response.error.message ?? t('explore.unprune-drawer.error-fallback', 'Failed to load spans'));
          setLoading(false);
        } else {
          setFrames(response.data);
        }
      },
      error: (err: unknown) => {
        setError(toDataQueryError(err).message ?? t('explore.unprune-drawer.error-fallback', 'Failed to load spans'));
        setLoading(false);
      },
      complete: () => setLoading(false),
    });

    return () => subscription.unsubscribe();
  }, [datasource, traceId, target.parentSpanId, timeRange]);

  const traceProp = useMemo(() => transformDataFrames(frames?.[0]), [frames]);

  const title =
    target.spanCount !== undefined && target.spanCount > 0
      ? t('explore.unprune-drawer.title', '', {
          count: target.spanCount,
          name: target.summaryName,
          defaultValue_one: '{{count}} {{name}} span',
          defaultValue_other: '{{count}} {{name}} spans',
        })
      : t('explore.unprune-drawer.title-no-count', '{{name}} spans', { name: target.summaryName });

  return (
    <Drawer
      title={title}
      subtitle={t('explore.unprune-drawer.subtitle', 'Pruned from {{service}} · {{operation}}', {
        service: target.parentService,
        operation: target.parentOperation,
      })}
      size="lg"
      scrollableContent={false}
      onClose={onClose}
    >
      <div className={styles.container} ref={setScrollElement}>
        {loading && <Spinner />}
        {error && <Alert severity="error" title={error} />}
        {!loading && !error && !traceProp && t('explore.unprune-drawer.no-data', 'No spans returned for this summary.')}
        {!error && frames && traceProp && (
          <TraceView
            dataFrames={frames}
            traceProp={traceProp}
            datasource={datasource}
            timeRange={timeRange}
            splitOpenFn={splitOpenFn}
            scrollElement={scrollElement ?? undefined}
            hideHeaderDetails
          />
        )}
      </div>
    </Drawer>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  container: css({
    height: '100%',
    overflow: 'auto',
    padding: theme.spacing(0, 1),
  }),
});
