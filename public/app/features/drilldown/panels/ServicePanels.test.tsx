import { act, render, screen, within } from '@testing-library/react';
import { type ReactElement } from 'react';

import { PanelRenderer } from '@grafana/runtime';
import { Sparkline } from '@grafana/ui';

import { type TargetFilter } from '../telemetry/mapEntityToFilters';
import { type ServiceTargets } from '../telemetry/useSignalTargets';

import { ServicePanels } from './ServicePanels';
import { type PanelState, type PanelStates } from './usePanelSeries';

const NAMES: Record<string, string> = {
  'tempo-1': 'Tempo Ops',
  'prom-1': 'Prom Ops',
  'loki-1': 'Loki Ops',
  'pyro-1': 'Pyroscope Ops',
};

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  PanelRenderer: jest.fn(() => <div data-testid="chart" />),
  getDataSourceInstanceSettings: jest.fn(async (uid: string) => (NAMES[uid] ? { name: NAMES[uid] } : undefined)),
}));

jest.mock('@grafana/ui', () => ({
  ...jest.requireActual('@grafana/ui'),
  Sparkline: jest.fn(() => <div data-testid="sparkline" />),
}));

jest.mock('react-use', () => ({
  ...jest.requireActual('react-use'),
  useMeasure: () => [jest.fn(), { width: 300, height: 170 }],
}));

// The panels read the data source names asynchronously. Rendering inside act lets that state settle first.
async function renderPanels(ui: ReactElement) {
  let result: ReturnType<typeof render>;
  await act(async () => {
    result = render(ui);
  });
  return result!;
}

const rendererMock = jest.mocked(PanelRenderer);
const sparklineMock = jest.mocked(Sparkline);

const label = (key: string, value: string): TargetFilter => ({ key, value, operator: '=', kind: 'label' });
const field = (key: string, value: string): TargetFilter => ({ key, value, operator: '=', kind: 'field' });

function resolved(datasourceUid: string, ...filters: TargetFilter[]) {
  return { status: 'resolved' as const, configName: 'config', datasourceUid, filters };
}

const targets: ServiceTargets = {
  trace: resolved('tempo-1', label('resource.service.name', 'banking')),
  metric: { status: 'resolved', datasourceUid: 'prom-1', filters: [label('service', 'banking')] },
  log: resolved('loki-1', label('service_name', 'banking')),
  profile: resolved('pyro-1', label('service_name', 'banking')),
};

const states = (overrides: Partial<PanelStates> = {}): PanelStates => ({
  traces: { status: 'empty' },
  metrics: { status: 'empty' },
  logs: { status: 'empty' },
  profiles: { status: 'empty' },
  ...overrides,
});

const series = (name: string, values: number[]) => ({
  name,
  times: values.map((_, index) => 1000 * (index + 1)),
  values,
});

describe('ServicePanels', () => {
  beforeEach(() => {
    rendererMock.mockClear();
    sparklineMock.mockClear();
  });

  it('shows the four panels with their titles', async () => {
    await renderPanels(<ServicePanels targets={targets} states={states()} />);

    for (const title of ['Traces', 'Metrics', 'Logs', 'Profiles']) {
      expect(screen.getByRole('heading', { name: title })).toBeInTheDocument();
    }
    expect(screen.getByText('Spans per minute by status')).toBeInTheDocument();
    for (const icon of ['gf-traces', 'chart-line', 'gf-logs', 'fire']) {
      expect(screen.getAllByTestId(`icon-${icon}`).length).toBeGreaterThan(0);
    }
  });

  it('links each panel to its drilldown app, filtered to the service', async () => {
    await renderPanels(<ServicePanels targets={targets} states={states()} />);

    expect(screen.getByRole('link', { name: 'View traces' })).toHaveAttribute(
      'href',
      '/a/grafana-exploretraces-app/explore?var-ds=tempo-1&from=now-1h&to=now&var-primarySignal=true&var-filters=resource.service.name%7C%3D%7Cbanking'
    );
    expect(screen.getByRole('link', { name: 'View metrics' })).toHaveAttribute(
      'href',
      '/a/grafana-metricsdrilldown-app/drilldown?var-ds=prom-1&from=now-1h&to=now&var-filters=service%7C%3D%7Cbanking'
    );
    expect(screen.getByRole('link', { name: 'View logs' })).toHaveAttribute(
      'href',
      '/a/grafana-lokiexplore-app/explore/service/banking/logs?var-ds=loki-1&from=now-1h&to=now&var-filters=service_name%7C%3D%7C__CV%CE%A9__banking%2Cbanking&var-levels=detected_level%7C%3D%7Cerror'
    );
    expect(screen.getByRole('link', { name: 'View profiles' })).toHaveAttribute(
      'href',
      '/a/grafana-pyroscope-app/explore?var-dataSource=pyro-1&var-serviceName=banking&explorationType=labels&from=now-1h&to=now'
    );
  });

  describe('the link of a panel that tried several selectors', () => {
    const both = [label('resource.service.name', 'banking'), label('span.service_name', 'banking')];
    const identity = [label('resource.service.name', 'banking')];
    const traceTarget = { ...resolved('tempo-1', ...both), alternatives: [identity] };
    const dataFrom = (selector: string): PanelState => ({
      status: 'data',
      series: [{ name: 'ok', times: [1], values: [2] }],
      selector,
    });
    const TRACES = '/a/grafana-exploretraces-app/explore?var-ds=tempo-1&from=now-1h&to=now&var-primarySignal=true';

    it('opens the app on the selector that found the data, not on the config selector that found none', async () => {
      await renderPanels(
        <ServicePanels
          targets={{ ...targets, trace: traceTarget }}
          states={states({ traces: dataFrom('resource.service.name="banking"') })}
        />
      );

      expect(screen.getByRole('link', { name: 'View traces' })).toHaveAttribute(
        'href',
        `${TRACES}&var-filters=resource.service.name%7C%3D%7Cbanking`
      );
    });

    it('opens the app on the config selector when that is the one that found the data', async () => {
      await renderPanels(
        <ServicePanels
          targets={{ ...targets, trace: traceTarget }}
          states={states({ traces: dataFrom('resource.service.name="banking", span.service_name="banking"') })}
        />
      );

      expect(screen.getByRole('link', { name: 'View traces' })).toHaveAttribute(
        'href',
        `${TRACES}&var-filters=resource.service.name%7C%3D%7Cbanking&var-filters=span.service_name%7C%3D%7Cbanking`
      );
    });

    it('opens the app on the config selector when the panel found nothing', async () => {
      await renderPanels(<ServicePanels targets={{ ...targets, trace: traceTarget }} states={states()} />);

      expect(screen.getByRole('link', { name: 'View traces' })).toHaveAttribute(
        'href',
        `${TRACES}&var-filters=resource.service.name%7C%3D%7Cbanking&var-filters=span.service_name%7C%3D%7Cbanking`
      );
    });

    it('follows the selector that found the logs', async () => {
      await renderPanels(
        <ServicePanels
          targets={{
            ...targets,
            log: { ...resolved('loki-1', label('job', 'banking')), alternatives: [[label('service_name', 'banking')]] },
          }}
          states={states({ logs: dataFrom('service_name="banking"') })}
        />
      );

      expect(screen.getByRole('link', { name: 'View logs' })).toHaveAttribute(
        'href',
        '/a/grafana-lokiexplore-app/explore/service/banking/logs?var-ds=loki-1&from=now-1h&to=now&var-filters=service_name%7C%3D%7C__CV%CE%A9__banking%2Cbanking&var-levels=detected_level%7C%3D%7Cerror'
      );
    });

    it('does not follow the selector of a panel that failed', async () => {
      await renderPanels(
        <ServicePanels
          targets={{ ...targets, trace: traceTarget }}
          states={states({
            traces: { status: 'error', message: 'tempo down', selector: 'resource.service.name="banking"' },
          })}
        />
      );

      expect(screen.getByRole('link', { name: 'View traces' })).toHaveAttribute(
        'href',
        `${TRACES}&var-filters=resource.service.name%7C%3D%7Cbanking&var-filters=span.service_name%7C%3D%7Cbanking`
      );
    });

    it('falls back to the config selector for a selector it does not know', async () => {
      await renderPanels(
        <ServicePanels
          targets={{ ...targets, trace: traceTarget }}
          states={states({ traces: dataFrom('something="else"') })}
        />
      );

      expect(screen.getByRole('link', { name: 'View traces' })).toHaveAttribute(
        'href',
        `${TRACES}&var-filters=resource.service.name%7C%3D%7Cbanking&var-filters=span.service_name%7C%3D%7Cbanking`
      );
    });
  });

  it('has no link for a signal that is not set up or whose configs did not load', async () => {
    await renderPanels(
      <ServicePanels
        targets={{
          ...targets,
          trace: { status: 'not-configured' },
          metric: { status: 'unknown', message: 'no access' },
        }}
        states={states()}
      />
    );

    expect(screen.queryByLabelText('View traces')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('View metrics')).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'View logs' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'View profiles' })).toBeInTheDocument();
  });

  describe('an empty panel', () => {
    it('writes the operator of each filter in the selector it names', async () => {
      await renderPanels(
        <ServicePanels
          targets={{
            ...targets,
            metric: {
              status: 'resolved',
              datasourceUid: 'prom-1',
              filters: [
                label('job', 'shop/banking'),
                { key: 'service', value: '|banking', operator: '=~', kind: 'label' },
                { key: 'asserts_request_type', value: 'logger', operator: '!=', kind: 'label' },
              ],
            },
          }}
          states={states()}
        />
      );

      expect(
        await screen.findByText(
          'No latency series match job="shop/banking", service=~"|banking", asserts_request_type!="logger" in the Prom Ops data source in this time range'
        )
      ).toBeInTheDocument();
    });

    it('names every selector the panel tried, in order', async () => {
      await renderPanels(
        <ServicePanels
          targets={targets}
          states={states({
            logs: { status: 'empty', tried: ['job="banking"', 'service_name="banking-svc"'] },
            traces: { status: 'empty', tried: ['resource.service.name="b"', 'resource.service.name="c"'] },
          })}
        />
      );

      expect(
        await screen.findByText(
          'No log lines match job="banking" or service_name="banking-svc" in the Loki Ops data source in this time range'
        )
      ).toBeInTheDocument();
      expect(
        await screen.findByText(
          'No spans match resource.service.name="b" or resource.service.name="c" in the Tempo Ops data source in this time range'
        )
      ).toBeInTheDocument();
    });

    it('names the selector that found nothing', async () => {
      await renderPanels(
        <ServicePanels
          targets={{
            ...targets,
            log: resolved('loki-1', label('service_name', 'banking'), field('pod', 'banking-1')),
          }}
          states={states()}
        />
      );

      expect(
        await screen.findByText(
          'No spans match resource.service.name="banking" in the Tempo Ops data source in this time range'
        )
      ).toBeInTheDocument();
      expect(
        await screen.findByText(
          'No latency series match service="banking" in the Prom Ops data source in this time range'
        )
      ).toBeInTheDocument();
      expect(
        await screen.findByText(
          'No log lines match service_name="banking", pod="banking-1" in the Loki Ops data source in this time range'
        )
      ).toBeInTheDocument();
      expect(
        await screen.findByText(
          'No CPU profiles match service_name="banking" in the Pyroscope Ops data source in this time range'
        )
      ).toBeInTheDocument();
    });

    it('keeps a slash or a quote in a value as it is', async () => {
      await renderPanels(
        <ServicePanels
          targets={{ ...targets, profile: resolved('pyro-1', label('service_name', 'ebpf/shop/"banking"')) }}
          states={states()}
        />
      );

      expect(
        await screen.findByText(
          'No CPU profiles match service_name="ebpf/shop/"banking"" in the Pyroscope Ops data source in this time range'
        )
      ).toBeInTheDocument();
    });

    it('names the data source of every signal, with a selector and without one', async () => {
      await renderPanels(
        <ServicePanels
          targets={{
            trace: resolved('tempo-1'),
            metric: { status: 'resolved', datasourceUid: 'prom-1', filters: [] },
            log: resolved('loki-1'),
            profile: resolved('pyro-1'),
          }}
          states={states()}
        />
      );

      expect(await screen.findByText('No spans in the Tempo Ops data source in this time range')).toBeInTheDocument();
      expect(
        await screen.findByText('No latency recorded in the Prom Ops data source in this time range')
      ).toBeInTheDocument();
      expect(
        await screen.findByText('No log lines in the Loki Ops data source in this time range')
      ).toBeInTheDocument();
      expect(
        await screen.findByText('No CPU profiles in the Pyroscope Ops data source in this time range')
      ).toBeInTheDocument();
    });

    it('names the data source by its uid when the data source service does not know it', async () => {
      await renderPanels(
        <ServicePanels
          targets={{ ...targets, trace: resolved('chosen-uid', label('resource.service.name', 'banking')) }}
          states={states()}
        />
      );

      expect(
        await screen.findByText(
          'No spans match resource.service.name="banking" in the chosen-uid data source in this time range'
        )
      ).toBeInTheDocument();
    });

    it('gives the plain sentence when the target has no filters or is not resolved', async () => {
      await renderPanels(
        <ServicePanels
          targets={{
            ...targets,
            trace: resolved('tempo-1'),
            metric: { status: 'not-configured' },
            log: { status: 'unknown', message: 'x' },
            profile: { status: 'not-configured' },
          }}
          states={states()}
        />
      );

      expect(await screen.findByText('No spans in the Tempo Ops data source in this time range')).toBeInTheDocument();
      expect(await screen.findByText('No latency recorded in this time range')).toBeInTheDocument();
      expect(await screen.findByText('No log lines in this time range')).toBeInTheDocument();
      expect(await screen.findByText('No CPU profiles in this time range')).toBeInTheDocument();
    });
  });

  it('draws traces as stacked bars in OK then Error, and the other three as numbers with a sparkline', async () => {
    await renderPanels(
      <ServicePanels
        targets={targets}
        states={states({
          traces: { status: 'data', series: [series('error', [1]), series('ok', [2])] },
          metrics: { status: 'data', series: [series('p95', [0.00475])] },
          logs: { status: 'data', series: [series('errors', [0, 3])] },
          profiles: { status: 'data', series: [series('cpu', [0.4, 0.6933])] },
        })}
      />
    );

    // The panels draw once with the uid of each data source and once with its name.
    const chart = rendererMock.mock.lastCall?.[0];
    expect(chart?.data?.series[0].fields.map((f) => f.name)).toEqual(['Time', 'OK', 'Error']);
    expect(
      chart?.fieldConfig?.overrides.map(({ matcher, properties }) => [matcher.options, properties[0].value.fixedColor])
    ).toEqual([
      ['Error', 'red'],
      ['OK', 'blue'],
    ]);
    expect(screen.getByText('4.75 ms')).toBeInTheDocument();
    expect(screen.getByText('p95 latency')).toBeInTheDocument();
    expect(screen.getByText('3')).toBeInTheDocument();
    expect(screen.getByText('Error lines per minute')).toBeInTheDocument();
    expect(screen.getByText('0.69')).toBeInTheDocument();
    expect(screen.getByText('CPU cores')).toBeInTheDocument();
    expect(sparklineMock.mock.calls.slice(-3).map(([props]) => props.sparkline.y.values)).toEqual([
      [0.00475],
      [0, 3],
      [0.4, 0.6933],
    ]);
  });

  it('draws the error line count red when there are errors, and blue when there are none', async () => {
    const { rerender } = await renderPanels(
      <ServicePanels
        targets={targets}
        states={states({ logs: { status: 'data', series: [series('errors', [1, 5])] } })}
      />
    );
    expect(sparklineMock.mock.calls[0][0].config).toMatchObject({ color: { fixedColor: 'red' } });

    sparklineMock.mockClear();
    rerender(
      <ServicePanels
        targets={targets}
        states={states({ logs: { status: 'data', series: [series('errors', [5, 0])] } })}
      />
    );
    expect(sparklineMock.mock.calls[0][0].config).toMatchObject({ color: { fixedColor: 'blue' } });
  });

  it('keeps each panel on its own state', async () => {
    await renderPanels(
      <ServicePanels
        targets={targets}
        states={states({ logs: { status: 'not-configured' }, profiles: { status: 'error', message: 'down' } })}
      />
    );

    const logs = screen.getByRole('heading', { name: 'Logs' }).closest('section');
    const traces = screen.getByRole('heading', { name: 'Traces' }).closest('section');
    expect(within(logs!).getByText('Not set up yet')).toBeInTheDocument();
    expect(
      await within(traces!).findByText(
        'No spans match resource.service.name="banking" in the Tempo Ops data source in this time range'
      )
    ).toBeInTheDocument();
    expect(screen.getByText('Not measured')).toBeInTheDocument();
  });
});
