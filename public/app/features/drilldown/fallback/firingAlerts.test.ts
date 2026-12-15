import { getBackendSrv } from '@grafana/runtime';

import { type FiringAlert, fetchFiringAlerts, GRAFANA_ALERTMANAGER, topAlerts } from './firingAlerts';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const get = jest.fn();

beforeEach(() => {
  get.mockReset();
  jest.mocked(getBackendSrv).mockReturnValue({ get } as unknown as ReturnType<typeof getBackendSrv>);
});

function raw(overrides: Record<string, unknown> = {}, labels: Record<string, string> = {}) {
  return {
    fingerprint: 'f1',
    startsAt: '2026-12-15T10:00:00.000Z',
    status: { state: 'active' },
    labels: {
      alertname: 'HighErrors',
      severity: 'critical',
      service_name: 'banking',
      namespace: 'shop',
      cluster: 'prod',
      ...labels,
    },
    annotations: { summary: 'Errors are high' },
    ...overrides,
  };
}

describe('fetchFiringAlerts', () => {
  it('asks for the alerts with each service label, active and not silenced or inhibited', async () => {
    get.mockResolvedValue([]);

    await fetchFiringAlerts('grafana');

    expect(get).toHaveBeenCalledTimes(2);
    expect(get).toHaveBeenCalledWith(
      '/api/alertmanager/grafana/api/v2/alerts',
      { active: true, silenced: false, inhibited: false, filter: 'service_name=~".+"' },
      undefined,
      { showErrorAlert: false, abortSignal: undefined }
    );
    expect(get).toHaveBeenCalledWith(
      '/api/alertmanager/grafana/api/v2/alerts',
      expect.objectContaining({ filter: 'service=~".+"' }),
      undefined,
      expect.anything()
    );
  });

  it('reads the alerts into the fields the page shows', async () => {
    get.mockResolvedValueOnce([raw()]).mockResolvedValueOnce([]);

    await expect(fetchFiringAlerts(GRAFANA_ALERTMANAGER)).resolves.toEqual({
      status: 'ok',
      alerts: [
        {
          fingerprint: 'f1',
          alertname: 'HighErrors',
          severity: 'critical',
          summary: 'Errors are high',
          service: 'banking',
          namespace: 'shop',
          cluster: 'prod',
          startsAt: '2026-12-15T10:00:00.000Z',
        },
      ],
    });
  });

  it('counts an alert that both requests return once, and reads the service label when there is no service_name', async () => {
    get
      .mockResolvedValueOnce([raw()])
      .mockResolvedValueOnce([raw(), raw({ fingerprint: 'f2' }, { service_name: '', service: 'payments' })]);

    const result = await fetchFiringAlerts('grafana');

    expect(result.status === 'ok' ? result.alerts.map((alert) => [alert.fingerprint, alert.service]) : []).toEqual([
      ['f1', 'banking'],
      ['f2', 'payments'],
    ]);
  });

  it('leaves out an alert that is not active, has no service, or lacks a name or fingerprint', async () => {
    get
      .mockResolvedValueOnce([
        raw({ fingerprint: 'unprocessed', status: { state: 'unprocessed' } }),
        raw({ fingerprint: 'no-service' }, { service_name: '' }),
        raw({ fingerprint: 'no-name' }, { alertname: '' }),
        raw({ fingerprint: undefined }),
        'not an alert',
        raw({ fingerprint: 'good' }),
      ])
      .mockResolvedValueOnce({ not: 'a list' });

    const result = await fetchFiringAlerts('grafana');

    expect(result.status === 'ok' ? result.alerts.map((alert) => alert.fingerprint) : []).toEqual(['good']);
  });

  it('never reads the job of an alert as its service', async () => {
    get.mockResolvedValueOnce([
      raw({ fingerprint: 'ksm' }, { service_name: '', job: 'kube-state-metrics/kube-state-metrics' }),
    ]);
    get.mockResolvedValueOnce([]);

    await expect(fetchFiringAlerts('grafana')).resolves.toEqual({ status: 'ok', alerts: [] });
  });

  it('encodes the Alertmanager uid in the path', async () => {
    get.mockResolvedValue([]);

    await fetchFiringAlerts('am/1');

    expect(get.mock.calls[0][0]).toBe('/api/alertmanager/am%2F1/api/v2/alerts');
  });

  it('returns a failed request as an error with its status and message', async () => {
    get.mockRejectedValue({ status: 400, statusText: 'Bad Request', data: { message: 'no such Alertmanager' } });

    await expect(fetchFiringAlerts('x')).resolves.toEqual({
      status: 'error',
      httpStatus: 400,
      message: 'no such Alertmanager',
    });
  });

  it('returns an error that is not a fetch error with its message, and rethrows an abort', async () => {
    get.mockRejectedValue(new Error('network'));
    await expect(fetchFiringAlerts('x')).resolves.toEqual({ status: 'error', message: 'network' });

    const controller = new AbortController();
    controller.abort();
    await expect(fetchFiringAlerts('x', controller.signal)).rejects.toThrow('network');
  });
});

describe('topAlerts', () => {
  const alert = (fingerprint: string, severity: string | undefined, startsAt: string): FiringAlert => ({
    fingerprint,
    alertname: fingerprint,
    severity,
    service: 'banking',
    startsAt,
  });

  it('ranks critical, then warning, then info, then any other or none, and the newest first within a severity', () => {
    const ranked = topAlerts(
      [
        alert('none', undefined, '2026-12-15T12:00:00Z'),
        alert('info', 'info', '2026-12-15T12:00:00Z'),
        alert('warn-old', 'warning', '2026-12-15T08:00:00Z'),
        alert('low', 'low', '2026-12-15T12:00:00Z'),
        alert('warn-new', 'warning', '2026-12-15T11:00:00Z'),
        alert('crit', 'critical', '2026-12-15T01:00:00Z'),
      ],
      10
    );

    expect(ranked.map((one) => one.fingerprint)).toEqual(['crit', 'warn-new', 'warn-old', 'info', 'low', 'none']);
  });

  it('keeps three by default, and does not change the list it was given', () => {
    const given = [1, 2, 3, 4].map((n) => alert(`a${n}`, 'warning', `2026-12-15T0${n}:00:00Z`));
    const before = JSON.stringify(given);

    expect(topAlerts(given)).toHaveLength(3);
    expect(JSON.stringify(given)).toBe(before);
  });

  it('orders alerts that tie on severity and time by fingerprint, so the list is stable', () => {
    const ranked = topAlerts([alert('b', 'warning', 'same'), alert('a', 'warning', 'same')]);

    expect(ranked.map((one) => one.fingerprint)).toEqual(['a', 'b']);
  });
});
