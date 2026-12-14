import { act, renderHook, waitFor } from '@testing-library/react';

import { getDataSourceInstanceSettings } from '@grafana/runtime';

import { type KgEntity } from '../kg/kgTypes';
import { fetchRunsOnWorkload } from '../kg/kgWorkload';
import { fetchPrometheusSetting } from '../metrics/metricsClient';

import { fetchProfileServiceNames } from './pyroscopeLabelValues';
import { fetchTelemetryConfigs } from './telemetryClient';
import { type AllSignalConfigs, type TelemetryConfig } from './telemetryTypes';
import { useSignalTargets } from './useSignalTargets';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstanceSettings: jest.fn(),
}));
jest.mock('./telemetryClient', () => ({ fetchTelemetryConfigs: jest.fn() }));
jest.mock('../metrics/metricsClient', () => ({ fetchPrometheusSetting: jest.fn() }));
jest.mock('../kg/kgWorkload', () => ({ fetchRunsOnWorkload: jest.fn() }));
jest.mock('./pyroscopeLabelValues', () => ({ fetchProfileServiceNames: jest.fn() }));

const configsMock = jest.mocked(fetchTelemetryConfigs);
const settingMock = jest.mocked(fetchPrometheusSetting);
const namesMock = jest.mocked(fetchProfileServiceNames);
const settingsMock = jest.mocked(getDataSourceInstanceSettings);
const workloadMock = jest.mocked(fetchRunsOnWorkload);

function knownDatasources(known: Record<string, string>) {
  settingsMock.mockImplementation(async (ref) => {
    const uid = typeof ref === 'string' ? known[ref] : undefined;
    return uid ? ({ uid } as Awaited<ReturnType<typeof getDataSourceInstanceSettings>>) : undefined;
  });
}

function entity(id: number, name: string, overrides: Partial<KgEntity> = {}): KgEntity {
  return {
    id,
    name,
    type: 'Service',
    env: 'prod',
    site: 'us-east',
    namespace: 'shop',
    properties: { job: `shop/${name}` },
    insights: [],
    ...overrides,
  };
}

function mapping(name: string, dataSourceUid: string, labelMapping: Record<string, string>): TelemetryConfig {
  return { name, match: [], defaultConfig: false, dataSourceUid, priority: 1, labelMapping, fieldMapping: {} };
}

const loaded: AllSignalConfigs = {
  log: { status: 'ok', configs: [mapping('loki', 'loki-1', { name: 'service_name' })] },
  trace: { status: 'ok', configs: [mapping('tempo', 'tempo-1', { name: 'resource.service.name' })] },
  profile: { status: 'ok', configs: [mapping('pyro', 'pyro-1', { namespace: 'namespace' })] },
  metric: { status: 'ok', configs: [] },
};

const banking = entity(1, 'banking');
const payments = entity(2, 'payments');

describe('useSignalTargets', () => {
  beforeEach(() => {
    configsMock.mockReset().mockResolvedValue(loaded);
    settingMock.mockReset().mockResolvedValue({ status: 'ok', name: 'demo-prom' });
    namesMock.mockReset().mockResolvedValue(undefined);
    workloadMock.mockReset().mockResolvedValue(undefined);
    settingsMock.mockReset();
    knownDatasources({ 'demo-prom': 'prom-demo' });
    jest.spyOn(Date, 'now').mockReturnValue(1_700_000_045_000);
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('is loading until the configs and the Prometheus setting have loaded', async () => {
    const { result } = renderHook(() => useSignalTargets('kg-1', [banking]));

    expect(result.current).toEqual({ status: 'loading' });
    await waitFor(() => expect(result.current.status).toBe('ready'));
  });

  it('resolves the logs, traces, profiles and metrics targets of each entity, keyed by id', async () => {
    const { result } = renderHook(() => useSignalTargets('kg-1', [banking, payments]));

    await waitFor(() => expect(result.current.status).toBe('ready'));
    const targets = result.current.status === 'ready' ? result.current.targets : undefined;

    expect(targets?.get(1)).toMatchObject({
      log: {
        status: 'resolved',
        configName: 'loki',
        datasourceUid: 'loki-1',
        filters: [{ key: 'service_name', value: 'banking', operator: '=', kind: 'label' }],
      },
      trace: {
        status: 'resolved',
        configName: 'tempo',
        datasourceUid: 'tempo-1',
        filters: [{ key: 'resource.service.name', value: 'banking', operator: '=', kind: 'label' }],
      },
      profile: {
        status: 'resolved',
        configName: 'pyro',
        datasourceUid: 'pyro-1',
        filters: [
          { key: 'namespace', value: 'shop', operator: '=', kind: 'label' },
          { key: 'service_name', value: 'banking', operator: '=', kind: 'label' },
        ],
      },
      metric: {
        status: 'resolved',
        datasourceUid: 'prom-demo',
        filters: [
          { key: 'job', value: 'shop/banking', operator: '=', kind: 'label' },
          { key: 'service', value: '', operator: '=', kind: 'label' },
          { key: 'asserts_env', value: 'prod', operator: '=', kind: 'label' },
          { key: 'asserts_site', value: 'us-east', operator: '=', kind: 'label' },
          { key: 'namespace', value: 'shop', operator: '=', kind: 'label' },
          { key: 'asserts_request_type', value: 'client_connections', operator: '!=', kind: 'label' },
          { key: 'asserts_request_type', value: 'logger', operator: '!=', kind: 'label' },
        ],
        // Without the site, then without the namespace.
        alternatives: [
          [
            { key: 'job', value: 'shop/banking', operator: '=', kind: 'label' },
            { key: 'service', value: '', operator: '=', kind: 'label' },
            { key: 'asserts_env', value: 'prod', operator: '=', kind: 'label' },
            { key: 'namespace', value: 'shop', operator: '=', kind: 'label' },
            { key: 'asserts_request_type', value: 'client_connections', operator: '!=', kind: 'label' },
            { key: 'asserts_request_type', value: 'logger', operator: '!=', kind: 'label' },
          ],
          [
            { key: 'job', value: 'shop/banking', operator: '=', kind: 'label' },
            { key: 'service', value: '', operator: '=', kind: 'label' },
            { key: 'asserts_env', value: 'prod', operator: '=', kind: 'label' },
            { key: 'asserts_site', value: 'us-east', operator: '=', kind: 'label' },
            { key: 'asserts_request_type', value: 'client_connections', operator: '!=', kind: 'label' },
            { key: 'asserts_request_type', value: 'logger', operator: '!=', kind: 'label' },
          ],
        ],
      },
    });
    expect(targets?.get(2)?.log).toMatchObject({ filters: [{ key: 'service_name', value: 'payments' }] });
  });

  it('asks Pyroscope for the service names of the hour before the page opened, rounded to the minute', async () => {
    namesMock.mockResolvedValue(['ebpf/shop/banking']);

    const { result } = renderHook(() => useSignalTargets('kg-1', [banking]));

    await waitFor(() =>
      expect(result.current.status === 'ready' && result.current.targets.get(1)?.profile).toMatchObject({
        filters: [{ key: 'namespace' }, { key: 'service_name', value: 'ebpf/shop/banking' }],
      })
    );
    expect(namesMock).toHaveBeenCalledWith('pyro-1', 1_699_996_440_000, 1_700_000_040_000);
  });

  it('is ready with the entity name as service_name while Pyroscope has not answered', async () => {
    let answer: (values: string[]) => void = () => {};
    namesMock.mockReturnValue(new Promise((resolve) => (answer = resolve)));

    const { result } = renderHook(() => useSignalTargets('kg-1', [banking]));

    await waitFor(() => expect(result.current.status).toBe('ready'));
    expect(result.current.status === 'ready' && result.current.targets.get(1)?.profile).toMatchObject({
      filters: [{ key: 'namespace' }, { key: 'service_name', value: 'banking' }],
    });

    await act(async () => answer(['ebpf/shop/banking']));
    await waitFor(() =>
      expect(result.current.status === 'ready' && result.current.targets.get(1)?.profile).toMatchObject({
        filters: [{ key: 'namespace' }, { key: 'service_name', value: 'ebpf/shop/banking' }],
      })
    );
  });

  it('asks each profiles datasource once, however many services use it, and skips entities that are not Services', async () => {
    const pod = entity(3, 'banking-pod', { type: 'Pod' });

    const { result } = renderHook(() => useSignalTargets('kg-1', [banking, payments, pod]));

    await waitFor(() => expect(result.current.status).toBe('ready'));
    await act(async () => {});
    expect(namesMock).toHaveBeenCalledTimes(1);
  });

  it('does not ask Pyroscope for an entity that is not a Service', async () => {
    const { result } = renderHook(() => useSignalTargets('kg-1', [entity(3, 'banking-pod', { type: 'Pod' })]));

    await waitFor(() => expect(result.current.status).toBe('ready'));
    await act(async () => {});
    expect(namesMock).not.toHaveBeenCalled();
  });

  it('asks only the datasources of the services whose profiles target resolved', async () => {
    const prodOnly: TelemetryConfig = {
      ...mapping('pyro', 'pyro-1', { namespace: 'namespace' }),
      match: [{ property: 'asserts_env', op: '=', values: ['prod'] }],
    };
    configsMock.mockResolvedValue({ ...loaded, profile: { status: 'ok', configs: [prodOnly] } });

    const { result } = renderHook(() =>
      useSignalTargets('kg-1', [banking, entity(4, 'staging-api', { env: 'staging' })])
    );

    await waitFor(() => expect(result.current.status).toBe('ready'));
    await act(async () => {});
    expect(namesMock.mock.calls.map((call) => call[0])).toEqual(['pyro-1']);
  });

  it('does not ask Pyroscope when no profiles target resolved', async () => {
    configsMock.mockResolvedValue({ ...loaded, profile: { status: 'ok', configs: [] } });

    const { result } = renderHook(() => useSignalTargets('kg-1', [banking]));

    await waitFor(() => expect(result.current.status).toBe('ready'));
    await act(async () => {});
    expect(namesMock).not.toHaveBeenCalled();
  });

  it('does not reload anything when it rerenders with a new array holding the same entities', async () => {
    const { result, rerender } = renderHook(({ entities }) => useSignalTargets('kg-1', entities), {
      initialProps: { entities: [banking] },
    });
    await waitFor(() => expect(result.current.status).toBe('ready'));
    await act(async () => {});

    rerender({ entities: [{ ...banking }] });
    await act(async () => {});

    expect(configsMock).toHaveBeenCalledTimes(1);
    expect(settingMock).toHaveBeenCalledTimes(1);
    expect(namesMock).toHaveBeenCalledTimes(1);
  });

  it('reloads the configs when the Knowledge Graph datasource changes', async () => {
    const { result, rerender } = renderHook(({ uid }) => useSignalTargets(uid, [banking]), {
      initialProps: { uid: 'kg-1' },
    });
    await waitFor(() => expect(result.current.status).toBe('ready'));

    rerender({ uid: 'kg-2' });

    await waitFor(() => expect(configsMock).toHaveBeenCalledWith('kg-2'));
  });

  it('falls back to the default Prometheus datasource when the named one does not exist', async () => {
    knownDatasources({ 'grafanacloud-prom': 'grafanacloud-prom' });

    const { result } = renderHook(() => useSignalTargets('kg-1', [banking]));

    await waitFor(() => expect(result.current.status).toBe('ready'));
    expect(result.current.status === 'ready' && result.current.targets.get(1)?.metric).toMatchObject({
      status: 'resolved',
      datasourceUid: 'grafanacloud-prom',
    });
  });

  it('treats a datasource lookup that throws as a datasource that does not exist', async () => {
    settingsMock.mockRejectedValue(new Error('list failed'));

    const { result } = renderHook(() => useSignalTargets('kg-1', [banking]));

    await waitFor(() => expect(result.current.status).toBe('ready'));
    expect(result.current.status === 'ready' && result.current.targets.get(1)?.metric).toEqual({
      status: 'not-configured',
    });
  });

  it('reports every signal as unknown when loading the configs throws', async () => {
    configsMock.mockRejectedValue(new Error('boom'));

    const { result } = renderHook(() => useSignalTargets('kg-1', [banking]));

    await waitFor(() => expect(result.current.status).toBe('ready'));
    const targets = result.current.status === 'ready' ? result.current.targets.get(1) : undefined;
    expect(targets).toMatchObject({
      log: { status: 'unknown', message: 'boom' },
      trace: { status: 'unknown', message: 'boom' },
      profile: { status: 'unknown', message: 'boom' },
    });
  });
  describe('an instrumented service and the workload it runs on', () => {
    const router = entity(3, 'grafana-router', {
      env: 'ops-eu-south-0',
      site: undefined,
      namespace: undefined,
      properties: { job: 'grafana-router', service: 'grafana-router', otel_service: 'grafana-router' },
    });
    const workload = { name: 'router', namespace: 'grafana-router', cluster: 'ops-eu-south-0', container: 'router' };
    const label = (key: string, value: string) => ({ key, value, operator: '=' as const, kind: 'label' as const });

    it('asks for the workload of the instrumented services only, in the window of the page', async () => {
      const { result } = renderHook(() => useSignalTargets('kg-1', [banking, router]));

      await waitFor(() => expect(workloadMock).toHaveBeenCalled());
      await waitFor(() => expect(result.current.status).toBe('ready'));
      expect(workloadMock).toHaveBeenCalledTimes(1);
      expect(workloadMock).toHaveBeenCalledWith({
        datasourceUid: 'kg-1',
        entity: { id: 3, env: 'ops-eu-south-0' },
        startMs: 1_699_996_440_000,
        endMs: 1_700_000_040_000,
      });
    });

    it('adds the workload stream as the last logs selector, and names the profiles by the workload', async () => {
      workloadMock.mockResolvedValue(workload);
      namesMock.mockResolvedValue(['grafana-router/operator', 'ebpf/grafana-router/router']);

      const { result } = renderHook(() => useSignalTargets('kg-1', [router]));

      await waitFor(() =>
        expect(result.current.status === 'ready' && result.current.targets.get(3)?.profile).toMatchObject({
          filters: [label('service_name', 'ebpf/grafana-router/router'), label('cluster', 'ops-eu-south-0')],
        })
      );
      const targets = result.current.status === 'ready' ? result.current.targets.get(3) : undefined;
      expect(targets?.log).toMatchObject({
        alternatives: [
          [label('service', 'grafana-router')],
          [label('cluster', 'ops-eu-south-0'), label('namespace', 'grafana-router'), label('container', 'router')],
        ],
        steps: [{ kind: 'full' }, { kind: 'rename' }, { kind: 'workload' }],
      });
    });

    it('keeps the env on the workload stream, and does not add a second cluster', async () => {
      workloadMock.mockResolvedValue(workload);
      configsMock.mockResolvedValue({
        ...loaded,
        log: { status: 'ok', configs: [mapping('loki', 'loki-1', { job: 'job', asserts_env: 'env' })] },
      });

      const { result } = renderHook(() => useSignalTargets('kg-1', [router]));

      await waitFor(() =>
        expect(result.current.status === 'ready' && result.current.targets.get(3)?.log).toMatchObject({
          alternatives: expect.arrayContaining([
            [
              label('cluster', 'ops-eu-south-0'),
              label('namespace', 'grafana-router'),
              label('container', 'router'),
              label('env', 'ops-eu-south-0'),
            ],
          ]),
        })
      );

      configsMock.mockResolvedValue({
        ...loaded,
        log: { status: 'ok', configs: [mapping('loki', 'loki-1', { job: 'job', asserts_env: 'cluster' })] },
      });
      const again = renderHook(() => useSignalTargets('kg-1', [router]));

      await waitFor(() =>
        expect(again.result.current.status === 'ready' && again.result.current.targets.get(3)?.log).toMatchObject({
          alternatives: expect.arrayContaining([
            [label('cluster', 'ops-eu-south-0'), label('namespace', 'grafana-router'), label('container', 'router')],
          ]),
        })
      );
    });

    it('does not require a cluster label the config did not map when the env is mapped and a cluster is chosen', async () => {
      workloadMock.mockResolvedValue({ ...workload, cluster: undefined });
      configsMock.mockResolvedValue({
        ...loaded,
        log: { status: 'ok', configs: [mapping('loki', 'loki-1', { job: 'job', asserts_env: 'k8s_cluster_name' })] },
      });

      const { result } = renderHook(() => useSignalTargets('kg-1', [router], {}, { cluster: 'ops-eu-south-0' }));

      await waitFor(() =>
        expect(result.current.status === 'ready' && result.current.targets.get(3)?.log).toMatchObject({
          alternatives: expect.arrayContaining([
            [
              label('namespace', 'grafana-router'),
              label('container', 'router'),
              label('k8s_cluster_name', 'ops-eu-south-0'),
            ],
          ]),
        })
      );
      const log = result.current.status === 'ready' ? result.current.targets.get(3)?.log : undefined;
      const workloadStep = log?.status === 'resolved' ? log.alternatives?.at(-1) : undefined;
      expect(workloadStep?.map((filter) => filter.key)).not.toContain('cluster');
    });

    it('keeps the selectors the target already had before the workload stream', async () => {
      configsMock.mockResolvedValue({
        ...loaded,
        log: { status: 'ok', configs: [mapping('loki', 'loki-1', { job: 'job' })] },
      });
      workloadMock.mockResolvedValue(workload);

      const { result } = renderHook(() => useSignalTargets('kg-1', [router]));

      await waitFor(() =>
        expect(result.current.status === 'ready' && result.current.targets.get(3)?.log).toMatchObject({
          filters: [label('job', 'grafana-router')],
          alternatives: [
            [label('service_name', 'grafana-router')],
            [label('cluster', 'ops-eu-south-0'), label('namespace', 'grafana-router'), label('container', 'router')],
          ],
        })
      );
    });

    it('leaves the targets as the config gave them when the service runs on no workload', async () => {
      const { result } = renderHook(() => useSignalTargets('kg-1', [router]));

      await waitFor(() => expect(workloadMock).toHaveBeenCalled());
      await waitFor(() => expect(result.current.status).toBe('ready'));
      const targets = result.current.status === 'ready' ? result.current.targets.get(3) : undefined;
      expect(targets?.log).toMatchObject({ alternatives: [[label('service', 'grafana-router')]] });
      expect(targets?.profile).toMatchObject({ filters: [label('service_name', 'grafana-router')] });
    });

    it('does not ask again when the entities are a new array with the same services', async () => {
      const { rerender } = renderHook(({ list }) => useSignalTargets('kg-1', list), {
        initialProps: { list: [router] },
      });
      await waitFor(() => expect(workloadMock).toHaveBeenCalledTimes(1));

      rerender({ list: [{ ...router }] });
      await act(async () => {});

      expect(workloadMock).toHaveBeenCalledTimes(1);
    });
  });
  describe('data sources the user chose', () => {
    it('moves each chosen signal onto its data source and keeps the filters the config gave', async () => {
      const { result } = renderHook(() =>
        useSignalTargets('kg-1', [banking], {
          logs: 'loki-9',
          traces: 'tempo-9',
          profiles: 'pyro-9',
          metrics: 'prom-9',
        })
      );

      await waitFor(() => expect(result.current.status).toBe('ready'));
      const targets = result.current.status === 'ready' ? result.current.targets.get(1) : undefined;
      expect(targets).toMatchObject({
        log: { datasourceUid: 'loki-9', filters: [{ key: 'service_name', value: 'banking' }] },
        trace: { datasourceUid: 'tempo-9', filters: [{ key: 'resource.service.name', value: 'banking' }] },
        profile: { datasourceUid: 'pyro-9' },
        metric: { datasourceUid: 'prom-9' },
      });
    });

    it('asks the chosen profiles data source for the service names, not the one the config named', async () => {
      renderHook(() => useSignalTargets('kg-1', [banking], { profiles: 'pyro-9' }));

      await waitFor(() => expect(namesMock).toHaveBeenCalled());
      expect(namesMock).toHaveBeenCalledWith('pyro-9', expect.any(Number), expect.any(Number));
      expect(namesMock).not.toHaveBeenCalledWith('pyro-1', expect.anything(), expect.anything());
    });

    it('leaves the data sources of the config when nothing is chosen', async () => {
      const { result } = renderHook(() => useSignalTargets('kg-1', [banking], {}));

      await waitFor(() => expect(result.current.status).toBe('ready'));
      const targets = result.current.status === 'ready' ? result.current.targets.get(1) : undefined;
      expect(targets).toMatchObject({
        log: { datasourceUid: 'loki-1' },
        trace: { datasourceUid: 'tempo-1' },
        profile: { datasourceUid: 'pyro-1' },
        metric: { datasourceUid: 'prom-demo' },
      });
    });

    it('resolves again when the choice changes, and not when it is a new object with the same data sources', async () => {
      const list = [banking];
      const { result, rerender } = renderHook(({ choices }) => useSignalTargets('kg-1', list, choices), {
        initialProps: { choices: { logs: 'loki-9' } },
      });
      await waitFor(() => expect(result.current.status).toBe('ready'));
      const first = result.current;

      rerender({ choices: { logs: 'loki-9' } });
      expect(result.current).toBe(first);

      rerender({ choices: { logs: 'loki-10' } });
      expect(result.current.status === 'ready' && result.current.targets.get(1)?.log).toMatchObject({
        datasourceUid: 'loki-10',
      });
    });
  });
});
