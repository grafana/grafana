import { renderHook, waitFor } from '@testing-library/react';

import { type DataSourceInstanceListItem } from '@grafana/data';
import { getDataSourceInstanceList } from '@grafana/runtime';

import { fetchFiringAlerts, type FiringAlert } from './firingAlerts';
import { useAlertmanagerSources, useAlertTargets, useFiringAlerts } from './useFallbackAlerts';
import { discoverAll } from './useFallbackServices';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstanceList: jest.fn(),
}));
jest.mock('./firingAlerts', () => ({
  ...jest.requireActual('./firingAlerts'),
  fetchFiringAlerts: jest.fn(),
}));
jest.mock('./useFallbackServices', () => ({ discoverAll: jest.fn() }));

const listMock = jest.mocked(getDataSourceInstanceList);
const fetchMock = jest.mocked(fetchFiringAlerts);
const discoverMock = jest.mocked(discoverAll);

const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };
const labels = { metrics: 'job', logs: 'service_name', traces: 'resource.service.name', profiles: 'service_name' };

const alert = (fingerprint: string, overrides: Partial<FiringAlert> = {}): FiringAlert => ({
  fingerprint,
  alertname: `Alert ${fingerprint}`,
  severity: 'warning',
  service: 'banking',
  namespace: 'shop',
  startsAt: '2026-12-15T10:00:00.000Z',
  ...overrides,
});

beforeEach(() => {
  listMock.mockReset();
  fetchMock.mockReset();
  discoverMock.mockReset();
});

describe('useAlertmanagerSources', () => {
  it('lists Grafana first, then each Alertmanager data source', async () => {
    listMock.mockResolvedValue([
      { uid: 'am-1', name: 'alertmanager', type: 'alertmanager' },
      { uid: 'prom-1', name: 'prometheus', type: 'prometheus' },
    ] as unknown as DataSourceInstanceListItem[]);

    const { result } = renderHook(() => useAlertmanagerSources('Grafana'));

    expect(result.current).toEqual([{ value: 'grafana', label: 'Grafana' }]);
    await waitFor(() =>
      expect(result.current).toEqual([
        { value: 'grafana', label: 'Grafana' },
        { value: 'am-1', label: 'alertmanager' },
      ])
    );
    expect(listMock).toHaveBeenCalledWith({ type: 'alertmanager' });
  });
});

describe('useFiringAlerts', () => {
  it('is loading, then the three most urgent alerts and how many name a service', async () => {
    fetchMock.mockResolvedValue({
      status: 'ok',
      alerts: [
        alert('a', { severity: 'info' }),
        alert('b', { severity: 'critical' }),
        alert('c', { severity: 'warning' }),
        alert('d', { severity: 'warning', startsAt: '2026-12-15T11:00:00.000Z' }),
      ],
    });

    const { result } = renderHook(() => useFiringAlerts('grafana'));

    expect(result.current).toEqual({ status: 'loading' });
    await waitFor(() => expect(result.current.status).toBe('ready'));
    expect(result.current.status === 'ready' ? result.current.alerts.map((one) => one.fingerprint) : []).toEqual([
      'b',
      'd',
      'c',
    ]);
    expect(result.current.status === 'ready' ? result.current.total : 0).toBe(4);
    expect(fetchMock).toHaveBeenCalledWith('grafana');
  });

  it('is an error with the message when the Alertmanager fails', async () => {
    fetchMock.mockResolvedValue({ status: 'error', message: 'no such Alertmanager', httpStatus: 400 });

    const { result } = renderHook(() => useFiringAlerts('x'));

    await waitFor(() => expect(result.current).toEqual({ status: 'error', message: 'no such Alertmanager' }));
  });
});

describe('useAlertTargets', () => {
  it('matches each alert service against the values of the data sources, with its namespace', async () => {
    discoverMock.mockResolvedValue({
      uids: { metrics: 'prom-1', logs: 'loki-1', traces: 'tempo-1', profiles: 'pyro-1' },
      answers: {
        metrics: { status: 'ok', values: ['shop/banking'] },
        logs: { status: 'ok', values: ['shop/banking'] },
        traces: { status: 'ok', values: ['banking'] },
        profiles: { status: 'error', message: 'down' },
      },
    });

    const { result } = renderHook(() =>
      useAlertTargets({ alerts: [alert('a')], range, labels, datasourceChoices: {} })
    );

    await waitFor(() => expect(result.current.get('a')).toBeDefined());
    const targets = result.current.get('a');
    expect(targets?.metric).toEqual({
      status: 'resolved',
      datasourceUid: 'prom-1',
      filters: [{ key: 'job', value: 'shop/banking', operator: '=', kind: 'label' }],
    });
    expect(targets?.log).toMatchObject({ filters: [{ key: 'service_name', value: 'shop/banking' }] });
    expect(targets?.trace).toMatchObject({ filters: [{ key: 'resource.service.name', value: 'banking' }] });
    // Pyroscope did not answer, so its filter uses the service name as it is.
    expect(targets?.profile).toMatchObject({ filters: [{ key: 'service_name', value: 'banking' }] });
    expect(discoverMock).toHaveBeenCalledWith({}, labels, range);
  });

  it('reads nothing while there are no alerts', async () => {
    const { result } = renderHook(() => useAlertTargets({ alerts: [], range, labels, datasourceChoices: {} }));

    await waitFor(() => expect(result.current.size).toBe(0));
    expect(discoverMock).not.toHaveBeenCalled();
  });
});
