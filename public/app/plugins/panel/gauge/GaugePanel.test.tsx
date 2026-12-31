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
import { usePanelNotices } from '@grafana/ui/unstable';

import { getPanelProps } from '../test-utils';

import { GaugePanel } from './GaugePanel';
import { defaultOptions, type Options } from './panelcfg.gen';

jest.mock('@grafana/ui/unstable', () => ({
  ...jest.requireActual('@grafana/ui/unstable'),
  usePanelNotices: jest.fn(() => ({})),
}));

jest.mock('./RadialGauge/RadialGauge', () => ({
  RadialGauge: ({
    values: [value],
    neutral,
    width,
    height,
  }: {
    values: FieldDisplay[];
    neutral?: number;
    width: number;
    height: number;
  }) => (
    <div
      data-testid="radial-gauge"
      data-width={width}
      data-height={height}
      data-neutral={neutral}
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

function getGaugeProps(optionsOverrides?: Partial<Options>, dataOverrides?: Partial<{ series: DataFrame[] }>) {
  return getPanelProps<Options>(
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
}

function renderGaugePanel(optionsOverrides?: Partial<Options>, dataOverrides?: Partial<{ series: DataFrame[] }>) {
  return render(<GaugePanel {...getGaugeProps(optionsOverrides, dataOverrides)} />);
}

describe('GaugePanel', () => {
  it('renders a RadialGauge for numeric data', () => {
    renderGaugePanel();

    expect(screen.getByTestId('radial-gauge')).toBeInTheDocument();
  });

  it.each([0, -12.5, '3.75'])('uses a numeric neutral value of %s', (neutral) => {
    renderGaugePanel({ neutral });

    expect(screen.getByTestId('radial-gauge')).toHaveAttribute('data-neutral', String(neutral));
    expect(usePanelNotices).toHaveBeenLastCalledWith([]);
  });

  it('updates neutral when the dashboard variable changes', () => {
    const props = getGaugeProps({ neutral: '${target}' });
    let target = ' -2.5 ';
    props.replaceVariables = (value) => (value === '${target}' ? target : value);
    const { rerender } = render(<GaugePanel {...props} />);

    expect(screen.getByTestId('radial-gauge')).toHaveAttribute('data-neutral', '-2.5');

    target = '0';
    rerender(<GaugePanel {...props} renderCounter={2} />);

    expect(screen.getByTestId('radial-gauge')).toHaveAttribute('data-neutral', '0');
  });

  it.each([undefined, '', '  '])('uses the minimum without warning for neutral %s', (neutral) => {
    renderGaugePanel({ neutral });

    expect(screen.getByTestId('radial-gauge')).not.toHaveAttribute('data-neutral');
    expect(usePanelNotices).toHaveBeenLastCalledWith([]);
  });

  it('reserves only the inline warning height and restores the full gauge when corrected', () => {
    jest.mocked(usePanelNotices).mockReturnValueOnce(undefined).mockReturnValueOnce(undefined);
    const props = { ...getGaugeProps({ neutral: 'invalid' }), width: 160, height: 100 };
    const { rerender } = render(<GaugePanel {...props} />);

    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('Neutral value must be a single finite number');
    expect(alert).toHaveStyle({ height: '24px', whiteSpace: 'nowrap', overflow: 'hidden' });
    const gauge = screen.getByTestId('radial-gauge');
    expect(gauge).not.toHaveAttribute('data-neutral');
    expect(gauge).toHaveAttribute('data-width', '160');
    expect(gauge).toHaveAttribute('data-height', '76');

    rerender(<GaugePanel {...props} options={{ ...props.options, neutral: 0 }} renderCounter={2} />);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByTestId('radial-gauge')).toHaveAttribute('data-height', '100');
  });

  it('bounds the inline warning when there is no room for the gauge', () => {
    jest.mocked(usePanelNotices).mockReturnValueOnce(undefined);
    render(<GaugePanel {...getGaugeProps({ neutral: 'invalid' })} width={32} height={12} />);

    expect(screen.getByRole('alert')).toHaveStyle({ height: '12px' });
    expect(screen.queryByTestId('radial-gauge')).not.toBeInTheDocument();
  });

  it.each(['$target', '12ms', '1,2', 'Infinity', 'NaN'])(
    'falls back to the gauge minimum when neutral resolves to "%s"',
    (target) => {
      const props = getGaugeProps({ neutral: '$target' });
      props.replaceVariables = (value) => (value === '$target' ? target : value);
      const { rerender } = render(<GaugePanel {...props} />);

      expect(screen.getByTestId('radial-gauge')).not.toHaveAttribute('data-neutral');
      expect(usePanelNotices).toHaveBeenLastCalledWith([
        { id: 'invalid-neutral', severity: 'warning', text: expect.stringContaining('Using the gauge minimum') },
      ]);
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
      expect(screen.getByTestId('radial-gauge')).toHaveAttribute('data-height', String(props.height));

      props.replaceVariables = (value) => (value === '$target' ? '0' : value);
      rerender(<GaugePanel {...props} renderCounter={2} />);
      expect(usePanelNotices).toHaveBeenLastCalledWith([]);
      expect(screen.getByTestId('radial-gauge')).toHaveAttribute('data-neutral', '0');
    }
  );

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

    const { container } = renderGaugePanel(undefined, { series: [frameWithLinks] });

    const button = screen.getByRole('button', { name: /data links/i });
    expect(button).toContainElement(screen.getByTestId('radial-gauge'));
    expect(button).toHaveStyle({ padding: '0px' });
    expect(container.firstElementChild).not.toHaveStyle({ overflow: 'hidden' });
  });
});
