import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { Sparkline } from '@grafana/ui';

import { StatPanel, toSparkline } from './StatPanel';
import { type PanelState } from './usePanelSeries';

jest.mock('@grafana/ui', () => ({
  ...jest.requireActual('@grafana/ui'),
  Sparkline: jest.fn(() => <div data-testid="sparkline" />),
}));

const measureMock = jest.fn();

jest.mock('react-use', () => ({
  ...jest.requireActual('react-use'),
  useMeasure: () => measureMock(),
}));

const sparklineMock = jest.mocked(Sparkline);

const data = (values: number[]): PanelState => ({
  status: 'data',
  series: [{ name: 'p95', times: values.map((_, index) => 1000 * (index + 1)), values }],
});

function setup(state: PanelState, props: { tone?: (value: number) => 'neutral' | 'error'; openUrl?: string } = {}) {
  return render(
    <StatPanel
      title="Metrics"
      icon="gf-prometheus"
      caption="p95 latency"
      state={state}
      format={(value) => `${value} ms`}
      emptyText="No latency recorded in this time range"
      openLabel="View metrics"
      {...props}
    />
  );
}

describe('StatPanel', () => {
  beforeEach(() => {
    sparklineMock.mockClear();
    measureMock.mockReturnValue([jest.fn(), { width: 200, height: 40 }]);
  });

  it('shows the latest value of the first series, formatted, under the title and over its caption', () => {
    setup(data([1, 2, 3]));

    expect(screen.getByRole('heading', { name: 'Metrics' })).toBeInTheDocument();
    expect(screen.getByText('3 ms')).toBeInTheDocument();
    expect(screen.getByText('p95 latency')).toBeInTheDocument();
  });

  it('uses the first series when there is more than one', () => {
    setup({
      status: 'data',
      series: [
        { name: 'first', times: [1000], values: [7] },
        { name: 'second', times: [1000], values: [9] },
      ],
    });

    expect(screen.getByText('7 ms')).toBeInTheDocument();
    expect(screen.queryByText('9 ms')).not.toBeInTheDocument();
  });

  it('draws the series as a blue sparkline at the measured width, from zero', () => {
    setup(data([1, 2, 5]));

    expect(screen.getByTestId('sparkline')).toBeInTheDocument();
    const props = sparklineMock.mock.calls[0][0];
    expect(props).toMatchObject({ width: 200, height: 40, config: { color: { mode: 'fixed', fixedColor: 'blue' } } });
    expect(props.sparkline.y.values).toEqual([1, 2, 5]);
    expect(props.sparkline.y.state?.range).toEqual({ min: 0, max: 5, delta: 5 });
  });

  it('draws the sparkline red when the tone of the latest value is error', () => {
    setup(data([0, 4]), { tone: (value) => (value > 0 ? 'error' : 'neutral') });

    expect(sparklineMock.mock.calls[0][0].config).toMatchObject({ color: { fixedColor: 'red' } });
  });

  it('keeps the sparkline blue when the tone of the latest value is neutral', () => {
    setup(data([4, 0]), { tone: (value) => (value > 0 ? 'error' : 'neutral') });

    expect(sparklineMock.mock.calls[0][0].config).toMatchObject({ color: { fixedColor: 'blue' } });
  });

  it('shows the number without a sparkline until the panel has a width', () => {
    measureMock.mockReturnValue([jest.fn(), { width: 0, height: 0 }]);

    setup(data([1, 2, 3]));

    expect(screen.getByText('3 ms')).toBeInTheDocument();
    expect(sparklineMock).not.toHaveBeenCalled();
  });

  it.each([
    { state: { status: 'empty' } as PanelState, text: 'No latency recorded in this time range' },
    { state: { status: 'not-configured' } as PanelState, text: 'Not set up yet' },
    { state: { status: 'unknown', message: 'no access' } as PanelState, text: 'Not measured' },
    { state: { status: 'error', message: 'prom down' } as PanelState, text: 'Not measured' },
  ])('says "$text" for a $state.status panel, with no number and no sparkline', ({ state, text }) => {
    setup(state);

    expect(screen.getByText(text)).toBeInTheDocument();
    expect(screen.queryByText('p95 latency')).not.toBeInTheDocument();
    expect(sparklineMock).not.toHaveBeenCalled();
  });

  it('shows only the loading bar while loading', () => {
    setup({ status: 'loading' });

    expect(screen.getByLabelText('Panel loading bar')).toBeInTheDocument();
    expect(screen.queryByText('p95 latency')).not.toBeInTheDocument();
    expect(screen.queryByText('Not set up yet')).not.toBeInTheDocument();
  });

  it('shows the message of a failed panel in its status when the user hovers it', async () => {
    const user = userEvent.setup();
    setup({ status: 'error', message: 'prom down' });

    await user.hover(screen.getByRole('button', { name: 'Panel status' }));

    expect(await screen.findByText('prom down')).toBeInTheDocument();
  });

  it('has an arrow link to the drilldown app when it has a URL, and none without one', () => {
    const { unmount } = setup(data([1]), { openUrl: '/a/grafana-metricsdrilldown-app/drilldown?x=1' });

    expect(screen.getByRole('link', { name: 'View metrics' })).toHaveAttribute(
      'href',
      '/a/grafana-metricsdrilldown-app/drilldown?x=1'
    );
    unmount();

    setup(data([1]));
    expect(screen.queryByLabelText('View metrics')).not.toBeInTheDocument();
  });
});

describe('toSparkline', () => {
  it.each([
    { values: [2, 5, 3], max: 5 },
    { values: [0, 0], max: 1 },
    { values: [], max: 1 },
    { values: [0.25], max: 0.25 },
  ])('scales $values from zero to $max', ({ values, max }) => {
    expect(toSparkline(values).y.state?.range).toEqual({ min: 0, max, delta: max });
  });
});
