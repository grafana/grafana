import { memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { connect, type ConnectedProps } from 'react-redux';
import { defaultIfEmpty, defer, EMPTY, finalize, type Observable, Subject, takeUntil } from 'rxjs';

import {
  type AbsoluteTimeRange,
  hasLogsContextSupport,
  hasLogsContextUiSupport,
  type LoadingState,
  type LogRowModel,
  type RawTimeRange,
  type EventBus,
  type SplitOpen,
  type DataFrame,
  SupplementaryQueryType,
  type DataQueryResponse,
  type LogRowContextOptions,
  type DataSourceWithLogsContextSupport,
  type DataSourceApi,
  hasToggleableQueryFiltersSupport,
  type DataSourceWithQueryModificationSupport,
  hasQueryModificationSupport,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { getDataSourceInstance } from '@grafana/runtime';
import { useFlagAdaptivelogsEnableTimeMachine } from '@grafana/runtime/internal';
import { type DataQuery } from '@grafana/schema';
import { PanelChrome } from '@grafana/ui';
import { MIXED_DATASOURCE_NAME } from 'app/plugins/datasource/mixed/MixedDataSource';
import { type GetFieldLinksFn } from 'app/plugins/panel/logs/types';
import { type ExploreItemState } from 'app/types/explore';
import { type StoreState } from 'app/types/store';

import { getTimeZone } from '../../profile/state/selectors';
import {
  includeAdditionalLogs,
  loadSupplementaryQueryData,
  selectIsWaitingForData,
  setSupplementaryQueryEnabled,
} from '../state/query';
import { updateTimeRange, loadMoreLogs } from '../state/time';
import { LiveTailControls } from '../useLiveTailControls';
import { getFieldLinksForExplore } from '../utils/links';

import { type IncludeAdditionalLogs } from './AdaptiveLogsIncludeDroppedLogs';
import { LiveLogs } from './LiveLogs';
import { Logs } from './Logs';
import { LogsCrossFadeTransition } from './utils/LogsCrossFadeTransition';

interface LogsContainerProps extends PropsFromRedux {
  width: number;
  exploreId: string;
  scanRange?: RawTimeRange;
  syncedTimes: boolean;
  loadingState: LoadingState;
  onClickFilterLabel: (key: string, value: string, frame?: DataFrame) => void;
  onClickFilterOutLabel: (key: string, value: string, frame?: DataFrame) => void;
  onStartScanning: () => void;
  onStopScanning: () => void;
  eventBus: EventBus;
  splitOpenFn: SplitOpen;
  isFilterLabelActive: (key: string, value: string, refId?: string) => Promise<boolean>;
  onClickFilterString: (value: string, refId?: string) => void;
  onClickFilterOutString: (value: string, refId?: string) => void;
  onPinLineCallback?: () => void;
}

type DataSourceInstance =
  | DataSourceApi<DataQuery>
  | (DataSourceApi<DataQuery> & DataSourceWithLogsContextSupport<DataQuery>)
  | (DataSourceApi<DataQuery> & DataSourceWithQueryModificationSupport<DataQuery>);

function getQuery(
  queries: DataQuery[] | undefined,
  row: LogRowModel,
  datasource: DataSourceApi<DataQuery> & DataSourceWithLogsContextSupport<DataQuery>
) {
  return (queries ?? []).find(
    (q) => q.refId === row.dataFrame.refId && q.datasource != null && q.datasource.type === datasource.type
  );
}

const LogsContainer = memo(function LogsContainer({
  loading,
  loadingState,
  logRows,
  logsMeta,
  logsSeries,
  logsQueries,
  onClickFilterLabel,
  onClickFilterOutLabel,
  onStartScanning,
  onStopScanning,
  absoluteRange,
  timeZone,
  visibleRange,
  scanning,
  range,
  width,
  splitOpenFn,
  isLive,
  isPaused,
  clearedAtIndex,
  exploreId,
  logsVolume,
  onPinLineCallback,
  datasourceInstance,
  panelState,
  logsFrames,
  logsResultChangeSource,
  isFilterLabelActive,
  onClickFilterString,
  onClickFilterOutString,
  eventBus,
  updateTimeRange,
  loadMoreLogs,
  includeAdditionalLogs,
  loadSupplementaryQueryData,
  setSupplementaryQueryEnabled,
}: LogsContainerProps) {
  const timeMachineEnabled = useFlagAdaptivelogsEnableTimeMachine();
  const [dsInstances, setDsInstances] = useState<Record<string, DataSourceInstance>>({});

  const updateDataSourceInstances = useCallback(() => {
    if (!logsQueries || !datasourceInstance) {
      return;
    }

    const instances: Record<string, DataSourceInstance> = {};

    // Not in mixed mode.
    if (datasourceInstance.uid !== MIXED_DATASOURCE_NAME) {
      logsQueries.forEach(({ refId }) => {
        instances[refId] = datasourceInstance;
      });
      setDsInstances(instances);
      return;
    }

    // Mixed mode.
    const dsPromises: Array<Promise<{ ds: DataSourceApi; refId: string }>> = [];
    for (const query of logsQueries) {
      if (!query.datasource) {
        continue;
      }
      const mustCheck = !instances[query.refId] || instances[query.refId].uid !== query.datasource.uid;
      if (mustCheck) {
        dsPromises.push(getDataSourceInstance(query.datasource).then((ds) => ({ ds, refId: query.refId })));
      }
    }

    if (!dsPromises.length) {
      return;
    }

    Promise.all(dsPromises).then((resolved) => {
      resolved.forEach(({ ds, refId }) => {
        instances[refId] = ds;
      });
      setDsInstances(instances);
    });
  }, [logsQueries, datasourceInstance]);

  useEffect(() => {
    updateDataSourceInstances();
  }, [updateDataSourceInstances]);

  const onChangeTime = useCallback(
    (absoluteRange: AbsoluteTimeRange) => {
      updateTimeRange({ exploreId, absoluteRange });
    },
    [exploreId, updateTimeRange]
  );

  const handleLoadMoreLogs = useCallback(
    (absoluteRange: AbsoluteTimeRange) => {
      loadMoreLogs({ exploreId, absoluteRange });
    },
    [exploreId, loadMoreLogs]
  );

  const includeInFlightRef = useRef(false);
  const unmount$ = useMemo(() => new Subject<void>(), []);
  useEffect(() => () => unmount$.next(), [unmount$]);

  const handleIncludeAdditionalLogs = useCallback(
    (frames$: Observable<DataFrame[]>) =>
      defer(() => {
        // A ref so callbacks captured on earlier renders see it.
        if (includeInFlightRef.current) {
          // Don't allow more than one call at a time
          return EMPTY;
        }
        includeInFlightRef.current = true;
        return includeAdditionalLogs({ exploreId, frames$ }).pipe(
          // Closing the pane cancels the include, aborting the fetch.
          takeUntil(unmount$),
          finalize(() => {
            includeInFlightRef.current = false;
          })
        );
      }).pipe(
        // Refused, unmounted, or no frames: still one result.
        defaultIfEmpty({ status: 'cancelled' } as const)
      ),
    [exploreId, includeAdditionalLogs, unmount$]
  ) satisfies IncludeAdditionalLogs;

  // TEMP-TRIAL (remove before committing): lets the browser console stand in for the adaptive logs plugin.
  useEffect(() => {
    // Mimics the plugin: it gets the rendered window and fetches extra logs only for the time span of those rows.
    (window as any).__includeLogs = (shiftMs = 1, fromMs = -Infinity, toMs = Infinity) => {
      const { getState } = require('app/store/store');
      const { of } = require('rxjs');
      const frame = getState().explore.panes[exploreId].queryResponse.logsFrames[0];
      const timeField = frame.fields.find((f: any) => f.type === 'time');
      const keep: number[] = [];
      Array.from(timeField.values as ArrayLike<number>).forEach((t, i) => {
        if (t >= fromMs && t <= toMs) {
          keep.push(i);
        }
      });
      const extra = {
        ...frame,
        length: keep.length,
        fields: frame.fields.map((f: any) => {
          const values = keep.map((i) => (f.values as ArrayLike<any>)[i]);
          if (f.type === 'time') {
            return { ...f, values: values.map((v: number) => v + shiftMs) };
          }
          if (f.name === 'Line' || f.name === 'body') {
            return { ...f, values: values.map((v: string) => `EXTRA ${v}`) };
          }
          if (f.name === 'tsNs') {
            return { ...f, values: values.map((v: string) => `${v}1`) };
          }
          if (f.name === 'id') {
            return { ...f, values: values.map((v: string) => `${v}-extra`) };
          }
          return { ...f, values };
        }),
      };
      (window as any).__includeResult = [];
      handleIncludeAdditionalLogs(of([extra])).subscribe((r) => (window as any).__includeResult.push(r));
    };
  }, [exploreId, handleIncludeAdditionalLogs]);

  const getLogRowContext = useCallback(
    async (row: LogRowModel, origRow: LogRowModel, options: LogRowContextOptions): Promise<DataQueryResponse> => {
      if (!origRow.dataFrame.refId || !dsInstances[origRow.dataFrame.refId]) {
        return { data: [] };
      }

      const ds = dsInstances[origRow.dataFrame.refId];
      if (!hasLogsContextSupport(ds)) {
        return { data: [] };
      }

      const query = getQuery(logsQueries, origRow, ds);
      return query ? ds.getLogRowContext(row, options, query) : { data: [] };
    },
    [dsInstances, logsQueries]
  );

  const getLogRowContextQuery = useCallback(
    async (row: LogRowModel, options?: LogRowContextOptions, cacheFilters = true): Promise<DataQuery | null> => {
      if (!row.dataFrame.refId || !dsInstances[row.dataFrame.refId]) {
        return null;
      }

      const ds = dsInstances[row.dataFrame.refId];
      if (!hasLogsContextSupport(ds)) {
        return null;
      }

      const query = getQuery(logsQueries, row, ds);
      return query && ds.getLogRowContextQuery ? ds.getLogRowContextQuery(row, options, query, cacheFilters) : null;
    },
    [dsInstances, logsQueries]
  );

  const getLogRowContextUi = useCallback(
    (row: LogRowModel, runContextQuery?: () => void): ReactNode => {
      if (!row.dataFrame.refId || !dsInstances[row.dataFrame.refId]) {
        return <></>;
      }

      const ds = dsInstances[row.dataFrame.refId];
      if (!hasLogsContextSupport(ds)) {
        return <></>;
      }

      const query = getQuery(logsQueries, row, ds);
      return query && hasLogsContextUiSupport(ds) && ds.getLogRowContextUi ? (
        ds.getLogRowContextUi(row, runContextQuery, query)
      ) : (
        <></>
      );
    },
    [dsInstances, logsQueries]
  );

  const showContextToggle = useCallback(
    (row?: LogRowModel): boolean => {
      if (!row?.dataFrame.refId || !dsInstances[row.dataFrame.refId]) {
        return false;
      }
      return hasLogsContextSupport(dsInstances[row.dataFrame.refId]);
    },
    [dsInstances]
  );

  const getFieldLinks = useCallback<GetFieldLinksFn>(
    (field, rowIndex, dataFrame, vars) =>
      getFieldLinksForExplore({ field, rowIndex, splitOpenFn, range, dataFrame, vars }),
    [splitOpenFn, range]
  );

  const logDetailsFilterAvailable = useMemo(
    () =>
      Object.values(dsInstances).some(
        (ds) => ds?.modifyQuery || hasQueryModificationSupport(ds) || hasToggleableQueryFiltersSupport(ds)
      ),
    [dsInstances]
  );

  const filterValueAvailable = useMemo(
    () =>
      Object.values(dsInstances).some(
        (ds) => hasQueryModificationSupport(ds) && ds?.getSupportedQueryModifications().includes('ADD_STRING_FILTER')
      ),
    [dsInstances]
  );

  const filterOutValueAvailable = useMemo(
    () =>
      Object.values(dsInstances).some(
        (ds) =>
          hasQueryModificationSupport(ds) && ds?.getSupportedQueryModifications().includes('ADD_STRING_FILTER_OUT')
      ),
    [dsInstances]
  );

  const loadLogsVolumeData = useCallback(() => {
    loadSupplementaryQueryData(exploreId, SupplementaryQueryType.LogsVolume);
  }, [exploreId, loadSupplementaryQueryData]);

  const onSetLogsVolumeEnabled = useCallback(
    (enabled: boolean) => {
      setSupplementaryQueryEnabled(exploreId, enabled, SupplementaryQueryType.LogsVolume);
    },
    [exploreId, setSupplementaryQueryEnabled]
  );

  if (!logRows) {
    return null;
  }

  return (
    <>
      <LogsCrossFadeTransition visible={isLive}>
        <PanelChrome title={t('explore.logs-container.label-logs', 'Logs')}>
          <LiveTailControls exploreId={exploreId}>
            {(controls) => (
              <LiveLogs
                logRows={logRows}
                timeZone={timeZone}
                stopLive={controls.stop}
                isPaused={isPaused}
                onPause={controls.pause}
                onResume={controls.resume}
                onClear={controls.clear}
                clearedAtIndex={clearedAtIndex}
              />
            )}
          </LiveTailControls>
        </PanelChrome>
      </LogsCrossFadeTransition>
      {!isLive && (
        <Logs
          exploreId={exploreId}
          datasourceType={datasourceInstance?.type}
          logRows={logRows}
          logsMeta={logsMeta}
          logsSeries={logsSeries}
          logsVolumeEnabled={logsVolume.enabled}
          onSetLogsVolumeEnabled={onSetLogsVolumeEnabled}
          logsVolumeData={logsVolume.data}
          logsQueries={logsQueries}
          width={width}
          splitOpen={splitOpenFn}
          loading={loading}
          loadingState={loadingState}
          loadLogsVolumeData={loadLogsVolumeData}
          onChangeTime={onChangeTime}
          loadMoreLogs={handleLoadMoreLogs}
          includeAdditionalLogs={timeMachineEnabled ? handleIncludeAdditionalLogs : undefined}
          logsResultChangeSource={logsResultChangeSource}
          onClickFilterLabel={logDetailsFilterAvailable ? onClickFilterLabel : undefined}
          onClickFilterOutLabel={logDetailsFilterAvailable ? onClickFilterOutLabel : undefined}
          onStartScanning={onStartScanning}
          onStopScanning={onStopScanning}
          absoluteRange={absoluteRange}
          visibleRange={visibleRange}
          timeZone={timeZone}
          scanning={scanning}
          scanRange={range.raw}
          showContextToggle={showContextToggle}
          getRowContext={getLogRowContext}
          getRowContextQuery={getLogRowContextQuery}
          getLogRowContextUi={getLogRowContextUi}
          getFieldLinks={getFieldLinks}
          eventBus={eventBus}
          panelState={panelState}
          logsFrames={logsFrames}
          isFilterLabelActive={logDetailsFilterAvailable ? isFilterLabelActive : undefined}
          range={range}
          onPinLineCallback={onPinLineCallback}
          onClickFilterString={filterValueAvailable ? onClickFilterString : undefined}
          onClickFilterOutString={filterOutValueAvailable ? onClickFilterOutString : undefined}
        />
      )}
    </>
  );
});

function mapStateToProps(state: StoreState, { exploreId }: { exploreId: string }) {
  const explore = state.explore;
  const item: ExploreItemState = explore.panes[exploreId]!;
  const {
    logsResult,
    scanning,
    datasourceInstance,
    isLive,
    isPaused,
    clearedAtIndex,
    range,
    absoluteRange,
    supplementaryQueries,
    logsResultChangeSource,
  } = item;
  const loading = selectIsWaitingForData(exploreId)(state);
  const panelState = item.panelsState;
  const timeZone = getTimeZone(state.user);
  const logsVolume = supplementaryQueries[SupplementaryQueryType.LogsVolume];

  return {
    loading,
    logRows: logsResult?.rows,
    logsMeta: logsResult?.meta,
    logsSeries: logsResult?.series,
    logsQueries: logsResult?.queries,
    visibleRange: logsResult?.visibleRange,
    scanning,
    timeZone,
    datasourceInstance,
    isLive,
    isPaused,
    clearedAtIndex,
    range,
    absoluteRange,
    logsVolume,
    panelState,
    logsFrames: item.queryResponse.logsFrames,
    logsResultChangeSource,
  };
}

const mapDispatchToProps = {
  updateTimeRange,
  loadMoreLogs,
  includeAdditionalLogs,
  loadSupplementaryQueryData,
  setSupplementaryQueryEnabled,
};

const connector = connect(mapStateToProps, mapDispatchToProps);
type PropsFromRedux = ConnectedProps<typeof connector>;

export default connector(LogsContainer);
