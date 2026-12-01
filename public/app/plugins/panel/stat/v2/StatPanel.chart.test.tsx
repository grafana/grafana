import { render, screen } from '@testing-library/react';

import {
  type DataFrame,
  type FieldConfigSource,
  FieldType,
  LoadingState,
  getDefaultTimeRange,
  toDataFrame,
  VizOrientation,
} from '@grafana/data';
import { BigValueGraphMode } from '@grafana/schema';

import { getPanelProps } from '../../test-utils';
import { defaultOptions } from '../panelcfg.gen';

import { StatPanel } from './StatPanel';
import { type StatV2Options } from './types';

const singleValueFrame: DataFrame = toDataFrame({
  fields: [
    { name: 'time', type: FieldType.time, values: [1], config: {} },
    { name: 'value', type: FieldType.number, values: [10], config: {} },
  ],
});

const frame: DataFrame = toDataFrame({
  fields: [
    { name: 'time', type: FieldType.time, values: [1, 2, 3], config: {} },
    { name: 'value', type: FieldType.number, values: [10, 20, 30], config: {} },
  ],
});

function renderPanel(options: Partial<StatV2Options>, series: DataFrame[] = [frame]) {
  const props = getPanelProps<StatV2Options>(
    {
      ...defaultOptions,
      reduceOptions: { calcs: ['lastNotNull'], values: false },
      orientation: VizOrientation.Auto,
      text: {},
      ...options,
    } as StatV2Options,
    {
      data: { state: LoadingState.Done, series, timeRange: getDefaultTimeRange() },
      fieldConfig: { defaults: {}, overrides: [] } as FieldConfigSource,
      replaceVariables: (v: string) => v,
    }
  );
  return render(<StatPanel {...props} />);
}

describe('StatPanel v2 chart', () => {
  it('draws no chart when the graph mode is none', () => {
    renderPanel({ graphMode: BigValueGraphMode.None });

    expect(screen.queryByTestId('stat-chart')).not.toBeInTheDocument();
  });

  it.each([BigValueGraphMode.Line, BigValueGraphMode.Area])('draws a chart for graph mode %s', (graphMode) => {
    renderPanel({ graphMode });

    expect(screen.getByTestId('stat-chart')).toBeInTheDocument();
  });

  it.each(['wide', 'tall'] as const)('draws the chart on a large %s panel', (layout) => {
    renderPanel({ graphMode: BigValueGraphMode.Area, size: 'large', layout });

    expect(screen.getByTestId('stat-chart')).toBeInTheDocument();
  });

  it('does not draw a chart for a single value', () => {
    renderPanel({ graphMode: BigValueGraphMode.Area }, [singleValueFrame]);

    expect(screen.queryByTestId('stat-chart')).not.toBeInTheDocument();
  });
});
