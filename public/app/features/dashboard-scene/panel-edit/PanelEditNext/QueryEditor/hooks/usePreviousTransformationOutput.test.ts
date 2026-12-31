import { act, renderHook } from '@testing-library/react';
import { Observable, of, Subject } from 'rxjs';

import { type DataFrame, transformDataFrame } from '@grafana/data';
import { DataTopic } from '@grafana/schema';

import { makeFrames, makeTransformation } from './testUtils';
import { usePreviousTransformationOutput } from './usePreviousTransformationOutput';
import { NO_CONFIGS } from './useTransformedFrames';

jest.mock('@grafana/data', () => ({
  ...jest.requireActual('@grafana/data'),
  transformDataFrame: jest.fn(),
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getTemplateSrv: () => ({ replace: (v: string) => v }),
}));

const mockTransformDataFrame = jest.mocked(transformDataFrame);

describe('usePreviousTransformationOutput', () => {
  const queryData = makeFrames(['A-series', 'B-series']);
  const pipelineOutput = makeFrames(['joined']);

  beforeEach(() => {
    jest.clearAllMocks();

    mockTransformDataFrame.mockReturnValue(
      new Observable((subscriber) => {
        subscriber.next(pipelineOutput);
      })
    );
  });

  it('lists the query frames for the first transformation when nothing precedes it', () => {
    const transformations = [makeTransformation('joinByField'), makeTransformation('organize')];

    const { result } = renderHook(() =>
      usePreviousTransformationOutput({
        selectedTransformation: transformations[0],
        transformations,
        systemTransformations: NO_CONFIGS,
        queryData,
      })
    );

    expect(result.current).toEqual(queryData);
    expect(mockTransformDataFrame).not.toHaveBeenCalled();
  });

  it('runs every user transformation preceding the selected one', () => {
    const transformations = [
      makeTransformation('joinByField'),
      makeTransformation('organize'),
      makeTransformation('filterByValue'),
    ];

    const { result } = renderHook(() =>
      usePreviousTransformationOutput({
        selectedTransformation: transformations[2],
        transformations,
        systemTransformations: NO_CONFIGS,
        queryData,
      })
    );

    expect(mockTransformDataFrame).toHaveBeenCalledWith(
      [transformations[0].transformConfig, transformations[1].transformConfig],
      queryData,
      expect.any(Object)
    );
    expect(mockTransformDataFrame).toHaveBeenCalledTimes(1);
    expect(result.current).toEqual(pipelineOutput);
  });

  it('adds an empty frame for a requested refId the query returned nothing for', () => {
    const transformations = [makeTransformation('joinByField')];
    // Hoisted out of the render callback: every option is an effect dep, so a fresh literal per
    // render would re-run the pipeline and set state forever.
    const returnedFrames: DataFrame[] = [{ refId: 'A', name: 'A-series', fields: [], length: 0 }];
    const queryTargets = [{ refId: 'A' }, { refId: 'B' }];

    const { result } = renderHook(() =>
      usePreviousTransformationOutput({
        selectedTransformation: transformations[0],
        transformations,
        systemTransformations: NO_CONFIGS,
        queryData: returnedFrames,
        queryTargets,
      })
    );

    // B is pickable in the filter even though it returned no data, so a user can filter it out ahead
    // of a refresh that does return some.
    expect(result.current).toEqual([
      { refId: 'A', name: 'A-series', fields: [], length: 0 },
      { refId: 'B', fields: [], length: 0 },
    ]);
  });

  it('does not add back a query whose frames an earlier transformation consumed', () => {
    const transformations = [makeTransformation('organize')];
    const returnedFrames: DataFrame[] = [
      { refId: 'A', fields: [], length: 0 },
      { refId: 'B', fields: [], length: 0 },
    ];
    const combined: DataFrame[] = [{ refId: 'C', fields: [], length: 0 }];
    const queryTargets = [{ refId: 'A' }, { refId: 'B' }, { refId: 'missing' }];
    const systemTransformations = [jest.fn()];
    mockTransformDataFrame.mockReturnValue(of(combined));

    const { result } = renderHook(() =>
      usePreviousTransformationOutput({
        selectedTransformation: transformations[0],
        transformations,
        systemTransformations,
        queryData: returnedFrames,
        queryTargets,
      })
    );

    // A and B are gone by this stage, so a filter on either matches nothing.
    expect(result.current.map(({ refId }) => refId)).toEqual(['C', 'missing']);
  });

  it('keeps offering a query that starts returning until the replay has caught up', () => {
    const transformations = [makeTransformation('organize')];
    const systemTransformations = [jest.fn()];
    const queryTargets = [{ refId: 'A' }, { refId: 'B' }];
    const frame = (refId: string): DataFrame => ({ refId, fields: [], length: 0 });
    const replay = new Subject<DataFrame[]>();
    mockTransformDataFrame.mockReturnValue(replay);

    const { result, rerender } = renderHook(
      ({ queryData }: { queryData: DataFrame[] }) =>
        usePreviousTransformationOutput({
          selectedTransformation: transformations[0],
          transformations,
          systemTransformations,
          queryData,
          queryTargets,
        }),
      { initialProps: { queryData: [frame('A')] } }
    );
    const refIds = () => result.current.map(({ refId }) => refId);

    act(() => replay.next([frame('A')]));
    expect(refIds()).toEqual(['A', 'B']);

    // B has returned, but the output shown is still the one from before it did.
    rerender({ queryData: [frame('A'), frame('B')] });
    expect(refIds()).toEqual(['A', 'B']);

    act(() => replay.next([frame('C')]));
    expect(refIds()).toEqual(['C']);
  });

  it('replays only annotation-topic transformations and adds no requested refIds ahead of an annotation-topic one', () => {
    const transformations = [
      makeTransformation('organize'),
      makeTransformation('filterByRefId', { topic: DataTopic.Annotations }),
      makeTransformation('filterFieldsByName', { topic: DataTopic.Annotations }),
    ];
    // Requested refIds belong to series queries, so none of them should be offered for annotations.
    const queryTargets = [{ refId: 'A' }];

    const { result } = renderHook(() =>
      usePreviousTransformationOutput({
        selectedTransformation: transformations[2],
        transformations,
        systemTransformations: NO_CONFIGS,
        queryData,
        queryTargets,
      })
    );

    expect(mockTransformDataFrame).toHaveBeenCalledWith(
      [transformations[1].transformConfig],
      queryData,
      expect.any(Object)
    );
    expect(result.current).toEqual(pipelineOutput);
  });

  it('offers nothing for a transformation the pipeline does not contain', () => {
    // A transformation just removed from the list still renders for a frame before its editor closes,
    // and `findIndex` answering -1 for it must not be read as "first in the pipeline".
    const transformations = [makeTransformation('joinByField'), makeTransformation('organize')];

    const { result } = renderHook(() =>
      usePreviousTransformationOutput({
        selectedTransformation: makeTransformation('removed'),
        transformations,
        systemTransformations: NO_CONFIGS,
        queryData,
      })
    );

    expect(result.current).toEqual([]);
    expect(mockTransformDataFrame).not.toHaveBeenCalled();
  });

  it('runs the plugin-registered transformations ahead of the preceding user ones', () => {
    // The filter matcher runs against the frames the pipeline actually produces. These run ahead of
    // every user transformation, so a picker built without them lists frames that no longer exist by
    // the time the filter is applied. Which configs precede which is `precedingTransformations`'
    // own concern; this only pins that they reach it.
    const systemTransformations = [jest.fn()];
    const transformations = [makeTransformation('joinByField'), makeTransformation('organize')];

    renderHook(() =>
      usePreviousTransformationOutput({
        selectedTransformation: transformations[1],
        transformations,
        systemTransformations,
        queryData,
      })
    );

    expect(mockTransformDataFrame).toHaveBeenCalledWith(
      [...systemTransformations, transformations[0].transformConfig],
      queryData,
      expect.any(Object)
    );
  });

  it('cleans up the subscription when the component unmounts', () => {
    const unsubscribe = jest.fn();
    mockTransformDataFrame.mockReturnValue(
      new Observable((subscriber) => {
        subscriber.next(pipelineOutput);
        return unsubscribe;
      })
    );

    const transformations = [makeTransformation('joinByField'), makeTransformation('organize')];

    const { unmount } = renderHook(() =>
      usePreviousTransformationOutput({
        selectedTransformation: transformations[1],
        transformations,
        systemTransformations: NO_CONFIGS,
        queryData,
      })
    );

    unmount();

    expect(unsubscribe).toHaveBeenCalled();
  });
});
