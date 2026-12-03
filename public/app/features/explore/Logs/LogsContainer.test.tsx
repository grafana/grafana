import { act, render, screen } from '@testing-library/react';
import { EMPTY, firstValueFrom, Observable, of, Subject } from 'rxjs';
import { TestProvider } from 'test/helpers/TestProvider';

import {
  type DataFrame,
  dateTime,
  EventBusSrv,
  FieldType,
  LoadingState,
  SupplementaryQueryType,
  toDataFrame,
  type TimeRange,
} from '@grafana/data';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { configureStore } from 'app/store/configureStore';
import { type ExploreItemState, type ExplorePanelData } from 'app/types/explore';

import { cancelQueriesAction, setSupplementaryQueryEnabled } from '../state/query';
import { changeRangeAction } from '../state/time';
import { createEmptyQueryResponse, makeExplorePaneState } from '../state/utils';

import { type IncludeAdditionalLogsResult } from './AdaptiveLogsIncludeDroppedLogs';
import { type Logs } from './Logs';
import LogsContainer from './LogsContainer';

type LogsProps = Parameters<typeof Logs>[0];

const mockLogsProps: LogsProps[] = [];

jest.mock('./Logs', () => ({
  Logs: (props: LogsProps) => {
    mockLogsProps.push(props);
    return null;
  },
}));

function getLastLogsProps(): LogsProps {
  return mockLogsProps[mockLogsProps.length - 1];
}

function makeRange(from: number, to: number): TimeRange {
  return { from: dateTime(from), to: dateTime(to), raw: { from: dateTime(from), to: dateTime(to) } };
}

function setup(paneStateOverrides?: Partial<ExploreItemState>) {
  const store = configureStore();
  store.getState().explore.panes = {
    left: makeExplorePaneState({
      range: makeRange(1000, 2000),
      logsResult: { hasUniqueLabels: false, rows: [], series: [] },
      ...paneStateOverrides,
    }),
  };

  const { unmount } = render(
    <TestProvider store={store}>
      <LogsContainer
        exploreId="left"
        width={800}
        syncedTimes={false}
        loadingState={LoadingState.Done}
        onClickFilterLabel={jest.fn()}
        onClickFilterOutLabel={jest.fn()}
        onStartScanning={jest.fn()}
        onStopScanning={jest.fn()}
        eventBus={new EventBusSrv()}
        splitOpenFn={jest.fn()}
        isFilterLabelActive={jest.fn()}
        onClickFilterString={jest.fn()}
        onClickFilterOutString={jest.fn()}
      />
    </TestProvider>
  );

  return { store, unmount };
}

// An include only merges into displayed logs, so the response needs a logsResult and a settled state.
// request is required for processQueryResponse's reducer to apply the dispatch at all. A function because
// combinePanelData mutates the response's series in place.
const displayedLogsResponse = () =>
  ({
    ...createEmptyQueryResponse(),
    state: LoadingState.Done,
    request: { intervalMs: 1000 },
    logsResult: { hasUniqueLabels: false, rows: [], series: [] },
  }) as unknown as ExplorePanelData;

describe('LogsContainer', () => {
  beforeEach(() => {
    mockLogsProps.length = 0;
    setTestFlags({ [FlagKeys.AdaptivelogsEnableTimeMachine]: false });
    // setSupplementaryQueryEnabled persists the flag, which would leak into the next test's initial state
    window.localStorage.clear();
  });

  afterEach(() => {
    act(() => {
      setTestFlags({});
    });
  });

  it('keeps getFieldLinks identity when only the logs volume state changes', () => {
    const { store } = setup();
    const renderCount = mockLogsProps.length;
    const initialGetFieldLinks = getLastLogsProps().getFieldLinks;

    act(() => {
      store.dispatch(setSupplementaryQueryEnabled('left', false, SupplementaryQueryType.LogsVolume));
    });

    expect(mockLogsProps.length).toBeGreaterThan(renderCount);
    expect(getLastLogsProps().logsVolumeEnabled).toBe(false);
    expect(getLastLogsProps().getFieldLinks).toBe(initialGetFieldLinks);
  });

  it('provides a new getFieldLinks when the time range changes', () => {
    const { store } = setup();
    const initialGetFieldLinks = getLastLogsProps().getFieldLinks;
    const newRange = makeRange(3000, 4000);

    act(() => {
      store.dispatch(
        changeRangeAction({ exploreId: 'left', range: newRange, absoluteRange: { from: 3000, to: 4000 } })
      );
    });

    expect(getLastLogsProps().range).toBe(newRange);
    expect(getLastLogsProps().getFieldLinks).not.toBe(initialGetFieldLinks);
  });

  it('never passes includeAdditionalLogs down when the adaptivelogs.enableTimeMachine flag is disabled', () => {
    setTestFlags({ [FlagKeys.AdaptivelogsEnableTimeMachine]: false });
    setup();

    expect(getLastLogsProps().includeAdditionalLogs).toBeUndefined();
  });

  it('wires includeAdditionalLogs through to the real thunk and dispatches the merged result', async () => {
    setTestFlags({ [FlagKeys.AdaptivelogsEnableTimeMachine]: true });
    const { store } = setup({ queryResponse: displayedLogsResponse() });
    // getCorrelations only emits once `correlations` is truthy, or the returned promise never resolves.
    store.getState().explore.panes.left!.correlations = [];
    // A real row (not an empty frame) so the thunk actually has something new to dispatch.
    const newFrame = toDataFrame({
      refId: 'A',
      meta: { preferredVisualisationType: 'logs' },
      fields: [
        { name: 'Time', type: FieldType.time, values: [100] },
        { name: 'Line', type: FieldType.string, values: ['included log line'] },
        { name: 'labels', type: FieldType.other, values: [{}] },
      ],
    });

    let result: IncludeAdditionalLogsResult | undefined;
    await act(async () => {
      result = await firstValueFrom(getLastLogsProps().includeAdditionalLogs!(of([newFrame])));
    });

    expect(result).toEqual({ status: 'success', addedUniqueLogs: 1, totalUniqueLogs: 1 });
    // Confirms the thunk actually dispatched (not just combinePanelData's in-place series mutation) and
    // landed on the right exploreId's pane.
    const pane = store.getState().explore.panes.left!;
    expect(pane.logsResultChangeSource).toBe('includeAdditionalLogs');
    expect(pane.includedAdditionalLogsCount).toBe(1);
    expect(pane.logsResult?.rows).toHaveLength(1);
  });

  it('refuses a second include while one is in flight, and accepts one again once it completes', async () => {
    setTestFlags({ [FlagKeys.AdaptivelogsEnableTimeMachine]: true });
    const { store } = setup({ queryResponse: displayedLogsResponse() });
    store.getState().explore.panes.left!.correlations = [];
    const includeAdditionalLogs = getLastLogsProps().includeAdditionalLogs!;
    const firstFrames$ = new Subject<DataFrame[]>();
    const subscribeToSecondFrames = jest.fn();

    act(() => {
      includeAdditionalLogs(firstFrames$).subscribe();
    });
    let secondResult: IncludeAdditionalLogsResult | undefined;
    await act(async () => {
      secondResult = await firstValueFrom(includeAdditionalLogs(new Observable<DataFrame[]>(subscribeToSecondFrames)));
    });

    expect(secondResult).toEqual({ status: 'cancelled' });
    expect(subscribeToSecondFrames).not.toHaveBeenCalled();

    act(() => {
      firstFrames$.complete();
    });
    let thirdResult: IncludeAdditionalLogsResult | undefined;
    await act(async () => {
      thirdResult = await firstValueFrom(includeAdditionalLogs(of([])));
    });

    expect(thirdResult).toEqual({ status: 'success', addedUniqueLogs: 0, totalUniqueLogs: 0 });
  });

  it('withholds includeAdditionalLogs and disables loading more while an include is in flight, restoring both once it ends', () => {
    setTestFlags({ [FlagKeys.AdaptivelogsEnableTimeMachine]: true });
    setup();
    const frames$ = new Subject<DataFrame[]>();

    act(() => {
      getLastLogsProps().includeAdditionalLogs!(frames$).subscribe();
    });

    expect(getLastLogsProps().includeAdditionalLogs).toBeUndefined();
    render(<>{getLastLogsProps().loadMoreDisabledMessage}</>);
    expect(screen.getByText(/Including additional logs/)).toBeInTheDocument();

    act(() => {
      frames$.complete();
    });

    expect(getLastLogsProps().includeAdditionalLogs).toEqual(expect.any(Function));
    expect(getLastLogsProps().loadMoreDisabledMessage).toBeUndefined();
  });

  it('withholds includeAdditionalLogs while the pane is loading, restoring it once the pane settles', () => {
    setTestFlags({ [FlagKeys.AdaptivelogsEnableTimeMachine]: true });
    const { store } = setup({ queryResponse: { ...createEmptyQueryResponse(), state: LoadingState.Loading } });

    expect(getLastLogsProps().includeAdditionalLogs).toBeUndefined();

    act(() => {
      store.dispatch(cancelQueriesAction({ exploreId: 'left' }));
    });

    expect(getLastLogsProps().includeAdditionalLogs).toEqual(expect.any(Function));
  });

  it('cancels an in-flight include when it unmounts, unsubscribing frames$', () => {
    setTestFlags({ [FlagKeys.AdaptivelogsEnableTimeMachine]: true });
    const { unmount } = setup();
    const teardownFrames = jest.fn();
    const results: IncludeAdditionalLogsResult[] = [];

    act(() => {
      getLastLogsProps().includeAdditionalLogs!(new Observable<DataFrame[]>(() => teardownFrames)).subscribe((result) =>
        results.push(result)
      );
    });
    unmount();

    expect(results).toEqual([{ status: 'cancelled' }]);
    expect(teardownFrames).toHaveBeenCalledTimes(1);
  });

  it('reports cancelled when frames$ completes without emitting', async () => {
    setTestFlags({ [FlagKeys.AdaptivelogsEnableTimeMachine]: true });
    setup();

    let result: IncludeAdditionalLogsResult | undefined;
    await act(async () => {
      result = await firstValueFrom(getLastLogsProps().includeAdditionalLogs!(EMPTY));
    });

    expect(result).toEqual({ status: 'cancelled' });
  });
});
