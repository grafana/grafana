import { render, screen } from '@testing-library/react';

import {
  createTheme,
  type DataFrame,
  type FieldConfigSource,
  FieldType,
  LoadingState,
  getDefaultTimeRange,
  ReducerID,
  ThresholdsMode,
  toDataFrame,
  VizOrientation,
} from '@grafana/data';
import { BigValueGraphMode, BigValueTextMode } from '@grafana/schema';

import { getPanelProps } from '../test-utils';

import { StatPanel as StatPanelV1 } from './StatPanel';
import { defaultOptions, type Options } from './panelcfg.gen';
import { StatPanel as StatPanelV2 } from './v2/StatPanel';

const defaultPanelOptions: Options = {
  ...defaultOptions,
  reduceOptions: { calcs: ['lastNotNull'], values: false },
  orientation: VizOrientation.Auto,
  text: {},
} as Options;

function createNumericFrame(values = [10, 20, 30], fieldOverrides = {}): DataFrame {
  return toDataFrame({
    fields: [{ name: 'value', type: FieldType.number, values, config: {}, ...fieldOverrides }],
  });
}

function createTimeSeriesFrame(values = [10, 20, 30]): DataFrame {
  return toDataFrame({
    fields: [
      { name: 'time', type: FieldType.time, values: values.map((_, i) => i + 1), config: {} },
      { name: 'value', type: FieldType.number, values, config: {} },
    ],
  });
}

describe.each([
  ['v1', StatPanelV1],
  ['v2', StatPanelV2],
] as const)('StatPanel %s', (version, StatPanel) => {
  // The v2 layout shell has no text mode, chart or comparison yet. Those return in later steps of the
  // v2 stack, which should turn these back into regular tests.
  const itUntilV2Parity = version === 'v2' ? it.skip : it;

  function renderStatPanel(
    optionsOverrides?: Partial<Options>,
    dataOverrides?: Partial<{ series: DataFrame[] }>,
    fieldConfig?: Partial<FieldConfigSource>,
    propOverrides?: Partial<{ title: string }>
  ) {
    const props = getPanelProps<Options>(
      { ...defaultPanelOptions, ...optionsOverrides },
      {
        data: {
          state: LoadingState.Done,
          series: [createNumericFrame()],
          timeRange: getDefaultTimeRange(),
          ...dataOverrides,
        },
        fieldConfig: { defaults: {}, overrides: [], ...fieldConfig } as FieldConfigSource,
        replaceVariables: (v: string) => v,
        ...propOverrides,
      }
    );
    return render(<StatPanel {...props} />);
  }

  it('renders the reduced value for numeric data', () => {
    renderStatPanel();

    // lastNotNull of [10, 20, 30]
    expect(screen.getByText('30')).toBeInTheDocument();
  });

  itUntilV2Parity('colors a counter delta using its reduced range', () => {
    const frame = createNumericFrame([990, 1000], {
      config: {
        thresholds: {
          mode: ThresholdsMode.Percentage,
          steps: [
            { color: 'green', value: -Infinity },
            { color: 'red', value: 75 },
          ],
        },
      },
    });
    renderStatPanel({ reduceOptions: { calcs: [ReducerID.delta], values: false } }, { series: [frame] });

    const value = screen.getByText('10').closest('[style*="color:"]');
    expect(value).toHaveStyle({ color: createTheme().visualization.getColorByName('red') });
  });

  it('renders the field name when textMode Auto resolves to ValueAndName via displayName', () => {
    // The getTextMode branch keys off the panel-level fieldConfig.defaults.displayName, while the
    // rendered title comes from the field's own config (overrides are applied upstream in real usage).
    const frame = createNumericFrame([10, 20, 30], { config: { displayName: 'My Metric' } });

    renderStatPanel(undefined, { series: [frame] }, { defaults: { displayName: 'My Metric' } });

    expect(screen.getByText('My Metric')).toBeInTheDocument();
    expect(screen.getByText('30')).toBeInTheDocument();
  });

  it('renders without configured min/max by auto-calculating the numeric range', () => {
    // No min/max on the field config exercises the findNumericFieldMinMax branch in getValues.
    renderStatPanel(undefined, { series: [createNumericFrame([5, 15, 25])] });

    expect(screen.getByText('25')).toBeInTheDocument();
  });

  it('still renders the value when the field carries data links', () => {
    const frameWithLinks = createNumericFrame([42], {
      config: { links: [{ title: 'Go', url: 'https://example.com' }] },
    });

    renderStatPanel(undefined, { series: [frameWithLinks] });

    expect(screen.getByText('42')).toBeInTheDocument();
  });

  it('shows the field name when textMode Auto resolves to ValueAndName because the panel has no title', () => {
    // Auto + empty title (and no displayName) is the second getTextMode branch → ValueAndName.
    const frame = createNumericFrame([10, 20, 30], { name: 'requests' });

    renderStatPanel({ textMode: BigValueTextMode.Auto }, { series: [frame] }, undefined, { title: '' });

    expect(screen.getByText('requests')).toBeInTheDocument();
    expect(screen.getByText('30')).toBeInTheDocument();
  });

  itUntilV2Parity('renders no value text when textMode is None', () => {
    renderStatPanel({ textMode: BigValueTextMode.None });

    expect(screen.queryByText('30')).not.toBeInTheDocument();
  });

  itUntilV2Parity('renders a sparkline chart alongside the value when graphMode is Area', () => {
    // A time + number frame produces a sparkline, exercising the sparkline.timeRange branch.
    const frame = createTimeSeriesFrame();

    const { container } = renderStatPanel({ graphMode: BigValueGraphMode.Area }, { series: [frame] });

    expect(screen.getByText('30')).toBeInTheDocument();
    // The Area graph mode draws the sparkline into a uPlot chart.
    expect(container.querySelector('.uplot')).toBeInTheDocument();
  });

  it('renders no sparkline chart when graphMode is None', () => {
    const frame = createTimeSeriesFrame();

    const { container } = renderStatPanel({ graphMode: BigValueGraphMode.None }, { series: [frame] });

    expect(screen.getByText('30')).toBeInTheDocument();
    expect(container.querySelector('.uplot')).not.toBeInTheDocument();
  });

  itUntilV2Parity('renders the value with percent change enabled', () => {
    const frame = createTimeSeriesFrame();

    renderStatPanel({ showPercentChange: true }, { series: [frame] });

    expect(screen.getByText('30')).toBeInTheDocument();
    // diffperc of [10, 20, 30] is (30 - 10) / 10 = 200%
    expect(screen.getByText('200%')).toBeInTheDocument();
  });

  it('renders each row when reduceOptions.values is true', () => {
    renderStatPanel({ reduceOptions: { calcs: [], values: true } });

    expect(screen.getByText('10')).toBeInTheDocument();
    expect(screen.getByText('20')).toBeInTheDocument();
    expect(screen.getByText('30')).toBeInTheDocument();
  });
});
