import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { FieldMatcherID } from '@grafana/data';
import { PanelRenderer } from '@grafana/runtime';

import { buildFieldConfig, buildPanelData, SeriesPanel, type SeriesAppearance } from './SeriesPanel';
import { type PanelSeries } from './panelClient';
import { type PanelState } from './usePanelSeries';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  PanelRenderer: jest.fn(() => <div data-testid="chart" />),
}));

const measureMock = jest.fn();

jest.mock('react-use', () => ({
  ...jest.requireActual('react-use'),
  useMeasure: () => measureMock(),
}));

const rendererMock = jest.mocked(PanelRenderer);

const bars: SeriesAppearance = {
  unit: 'short',
  draw: 'bars',
  order: ['ok', 'error'],
  labels: { ok: 'OK', error: 'Error' },
  colors: { ok: 'blue', error: 'red' },
};
const line: SeriesAppearance = { unit: 's', draw: 'line' };

const series = (name: string, times: number[], values: number[]): PanelSeries => ({ name, times, values });

function setup(state: PanelState, appearance = bars, openUrl?: string) {
  return render(
    <SeriesPanel
      title="Traces"
      icon="gf-traces"
      subtitle="Spans by status"
      state={state}
      appearance={appearance}
      emptyText="No server or consumer spans in the last hour"
      openLabel="View traces"
      openUrl={openUrl}
    />
  );
}

describe('SeriesPanel', () => {
  beforeEach(() => {
    rendererMock.mockClear();
    measureMock.mockReturnValue([jest.fn(), { width: 300, height: 170 }]);
  });

  it('draws no chart until the panel has a width', () => {
    measureMock.mockReturnValue([jest.fn(), { width: 0, height: 0 }]);

    setup({ status: 'data', series: [series('ok', [1000], [3])] });

    expect(rendererMock).not.toHaveBeenCalled();
  });

  it('draws the series as a time series panel at the chart width', () => {
    setup({ status: 'data', series: [series('ok', [1000, 2000], [3, 4])] });

    expect(screen.getByText('Traces')).toBeInTheDocument();
    expect(screen.getByText('Spans by status')).toBeInTheDocument();
    expect(screen.getByTestId('chart')).toBeInTheDocument();
    expect(rendererMock).toHaveBeenCalledTimes(1);
    expect(rendererMock.mock.calls[0][0]).toMatchObject({ pluginId: 'timeseries', width: 300, height: 170 });
  });

  it.each([
    { status: 'not-configured' as const, text: 'Not set up yet' },
    { status: 'empty' as const, text: 'No server or consumer spans in the last hour' },
    { status: 'unknown' as const, message: 'no access', text: 'Not measured' },
    { status: 'error' as const, message: 'tempo down', text: 'Not measured' },
  ])('says "$text" for a $status panel and draws no chart', ({ text, ...state }) => {
    setup(state as PanelState);

    expect(screen.getByText(text)).toBeInTheDocument();
    expect(screen.queryByTestId('chart')).not.toBeInTheDocument();
    expect(rendererMock).not.toHaveBeenCalled();
  });

  it.each([
    { status: 'error' as const, message: 'tempo down' },
    { status: 'unknown' as const, message: 'no access' },
  ])('shows the $status message in the panel status when the user hovers it', async ({ message, status }) => {
    const user = userEvent.setup();
    setup({ status, message });

    await user.hover(screen.getByRole('button', { name: 'Panel status' }));

    expect(await screen.findByText(message)).toBeInTheDocument();
  });

  it('has no panel status for a panel that is not an error', () => {
    setup({ status: 'empty' });

    expect(screen.queryByLabelText('Panel loading bar')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Panel status' })).not.toBeInTheDocument();
  });

  it('shows neither a chart nor a message while loading', () => {
    setup({ status: 'loading' });
    expect(screen.getByLabelText('Panel loading bar')).toBeInTheDocument();

    expect(screen.queryByTestId('chart')).not.toBeInTheDocument();
    expect(screen.queryByText('Not set up yet')).not.toBeInTheDocument();
    expect(screen.queryByText('Not measured')).not.toBeInTheDocument();
  });

  it('links to the drilldown app when it has a URL, and has no link without one', () => {
    const { unmount } = setup({ status: 'empty' }, bars, '/a/grafana-exploretraces-app/explore?x=1');

    expect(screen.getByRole('link', { name: 'View traces' })).toHaveAttribute(
      'href',
      '/a/grafana-exploretraces-app/explore?x=1'
    );
    unmount();

    setup({ status: 'empty' });
    expect(screen.queryByText('View traces')).not.toBeInTheDocument();
  });
});

describe('buildPanelData', () => {
  it('puts the series on one time axis in the stack order, with their labels', () => {
    const data = buildPanelData([series('error', [1000, 2000], [1, 2]), series('ok', [1000, 2000], [5, 6])], bars);

    expect(data.series[0].fields.map((field) => field.name)).toEqual(['Time', 'OK', 'Error']);
    expect(data.series[0].fields.map((field) => field.values)).toEqual([
      [1000, 2000],
      [5, 6],
      [1, 2],
    ]);
  });

  it('counts a point a stacked bar series lacks as zero', () => {
    const data = buildPanelData([series('ok', [1000, 2000], [5, 6]), series('error', [2000], [2])], bars);

    expect(data.series[0].fields.map((field) => field.values)).toEqual([
      [1000, 2000],
      [5, 6],
      [0, 2],
    ]);
  });

  it('leaves a gap where a line series lacks a point', () => {
    const data = buildPanelData([series('a', [1000, 2000], [5, 6]), series('b', [2000], [2])], line);

    expect(data.series[0].fields.map((field) => field.values)).toEqual([
      [1000, 2000],
      [5, 6],
      [null, 2],
    ]);
  });

  it('keeps series that are not in the order after the ones that are, and sets the time range to the data', () => {
    const data = buildPanelData([series('other', [3000], [1]), series('ok', [1000], [1])], bars);

    expect(data.series[0].fields.map((field) => field.name)).toEqual(['Time', 'OK', 'other']);
    expect(data.timeRange.from.valueOf()).toBe(1000);
    expect(data.timeRange.to.valueOf()).toBe(3000);
  });
});

describe('buildFieldConfig', () => {
  it('stacks bars in one group with the unit and fixed colors for the series that have one', () => {
    const config = buildFieldConfig([series('ok', [1], [1]), series('other', [1], [1])], bars);

    expect(config.defaults.unit).toBe('short');
    expect(config.defaults.custom).toMatchObject({ drawStyle: 'bars', stacking: { mode: 'normal', group: 'A' } });
    expect(config.overrides).toEqual([
      {
        matcher: { id: FieldMatcherID.byName, options: 'OK' },
        properties: [{ id: 'color', value: { mode: 'fixed', fixedColor: 'blue' } }],
      },
    ]);
  });

  it('draws a line without stacking, in the unit it is given', () => {
    const config = buildFieldConfig([series('a', [1], [1])], line);

    expect(config.defaults.unit).toBe('s');
    expect(config.defaults.custom).toEqual({ drawStyle: 'line', fillOpacity: 10, lineWidth: 2 });
    expect(config.overrides).toEqual([]);
  });
});
