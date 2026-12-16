import { renderHook, waitFor } from '@testing-library/react';

import { type DataSourceInstanceListItem } from '@grafana/data';
import { getDataSourceInstanceList, getDefaultDataSourceInstanceListItem } from '@grafana/runtime';

import { type Signal } from '../datasources/dataSources';

import { type DiscoveredServices, discoverServices } from './discoverServices';
import { type FiringAlert, fetchFiringAlerts } from './firingAlerts';
import { MAX_VALUES, resolveDatasourceUids, SERVICES_SHOWN, useFallbackServices } from './useFallbackServices';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstanceList: jest.fn(),
  getDefaultDataSourceInstanceListItem: jest.fn(),
}));
jest.mock('./discoverServices', () => ({ discoverServices: jest.fn() }));
jest.mock('./firingAlerts', () => ({ ...jest.requireActual('./firingAlerts'), fetchFiringAlerts: jest.fn() }));

const discoverMock = jest.mocked(discoverServices);
const alertsMock = jest.mocked(fetchFiringAlerts);
const listMock = jest.mocked(getDataSourceInstanceList);
const defaultItemMock = jest.mocked(getDefaultDataSourceInstanceListItem);

const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };
const labels: Record<Signal, string> = {
  metrics: 'job',
  logs: 'service_name',
  traces: 'resource.service.name',
  profiles: 'service_name',
};
const ok = (...values: string[]): DiscoveredServices => ({ status: 'ok', values });

type Item = { uid: string; type: string };

const DEFAULTS: Record<string, Item[]> = {
  prometheus: [{ uid: 'prom-1', type: 'prometheus' }],
  loki: [{ uid: 'loki-1', type: 'loki' }],
  tempo: [{ uid: 'tempo-1', type: 'tempo' }],
  'grafana-pyroscope-datasource': [{ uid: 'pyro-1', type: 'grafana-pyroscope-datasource' }],
};

// What the data source list holds for each type. A type missing from the map has none.
function dataSources(byType: Record<string, Item[]>) {
  listMock.mockImplementation(
    async (filters) => (byType[String(filters?.type)] ?? []) as unknown as DataSourceInstanceListItem[]
  );
}

function answers(byUid: Record<string, DiscoveredServices>) {
  discoverMock.mockImplementation(async ({ datasourceUid }) => byUid[datasourceUid] ?? ok());
}

function render(overrides: Partial<Parameters<typeof useFallbackServices>[0]> = {}) {
  return renderHook(() =>
    useFallbackServices({
      range,
      signal: 'metrics',
      labels: { ...labels },
      datasourceChoices: {},
      search: '',
      alertmanagerUid: 'grafana',
      ...overrides,
    })
  );
}

beforeEach(() => {
  alertsMock.mockReset().mockResolvedValue({ status: 'ok', alerts: [] });
  discoverMock.mockReset();
  listMock.mockReset();
  // Each test starts on a stack where every type has an org default. Tests of a type without one say so.
  defaultItemMock.mockReset().mockImplementation(async (items) => items[0]);
  dataSources(DEFAULTS);
});

describe('resolveDatasourceUids', () => {
  it('reads the data source the user chose, else the org default of the type of the signal', async () => {
    await expect(resolveDatasourceUids({ logs: 'loki-9' })).resolves.toEqual({
      metrics: 'prom-1',
      logs: 'loki-9',
      traces: 'tempo-1',
      profiles: 'pyro-1',
    });
  });

  it('takes the org default of a type when there are several, and has none when the org default is of another type', async () => {
    dataSources({
      ...DEFAULTS,
      loki: [
        { uid: 'loki-a', type: 'loki' },
        { uid: 'loki-b', type: 'loki' },
      ],
    });
    defaultItemMock.mockImplementation(async (items) => items.find((item) => item.uid === 'loki-b'));

    await expect(resolveDatasourceUids({})).resolves.toEqual({ logs: 'loki-b' });
  });

  it('has none for a type with data sources but no org default, and never takes the first of the list', async () => {
    dataSources({
      ...DEFAULTS,
      loki: [
        { uid: 'loki-a', type: 'loki' },
        { uid: 'loki-b', type: 'loki' },
      ],
    });
    defaultItemMock.mockResolvedValue(undefined);

    await expect(resolveDatasourceUids({})).resolves.toEqual({});
  });

  it('has none for a signal whose type has no data source, even when the list then holds other types', async () => {
    dataSources({ ...DEFAULTS, tempo: [{ uid: 'prom-1', type: 'prometheus' }] });

    await expect(resolveDatasourceUids({})).resolves.toEqual({ metrics: 'prom-1', logs: 'loki-1', profiles: 'pyro-1' });
  });
});

describe('useFallbackServices', () => {
  it('is loading until the data sources answer', async () => {
    answers({});

    const { result } = render();

    expect(result.current).toEqual({ status: 'loading' });
    await waitFor(() => expect(result.current.status).toBe('ready'));
  });

  it('lists the values of the label in the chosen signal, as services with the targets of every signal', async () => {
    answers({
      'prom-1': ok('agento11y', 'assistant/assistant-admin'),
      'loki-1': ok('assistant/assistant-admin'),
      'tempo-1': ok('agento11y'),
      'pyro-1': ok('ebpf/assistant/assistant-admin', 'assistant/assistant-admin'),
    });

    const { result } = render();

    await waitFor(() => expect(result.current.status).toBe('ready'));
    if (result.current.status !== 'ready') {
      throw new Error('not ready');
    }
    const [first, second] = result.current.services;
    expect(first).toMatchObject({ value: 'agento11y', name: 'agento11y' });
    expect(second).toMatchObject({
      value: 'assistant/assistant-admin',
      name: 'assistant-admin',
      namespace: 'assistant',
    });
    expect(second.targets.log).toEqual({
      status: 'resolved',
      datasourceUid: 'loki-1',
      filters: [{ key: 'service_name', value: 'assistant/assistant-admin', operator: '=', kind: 'label' }],
    });
    expect(second.targets.profile).toMatchObject({
      status: 'resolved',
      filters: [{ key: 'service_name', value: 'assistant/assistant-admin' }],
    });
    expect(result.current.notes).toEqual({});
  });

  it('asks each data source for the label chosen for its signal', async () => {
    answers({});

    render({ labels: { ...labels, logs: 'app', traces: 'span.service_name' } });

    await waitFor(() => expect(discoverMock).toHaveBeenCalledTimes(4));
    const asked = discoverMock.mock.calls.map(([options]) => [options.signal, options.datasourceUid, options.label]);
    expect(asked).toEqual(
      expect.arrayContaining([
        ['metrics', 'prom-1', 'job'],
        ['logs', 'loki-1', 'app'],
        ['traces', 'tempo-1', 'span.service_name'],
        ['profiles', 'pyro-1', 'service_name'],
      ])
    );
  });

  it('shows only the values that contain the search, ignoring case, and counts them', async () => {
    answers({ 'prom-1': ok('lab/banking-2', 'shop/Payments', 'shop/banking') });

    const { result } = render({ search: ' BANK ' });

    await waitFor(() => expect(result.current.status).toBe('ready'));
    if (result.current.status !== 'ready') {
      throw new Error('not ready');
    }
    expect(result.current.services.map((service) => service.value)).toEqual(['lab/banking-2', 'shop/banking']);
    expect(result.current.matching).toBe(2);
  });

  it('shows at most three services and counts all that match', async () => {
    answers({ 'prom-1': ok(...Array.from({ length: 25 }, (_, n) => `ns/service-${String(n).padStart(2, '0')}`)) });

    const { result } = render();

    await waitFor(() => expect(result.current.status).toBe('ready'));
    if (result.current.status !== 'ready') {
      throw new Error('not ready');
    }
    expect(result.current.services).toHaveLength(SERVICES_SHOWN);
    expect(result.current.matching).toBe(25);
  });

  it('reads at most 10,000 values and says when the data source held more', async () => {
    answers({ 'prom-1': ok(...Array.from({ length: MAX_VALUES + 5 }, (_, n) => `ns/service-${n}`)) });

    const { result } = render();

    await waitFor(() => expect(result.current.status).toBe('ready'));
    if (result.current.status !== 'ready') {
      throw new Error('not ready');
    }
    expect(result.current.capped).toBe(true);
    expect(result.current.matching).toBe(MAX_VALUES);
  });

  it('is an error, with the message, when the chosen data source fails', async () => {
    answers({ 'prom-1': { status: 'error', message: 'prom down' } });

    const { result } = render();

    await waitFor(() => expect(result.current).toEqual({ status: 'error', message: 'prom down' }));
  });

  it('keeps working, and says why, when another signal cannot be read', async () => {
    dataSources({ ...DEFAULTS, tempo: [] });
    answers({
      'prom-1': ok('shop/banking'),
      'loki-1': { status: 'error', message: 'loki down' },
      'pyro-1': ok(),
    });

    const { result } = render();

    await waitFor(() => expect(result.current.status).toBe('ready'));
    if (result.current.status !== 'ready') {
      throw new Error('not ready');
    }
    expect(result.current.notes).toEqual({ traces: 'no-data-source', logs: 'error', profiles: 'no-values' });
    expect(result.current.services).toHaveLength(1);
    expect(result.current.services[0].targets.trace).toEqual({ status: 'not-configured' });
  });

  it('is ready with no services when the chosen signal has no data source', async () => {
    dataSources({ ...DEFAULTS, prometheus: [] });
    answers({});

    const { result } = render();

    await waitFor(() =>
      expect(result.current).toEqual({
        status: 'ready',
        services: [],
        matching: 0,
        capped: false,
        notes: { metrics: 'no-data-source' },
      })
    );
  });

  it('asks again when the label changes, and does not when the search changes', async () => {
    answers({ 'prom-1': ok('shop/banking') });

    const { rerender } = renderHook((props) => useFallbackServices(props), {
      initialProps: {
        range,
        signal: 'metrics' as Signal,
        labels: { ...labels },
        datasourceChoices: {},
        search: '',
        alertmanagerUid: 'grafana',
      },
    });
    await waitFor(() => expect(discoverMock).toHaveBeenCalledTimes(4));

    rerender({
      range,
      signal: 'metrics',
      labels: { ...labels },
      datasourceChoices: {},
      search: 'bank',
      alertmanagerUid: 'grafana',
    });
    expect(discoverMock).toHaveBeenCalledTimes(4);
    expect(alertsMock).toHaveBeenCalledTimes(1);

    rerender({
      range,
      signal: 'metrics',
      labels: { ...labels, metrics: 'service' },
      datasourceChoices: {},
      search: 'bank',
      alertmanagerUid: 'grafana',
    });
    await waitFor(() => expect(discoverMock).toHaveBeenCalledTimes(8));
  });

  describe('order', () => {
    const alert = (service: string, severity: string, namespace?: string): FiringAlert => ({
      fingerprint: `${service}-${severity}`,
      alertname: 'HighErrors',
      severity,
      service,
      namespace,
      startsAt: '2026-12-15T10:00:00Z',
    });

    async function shown(overrides: Partial<Parameters<typeof useFallbackServices>[0]> = {}) {
      const { result } = render(overrides);
      await waitFor(() => expect(result.current.status).toBe('ready'));
      if (result.current.status !== 'ready') {
        throw new Error('not ready');
      }
      return result.current.services.map((service) => service.value);
    }

    beforeEach(() => {
      answers({
        'prom-1': ok('__internal__', '<aggregated>', 'shop/auth', 'shop/banking', 'shop/cart', 'shop/search'),
      });
    });

    it('lists the services the most urgent alerts name first, then the rest, then the placeholder values', async () => {
      alertsMock.mockResolvedValue({
        status: 'ok',
        alerts: [alert('search', 'info', 'shop'), alert('cart', 'critical', 'shop')],
      });

      await expect(shown()).resolves.toEqual(['shop/cart', 'shop/search', 'shop/auth']);
      await expect(shown({ search: '_' })).resolves.toEqual(['__internal__']);
    });

    it('keeps the order of the data source when there are no alerts, with the placeholder values last', async () => {
      await expect(shown()).resolves.toEqual(['shop/auth', 'shop/banking', 'shop/cart']);
    });

    it('keeps the order of the data source when the Alertmanager fails or does not answer', async () => {
      alertsMock.mockResolvedValue({ status: 'error', message: 'down' });
      await expect(shown()).resolves.toEqual(['shop/auth', 'shop/banking', 'shop/cart']);

      alertsMock.mockRejectedValue(new Error('aborted'));
      await expect(shown()).resolves.toEqual(['shop/auth', 'shop/banking', 'shop/cart']);
    });

    it('reads the alerts of the Alertmanager it is given', async () => {
      await shown({ alertmanagerUid: 'am-uid' });

      expect(alertsMock).toHaveBeenCalledWith('am-uid');
    });
  });
});
