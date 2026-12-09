import { render, screen } from '@testing-library/react';

import {
  type DataFrame,
  type FieldConfigSource,
  type FieldDisplay,
  FieldType,
  LoadingState,
  ReducerID,
  getDefaultTimeRange,
  getLinksSupplier,
  toDataFrame,
  VizOrientation,
} from '@grafana/data';
import { BarGaugeSizing } from '@grafana/schema';

import { getPanelProps } from '../test-utils';

import { GaugePanel } from './GaugePanel';
import { defaultOptions, type Options } from './panelcfg.gen';

jest.mock('@grafana/ui/internal', () => ({
  ...jest.requireActual('@grafana/ui/internal'),
  RadialGauge: ({ values: [value] }: { values: FieldDisplay[] }) => (
    <div
      data-testid="radial-gauge"
      data-min={value.field.min}
      data-max={value.field.max}
      data-percent={value.display.percent}
    >
      {value.display.numeric}
    </div>
  ),
}));

const defaultPanelOptions: Options = {
  ...defaultOptions,
  reduceOptions: { calcs: ['lastNotNull'], values: false },
  orientation: VizOrientation.Auto,
  sizing: BarGaugeSizing.Auto,
  text: {},
} as Options;

function createNumericFrame(values = [42], fieldConfig = {}): DataFrame {
  return toDataFrame({
    fields: [{ name: 'value', type: FieldType.number, values, config: fieldConfig }],
  });
}

function renderGaugePanel(optionsOverrides?: Partial<Options>, dataOverrides?: Partial<{ series: DataFrame[] }>) {
  const props = getPanelProps<Options>(
    { ...defaultPanelOptions, ...optionsOverrides },
    {
      data: {
        state: LoadingState.Done,
        series: [createNumericFrame()],
        timeRange: getDefaultTimeRange(),
        ...dataOverrides,
      },
      fieldConfig: { defaults: {}, overrides: [] } as FieldConfigSource,
      replaceVariables: (v: string) => v,
    }
  );
  return render(<GaugePanel {...props} />);
}

describe('GaugePanel', () => {
  it('renders a RadialGauge for numeric data', () => {
    renderGaugePanel();

    expect(screen.getByTestId('radial-gauge')).toBeInTheDocument();
  });

  it('uses the displayed counts for the automatic gauge range', () => {
    renderGaugePanel(
      { reduceOptions: { calcs: [ReducerID.count], values: false } },
      { series: [createNumericFrame([100, 200]), createNumericFrame([300, 400, 500])] }
    );

    const gauges = screen.getAllByTestId('radial-gauge');
    expect(gauges.map((gauge) => [gauge.textContent, gauge.dataset.min, gauge.dataset.max])).toEqual([
      ['2', '0', '3'],
      ['3', '0', '3'],
    ]);
  });

  it('shows the error view when there is no data', () => {
    renderGaugePanel(undefined, { series: [] });

    expect(screen.queryByTestId('radial-gauge')).not.toBeInTheDocument();
    expect(screen.getByText(/Unable to render/i)).toBeInTheDocument();
  });

  it('renders when the field uses percent units (auto min/max range branch)', () => {
    renderGaugePanel(undefined, { series: [createNumericFrame([50], { unit: 'percent' })] });

    expect(screen.getByTestId('radial-gauge')).toBeInTheDocument();
  });

  it('renders when the field uses percentunit units', () => {
    renderGaugePanel(undefined, { series: [createNumericFrame([0.5], { unit: 'percentunit' })] });

    expect(screen.getByTestId('radial-gauge')).toBeInTheDocument();
  });

  it.each([
    { config: { unit: 'percent' }, delta: 5, min: '0', max: '100', percent: '0.05' },
    { config: { unit: 'percentunit' }, delta: 0.05, min: '0', max: '1', percent: '0.05' },
    { config: { unit: 'percent', max: 20 }, delta: 5, min: '0', max: '20', percent: '0.25' },
    { config: { unit: 'percent', min: 10 }, delta: 55, min: '10', max: '100', percent: '0.5' },
  ])('scales $config.unit deltas against bounds of $min and $max', ({ config, delta, min, max, percent }) => {
    renderGaugePanel(
      { reduceOptions: { calcs: [ReducerID.delta], values: false } },
      { series: [createNumericFrame([0, delta], config)] }
    );

    const gauge = screen.getByTestId('radial-gauge');
    expect(gauge).toHaveAttribute('data-min', min);
    expect(gauge).toHaveAttribute('data-max', max);
    expect(gauge).toHaveAttribute('data-percent', percent);
  });

  it('wraps the gauge in a data-links menu button when the field has multiple links', () => {
    const frameWithLinks = createNumericFrame([42], {
      links: [
        { title: 'Go', url: 'https://example.com' },
        { title: 'Explore', url: 'https://example.com/explore' },
      ],
    });
    const valueField = frameWithLinks.fields[0];
    valueField.getLinks = getLinksSupplier(frameWithLinks, valueField, {}, (v) => v);

    renderGaugePanel(undefined, { series: [frameWithLinks] });

    expect(screen.getByTestId('radial-gauge')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /data links/i })).toBeInTheDocument();
  });
});
