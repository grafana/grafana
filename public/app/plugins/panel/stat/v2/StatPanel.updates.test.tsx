import { fireEvent, render, screen, waitFor } from '@testing-library/react';

import {
  type DataFrame,
  dateTime,
  type FieldConfigSource,
  FieldType,
  LoadingState,
  type PanelProps,
  type TimeRange,
  toDataFrame,
  VizOrientation,
} from '@grafana/data';
import { BigValueGraphMode } from '@grafana/schema';

import { getPanelProps } from '../../test-utils';
import { defaultOptions } from '../panelcfg.gen';

import { StatPanel } from './StatPanel';
import * as prepareChart from './chart/prepareChart';
import { type StatV2Options } from './types';

jest.mock('./chart/prepareChart', () => makeSpyable('./chart/prepareChart'));

const HOUR = 60 * 60 * 1000;

function makeTimeRange(fromHour: number, toHour: number): TimeRange {
  const range = { from: dateTime(fromHour * HOUR), to: dateTime(toHour * HOUR) };
  return { ...range, raw: range };
}

function makeSeries(first: number, last: number): DataFrame[] {
  return ['one', 'two'].map((name) =>
    toDataFrame({
      name,
      fields: [
        { name: 'time', type: FieldType.time, values: [HOUR, 2 * HOUR, 3 * HOUR], config: {} },
        { name, type: FieldType.number, values: [first, 20, last], config: {} },
      ],
    })
  );
}

function setup(options: Partial<StatV2Options> = {}) {
  const timeRange = makeTimeRange(1, 3);
  const props = getPanelProps<StatV2Options>(
    {
      ...defaultOptions,
      reduceOptions: { calcs: ['lastNotNull'], values: false },
      orientation: VizOrientation.Auto,
      text: {},
      graphMode: BigValueGraphMode.Area,
      ...options,
    } as StatV2Options,
    {
      data: { state: LoadingState.Done, series: makeSeries(10, 30), timeRange },
      timeRange,
      timeZone: 'utc',
      width: 800,
      height: 400,
      fieldConfig: { defaults: {}, overrides: [] } as FieldConfigSource,
      replaceVariables: (v: string) => v,
    }
  );
  const { container, rerender } = render(<StatPanel {...props} />);

  return {
    props,
    getPlots: () => Array.from(container.querySelectorAll('.uplot')),
    update: (changes: Partial<PanelProps<StatV2Options>>) => rerender(<StatPanel {...props} {...changes} />),
  };
}

function expectSamePlots(actual: Element[], expected: Element[]) {
  expect(expected).toHaveLength(2);
  expect(actual).toHaveLength(2);
  actual.forEach((plot, i) => expect(plot).toBe(expected[i]));
}

describe('StatPanel v2 updates', () => {
  it('resizes the charts it already has when the panel is resized', async () => {
    const { getPlots, update } = setup();
    const plots = getPlots();

    update({ width: 640 });

    await waitFor(() => expect(plots[0].querySelector('.u-wrap')).toHaveStyle({ width: '296px' }));
    expectSamePlots(getPlots(), plots);
  });

  it('leaves the charts alone while a refresh is loading', () => {
    const { props, getPlots, update } = setup();
    const plots = getPlots();

    update({ data: { ...props.data, state: LoadingState.Loading } });

    expectSamePlots(getPlots(), plots);
  });

  it('draws refreshed data in the charts it already has', () => {
    const { props, getPlots, update } = setup();
    const plots = getPlots();

    update({ data: { ...props.data, series: makeSeries(15, 35) } });

    expect(screen.getAllByText('35')).toHaveLength(2);
    expectSamePlots(getPlots(), plots);
  });

  it('prepares the charts again for new data, but not for a resize or a loading state', () => {
    const prepareChartSource = jest.spyOn(prepareChart, 'prepareChartSource');
    const { props, update } = setup();
    expect(prepareChartSource).toHaveBeenCalledTimes(2);

    update({ width: 640 });
    update({ width: 640, data: { ...props.data, state: LoadingState.Loading } });
    expect(prepareChartSource).toHaveBeenCalledTimes(2);

    update({ width: 640, data: { ...props.data, series: makeSeries(15, 35) } });
    expect(prepareChartSource).toHaveBeenCalledTimes(4);

    prepareChartSource.mockRestore();
  });

  it('shows the refreshed value in a tooltip that is already open', async () => {
    const { props, getPlots, update } = setup();
    const over = getPlots()[0].querySelector('.u-over')!;

    fireEvent.mouseEnter(over, { clientX: 0, clientY: 0 });
    fireEvent.mouseMove(over, { clientX: 0, clientY: 0 });
    expect(await screen.findByText('10')).toBeInTheDocument();

    update({ data: { ...props.data, series: makeSeries(15, 35) } });

    expect(await screen.findByText('15')).toBeInTheDocument();
    expect(screen.queryByText('10')).not.toBeInTheDocument();
  });

  it('follows the time range when only the range changes', () => {
    const { update } = setup({ size: 'large' });
    expect(screen.getAllByText('Jan 1, 03:00')).toHaveLength(2);

    update({ timeRange: makeTimeRange(2, 4) });

    expect(screen.getAllByText('Jan 1, 04:00')).toHaveLength(2);
    expect(screen.queryByText('Jan 1, 03:00')).not.toBeInTheDocument();
  });
});
