import { render, screen } from 'test/test-utils';

import { type ServiceTargets } from '../telemetry/useSignalTargets';

import { FallbackRecommendations } from './FallbackRecommendations';
import { type FiringAlert } from './firingAlerts';
import { useAlertmanagerSources, useAlertTargets, useFiringAlerts } from './useFallbackAlerts';

jest.mock('./useFallbackAlerts', () => ({
  useAlertmanagerSources: jest.fn(),
  useFiringAlerts: jest.fn(),
  useAlertTargets: jest.fn(),
}));

const sourcesMock = jest.mocked(useAlertmanagerSources);
const alertsMock = jest.mocked(useFiringAlerts);
const targetsMock = jest.mocked(useAlertTargets);

const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };

const alert = (fingerprint: string, overrides: Partial<FiringAlert> = {}): FiringAlert => ({
  fingerprint,
  alertname: `Alert ${fingerprint}`,
  severity: 'critical',
  summary: `Summary ${fingerprint}`,
  service: 'banking',
  namespace: 'shop',
  cluster: 'prod',
  startsAt: '2026-12-15T10:00:00.000Z',
  ...overrides,
});

const label = (key: string, value: string) => ({ key, value, operator: '=' as const, kind: 'label' as const });

const resolvedTargets: ServiceTargets = {
  metric: { status: 'resolved', datasourceUid: 'prom-1', filters: [label('job', 'shop/banking')] },
  log: { status: 'resolved', datasourceUid: 'loki-1', filters: [label('service_name', 'shop/banking')] },
  trace: { status: 'unknown', message: 'Several services match: a, b' },
  profile: { status: 'not-configured' },
};

function renderRecommendations(search = '') {
  return render(<FallbackRecommendations range={range} />, {
    historyOptions: { initialEntries: [`/drilldown${search}`] },
  });
}

beforeEach(() => {
  sourcesMock.mockReset().mockReturnValue([
    { value: 'grafana', label: 'Grafana' },
    { value: 'am-1', label: 'alertmanager' },
  ]);
  alertsMock.mockReset().mockReturnValue({
    status: 'ready',
    alerts: [alert('a'), alert('b', { severity: 'warning', namespace: undefined, summary: undefined })],
    total: 7,
  });
  targetsMock.mockReset().mockReturnValue(new Map([['a', resolvedTargets]]));
});

describe('FallbackRecommendations', () => {
  it('shows each alert with its severity, name, service, namespace, cluster and summary, and how many name a service', () => {
    renderRecommendations();

    expect(screen.getByRole('heading', { name: 'Recommendations' })).toBeInTheDocument();
    expect(screen.getByText('7 firing alerts name a service')).toBeInTheDocument();
    const items = screen.getAllByRole('listitem');
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent('Critical');
    expect(items[0]).toHaveTextContent('Alert a');
    expect(items[0]).toHaveTextContent('banking · shop · prod');
    expect(items[0]).toHaveTextContent('Summary a');
    expect(items[1]).toHaveTextContent('Warning');
    expect(items[1]).toHaveTextContent('banking · prod');
  });

  it('shows no badge for a severity the page does not know, and the severity of one it does', () => {
    alertsMock.mockReturnValue({ status: 'ready', alerts: [alert('a', { severity: 'low' })], total: 1 });

    renderRecommendations();

    expect(screen.queryByText(/Critical|Warning|Info|low/)).not.toBeInTheDocument();
    expect(screen.getByText('1 firing alert names a service')).toBeInTheDocument();
  });

  it('reads the alerts of Grafana by default, and of the Alertmanager the URL names', () => {
    renderRecommendations();
    expect(alertsMock).toHaveBeenLastCalledWith('grafana');
    expect(screen.getByRole('combobox', { name: 'Alertmanager to read alerts from' })).toHaveValue('Grafana');

    renderRecommendations('?var-alerts-source=am-1');
    expect(alertsMock).toHaveBeenLastCalledWith('am-1');
  });

  it('gives the alerts to the targets with the labels and data sources of the services section', () => {
    renderRecommendations('?var-discover-signal=logs&var-label-traces=span.service_name&var-ds-logs=loki-9');

    expect(targetsMock).toHaveBeenLastCalledWith(
      expect.objectContaining({
        range,
        datasourceChoices: { logs: 'loki-9' },
        labels: expect.objectContaining({ traces: 'span.service_name' }),
        alerts: expect.arrayContaining([expect.objectContaining({ fingerprint: 'a' })]),
      })
    );
  });

  it('opens a menu of the apps the alert service resolves in, each linking to its app', async () => {
    const { user } = renderRecommendations();

    await user.click(screen.getByRole('button', { name: 'Open Alert a on banking in a drilldown app' }));

    const metrics = screen.getByRole('menuitem', { name: 'Metrics' });
    expect(metrics).toHaveAttribute(
      'href',
      '/a/grafana-metricsdrilldown-app/drilldown?var-ds=prom-1&from=now-1h&to=now&var-filters=job%7C%3D%7Cshop%2Fbanking'
    );
    expect(screen.getByRole('menuitem', { name: 'Logs' })).toHaveAttribute(
      'href',
      expect.stringContaining('/a/grafana-lokiexplore-app/explore/service/shop-banking/logs')
    );
    expect(screen.queryByRole('menuitem', { name: 'Traces' })).not.toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: 'Profiles' })).not.toBeInTheDocument();
  });

  it('has no Open button for an alert whose service resolves in no app, or before the targets are read', () => {
    targetsMock.mockReturnValue(new Map());

    renderRecommendations();

    expect(screen.queryByRole('button', { name: /Open Alert/ })).not.toBeInTheDocument();
  });

  it('says when no alert names a service, and shows an error with its message', () => {
    alertsMock.mockReturnValue({ status: 'ready', alerts: [], total: 0 });
    const { unmount } = renderRecommendations();
    expect(screen.getByText('No firing alert names a service right now.')).toBeInTheDocument();
    unmount();

    alertsMock.mockReturnValue({ status: 'error', message: 'no such Alertmanager' });
    renderRecommendations();
    expect(screen.getByText('Could not load the alerts')).toBeInTheDocument();
    expect(screen.getByText('no such Alertmanager')).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: 'Alertmanager to read alerts from' })).toBeInTheDocument();
  });

  it('shows the heading and the picker while the alerts load, and no rows', () => {
    alertsMock.mockReturnValue({ status: 'loading' });

    renderRecommendations();

    expect(screen.getByRole('heading', { name: 'Recommendations' })).toBeInTheDocument();
    expect(screen.queryByRole('listitem')).not.toBeInTheDocument();
  });
});
