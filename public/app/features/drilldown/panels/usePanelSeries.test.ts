import { act, renderHook, waitFor } from '@testing-library/react';

import { type TargetFilter } from '../telemetry/mapEntityToFilters';
import { type ServiceTargets } from '../telemetry/useSignalTargets';

import {
  fetchErrorLogSeries,
  fetchLatencySeries,
  fetchProfileSeries,
  fetchQuietLogSeries,
  fetchTraceSeries,
  type PanelResult,
} from './panelClient';
import { usePanelSeries } from './usePanelSeries';

jest.mock('./panelClient', () => ({
  fetchErrorLogSeries: jest.fn(),
  fetchLatencySeries: jest.fn(),
  fetchProfileSeries: jest.fn(),
  fetchQuietLogSeries: jest.fn(),
  fetchTraceSeries: jest.fn(),
}));

const traces = jest.mocked(fetchTraceSeries);
const metrics = jest.mocked(fetchLatencySeries);
const logs = jest.mocked(fetchErrorLogSeries);
const profiles = jest.mocked(fetchProfileSeries);
const quiet = jest.mocked(fetchQuietLogSeries);

const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };

const label = (key: string, value: string): TargetFilter => ({ key, value, operator: '=', kind: 'label' });
const field = (key: string, value: string): TargetFilter => ({ key, value, operator: '=', kind: 'field' });

function resolved(datasourceUid: string, ...filters: TargetFilter[]) {
  return { status: 'resolved' as const, configName: 'config', datasourceUid, filters };
}

function withAlternatives(datasourceUid: string, filters: TargetFilter[], ...alternatives: TargetFilter[][]) {
  return { status: 'resolved' as const, configName: 'config', datasourceUid, filters, alternatives };
}

function targets(overrides: Partial<ServiceTargets> = {}): ServiceTargets {
  return {
    trace: resolved('tempo-1', label('resource.service.name', 'banking')),
    metric: { status: 'resolved', datasourceUid: 'prom-1', filters: [label('service', 'banking')] },
    log: resolved('loki-1', label('service_name', 'banking')),
    profile: resolved('pyro-1', label('service_name', 'banking')),
    ...overrides,
  };
}

const identity = [label('service_name', 'banking-svc')];
const config = [label('job', 'banking')];

const data = (name: string): PanelResult => ({ status: 'data', series: [{ name, times: [1], values: [2] }] });
const found = (name: string, selector: string) => ({ ...data(name), selector });

function deferred() {
  let resolve: (result: PanelResult) => void = () => {};
  const promise = new Promise<PanelResult>((r) => (resolve = r));
  return { promise, resolve };
}

describe('usePanelSeries', () => {
  beforeEach(() => {
    for (const fetcher of [traces, metrics, logs, profiles, quiet]) {
      fetcher.mockReset();
    }
    traces.mockResolvedValue(data('ok'));
    metrics.mockResolvedValue(data('p95'));
    logs.mockResolvedValue(data('errors'));
    profiles.mockResolvedValue(data('cpu'));
    quiet.mockResolvedValue({ status: 'empty' });
  });

  it('loads the four panels from the datasource and query of each resolved target', async () => {
    const { result } = renderHook(() => usePanelSeries(targets(), range));

    expect(result.current).toEqual({
      traces: { status: 'loading' },
      metrics: { status: 'loading' },
      logs: { status: 'loading' },
      profiles: { status: 'loading' },
    });
    await waitFor(() => expect(result.current.profiles.status).toBe('data'));

    expect(result.current).toMatchObject({
      traces: found('ok', 'resource.service.name="banking"'),
      metrics: found('p95', 'service="banking"'),
      logs: found('errors', 'service_name="banking"'),
      profiles: found('cpu', 'service_name="banking"'),
    });
    expect(traces).toHaveBeenCalledWith(
      'tempo-1',
      '{ resource.service.name="banking" } | count_over_time() by (status)',
      range,
      expect.any(AbortSignal)
    );
    expect(metrics).toHaveBeenCalledWith(
      'prom-1',
      'max(asserts:latency:service:p95{service="banking"})',
      range,
      expect.any(AbortSignal)
    );
    expect(logs).toHaveBeenCalledWith(
      'loki-1',
      'sum(count_over_time({service_name="banking"} | detected_level="error" [60s]))',
      range,
      expect.any(AbortSignal)
    );
    expect(profiles).toHaveBeenCalledWith('pyro-1', '{service_name="banking"}', range, expect.any(AbortSignal));
  });

  it('does not query a signal that is not configured, or whose filters give no query, and keeps the rest working', async () => {
    const { result } = renderHook(() =>
      usePanelSeries(
        targets({
          trace: { status: 'not-configured' },
          metric: { status: 'not-configured' },
          log: resolved('loki-1', field('pod', 'banking-1')),
        }),
        range
      )
    );

    await waitFor(() => expect(result.current.profiles.status).toBe('data'));
    expect(result.current.traces).toEqual({ status: 'not-configured' });
    expect(result.current.metrics).toEqual({ status: 'not-configured' });
    expect(result.current.logs).toEqual({ status: 'not-configured' });
    expect(traces).not.toHaveBeenCalled();
    expect(metrics).not.toHaveBeenCalled();
    expect(logs).not.toHaveBeenCalled();
  });

  it('passes on an unknown signal with its message, without querying it', async () => {
    const { result } = renderHook(() =>
      usePanelSeries(targets({ trace: { status: 'unknown', message: 'no access' } }), range)
    );

    await waitFor(() => expect(result.current.logs.status).toBe('data'));
    expect(result.current.traces).toEqual({ status: 'unknown', message: 'no access' });
    expect(traces).not.toHaveBeenCalled();
  });

  it('shows a panel whose datasource fails as an error and leaves the other panels alone', async () => {
    logs.mockResolvedValue({ status: 'error', message: 'loki down', httpStatus: 502 });
    traces.mockRejectedValue(new Error('unexpected'));

    const { result } = renderHook(() => usePanelSeries(targets(), range));

    await waitFor(() => expect(result.current.profiles.status).toBe('data'));
    await waitFor(() => expect(result.current.traces.status).toBe('error'));
    expect(result.current.logs).toEqual({
      status: 'error',
      message: 'loki down',
      httpStatus: 502,
      selector: 'service_name="banking"',
    });
    expect(result.current.traces).toEqual({ status: 'error', message: 'unexpected' });
    expect(result.current.metrics).toMatchObject(found('p95', 'service="banking"'));
  });

  it('loads a panel again when its query changes, showing loading rather than the earlier answer, and aborts the earlier request', async () => {
    const second = deferred();
    profiles.mockResolvedValueOnce(data('first')).mockReturnValueOnce(second.promise);
    const { result, rerender } = renderHook(({ current }) => usePanelSeries(current, range), {
      initialProps: { current: targets() },
    });
    await waitFor(() => expect(result.current.profiles).toMatchObject(found('first', 'service_name="banking"')));
    const firstSignal = profiles.mock.calls[0][3];

    rerender({ current: targets({ profile: resolved('pyro-1', label('service_name', 'ebpf/shop/banking')) }) });

    expect(result.current.profiles).toEqual({ status: 'loading' });
    expect(firstSignal?.aborted).toBe(true);
    expect(profiles).toHaveBeenLastCalledWith(
      'pyro-1',
      '{service_name="ebpf/shop/banking"}',
      range,
      expect.any(AbortSignal)
    );
    await act(async () => second.resolve(data('second')));
    expect(result.current.profiles).toMatchObject(found('second', 'service_name="ebpf/shop/banking"'));
    expect(traces).toHaveBeenCalledTimes(1);
  });

  it('ignores an answer that arrives after its query was replaced', async () => {
    const stale = deferred();
    profiles.mockReturnValueOnce(stale.promise).mockResolvedValueOnce(data('current'));
    const { result, rerender } = renderHook(({ current }) => usePanelSeries(current, range), {
      initialProps: { current: targets() },
    });

    rerender({ current: targets({ profile: resolved('pyro-1', label('service_name', 'other')) }) });
    await waitFor(() => expect(result.current.profiles).toMatchObject(found('current', 'service_name="other"')));
    await act(async () => stale.resolve(data('stale')));

    expect(result.current.profiles).toMatchObject(found('current', 'service_name="other"'));
  });

  it('ignores an error that arrives after its query was replaced', async () => {
    let failStale: (error: Error) => void = () => {};
    profiles
      .mockReturnValueOnce(new Promise<PanelResult>((_, reject) => (failStale = reject)))
      .mockResolvedValueOnce(data('current'));
    const { result, rerender } = renderHook(({ current }) => usePanelSeries(current, range), {
      initialProps: { current: targets() },
    });

    rerender({ current: targets({ profile: resolved('pyro-1', label('service_name', 'other')) }) });
    await waitFor(() => expect(result.current.profiles).toMatchObject(found('current', 'service_name="other"')));
    await act(async () => failStale(new Error('late failure')));

    expect(result.current.profiles).toMatchObject(found('current', 'service_name="other"'));
  });

  it('does not load again for new target objects that hold the same datasource and filters', async () => {
    const { result, rerender } = renderHook(({ current }) => usePanelSeries(current, range), {
      initialProps: { current: targets() },
    });
    await waitFor(() => expect(result.current.profiles.status).toBe('data'));

    rerender({ current: targets() });
    await act(async () => {});

    expect(traces).toHaveBeenCalledTimes(1);
    expect(profiles).toHaveBeenCalledTimes(1);
  });

  it('loads every panel again when the range changes', async () => {
    const { result, rerender } = renderHook(({ r }) => usePanelSeries(targets(), r), { initialProps: { r: range } });
    await waitFor(() => expect(result.current.profiles.status).toBe('data'));

    rerender({ r: { startMs: range.startMs + 60_000, endMs: range.endMs + 60_000 } });

    expect(result.current.traces).toEqual({ status: 'loading' });
    await waitFor(() => expect(traces).toHaveBeenCalledTimes(2));
    expect(traces.mock.calls[1][2]).toEqual({ startMs: 1_700_000_100_000, endMs: 1_700_003_700_000 });
  });

  describe('selectors to try in order', () => {
    const empty: PanelResult = { status: 'empty' };

    it('tries the next selector when one finds nothing, and keeps the data of the first that has some', async () => {
      logs.mockResolvedValueOnce(empty).mockResolvedValueOnce(data('errors'));

      const { result } = renderHook(() =>
        usePanelSeries(targets({ log: withAlternatives('loki-1', config, identity) }), range)
      );

      await waitFor(() => expect(result.current.logs.status).toBe('data'));
      expect(result.current.logs).toMatchObject(found('errors', 'service_name="banking-svc"'));
      expect(logs.mock.calls.map((call) => call[1])).toEqual([
        'sum(count_over_time({job="banking"} | detected_level="error" [60s]))',
        'sum(count_over_time({service_name="banking-svc"} | detected_level="error" [60s]))',
      ]);
    });

    it('says which step found the data, and the steps tried up to it', async () => {
      logs.mockResolvedValueOnce(empty).mockResolvedValueOnce(data('errors'));
      const named = {
        ...withAlternatives('loki-1', config, identity),
        steps: [
          { kind: 'full' as const, dropped: [] },
          { kind: 'drop' as const, dropped: [label('namespace', 'shop')] },
        ],
      };

      const { result } = renderHook(() => usePanelSeries(targets({ log: named }), range));

      await waitFor(() => expect(result.current.logs.status).toBe('data'));
      expect(result.current.logs).toMatchObject({
        step: {
          index: 1,
          meta: { kind: 'drop', dropped: [label('namespace', 'shop')] },
          selector: 'service_name="banking-svc"',
          tried: [
            { kind: 'full', dropped: [] },
            { kind: 'drop', dropped: [label('namespace', 'shop')] },
          ],
        },
      });
    });

    it('sends a filter that appears twice once', async () => {
      const twice = [label('job', 'banking'), label('cluster', 'ops'), label('cluster', 'ops')];

      renderHook(() => usePanelSeries(targets({ log: resolved('loki-1', ...twice) }), range));

      await waitFor(() => expect(logs).toHaveBeenCalled());
      expect(logs.mock.calls[0][1]).toBe(
        'sum(count_over_time({job="banking", cluster="ops"} | detected_level="error" [60s]))'
      );
    });

    it('does not ask for the next selector once one has data', async () => {
      const { result } = renderHook(() =>
        usePanelSeries(targets({ trace: withAlternatives('tempo-1', config, identity) }), range)
      );

      await waitFor(() => expect(result.current.traces.status).toBe('data'));
      expect(traces).toHaveBeenCalledTimes(1);
      expect(result.current.traces).toMatchObject({ selector: 'job="banking"' });
    });

    it('stops at an error and shows it with the selector that failed', async () => {
      profiles.mockResolvedValueOnce({ status: 'error', message: 'pyroscope down', httpStatus: 502 });

      const { result } = renderHook(() =>
        usePanelSeries(targets({ profile: withAlternatives('pyro-1', config, identity) }), range)
      );

      await waitFor(() => expect(result.current.profiles.status).toBe('error'));
      expect(result.current.profiles).toEqual({
        status: 'error',
        message: 'pyroscope down',
        httpStatus: 502,
        selector: 'job="banking"',
      });
      expect(profiles).toHaveBeenCalledTimes(1);
    });

    it('is empty, with every selector it asked for in order, when none has data', async () => {
      traces.mockResolvedValue(empty);

      const { result } = renderHook(() =>
        usePanelSeries(targets({ trace: withAlternatives('tempo-1', config, identity) }), range)
      );

      await waitFor(() => expect(result.current.traces.status).toBe('empty'));
      expect(result.current.traces).toEqual({
        status: 'empty',
        tried: ['job="banking"', 'service_name="banking-svc"'],
      });
    });

    it('asks a query once when an alternative builds the same query as the config', async () => {
      traces.mockResolvedValue(empty);

      const { result } = renderHook(() =>
        usePanelSeries(targets({ trace: withAlternatives('tempo-1', config, config) }), range)
      );

      await waitFor(() => expect(result.current.traces.status).toBe('empty'));
      expect(traces).toHaveBeenCalledTimes(1);
      expect(result.current.traces).toEqual({ status: 'empty', tried: ['job="banking"'] });
    });

    it('skips an alternative that gives no query', async () => {
      const { result } = renderHook(() =>
        usePanelSeries(targets({ trace: withAlternatives('tempo-1', config, [field('pod', 'x')]) }), range)
      );

      await waitFor(() => expect(result.current.traces.status).toBe('data'));
      expect(traces).toHaveBeenCalledTimes(1);
    });

    it('loads again when the alternatives change', async () => {
      const { result, rerender } = renderHook(({ current }) => usePanelSeries(current, range), {
        initialProps: { current: targets({ trace: withAlternatives('tempo-1', config, identity) }) },
      });
      await waitFor(() => expect(result.current.traces.status).toBe('data'));

      rerender({ current: targets({ trace: withAlternatives('tempo-1', config, [label('other', 'x')]) }) });

      expect(result.current.traces).toEqual({ status: 'loading' });
      await waitFor(() => expect(result.current.traces.status).toBe('data'));
      expect(traces).toHaveBeenCalledTimes(2);
    });
  });

  describe('a log stream with lines and no error lines', () => {
    const zero: PanelResult = { status: 'data', series: [{ name: 'errors', times: [1, 2], values: [0, 0] }] };

    it('counts as zero errors, from the selector whose stream has lines', async () => {
      logs.mockResolvedValue({ status: 'empty' });
      quiet.mockResolvedValue(zero);

      const { result } = renderHook(() => usePanelSeries(targets(), range));

      await waitFor(() => expect(result.current.logs.status).toBe('data'));
      expect(result.current.logs).toMatchObject({ ...zero, selector: 'service_name="banking"' });
      expect(quiet).toHaveBeenCalledWith('loki-1', '{service_name="banking"}', range, expect.any(AbortSignal));
    });

    it('reads the stream with its field filters, as the error count does', async () => {
      logs.mockResolvedValue({ status: 'empty' });

      renderHook(() =>
        usePanelSeries(
          targets({ log: resolved('loki-1', label('service_name', 'banking'), field('pod', 'b-1')) }),
          range
        )
      );

      await waitFor(() => expect(quiet).toHaveBeenCalled());
      expect(quiet.mock.calls[0][1]).toBe('{service_name="banking"} | pod="b-1"');
    });

    it('goes on to the next selector when the stream has no line, and is empty when none has', async () => {
      logs.mockResolvedValue({ status: 'empty' });

      const { result } = renderHook(() =>
        usePanelSeries(targets({ log: withAlternatives('loki-1', config, identity) }), range)
      );

      await waitFor(() => expect(result.current.logs.status).toBe('empty'));
      expect(quiet).toHaveBeenCalledTimes(2);
      expect(result.current.logs).toEqual({ status: 'empty', tried: ['job="banking"', 'service_name="banking-svc"'] });
    });

    it('stops at an error from the lines query', async () => {
      logs.mockResolvedValue({ status: 'empty' });
      quiet.mockResolvedValue({ status: 'error', message: 'loki down' });

      const { result } = renderHook(() =>
        usePanelSeries(targets({ log: withAlternatives('loki-1', config, identity) }), range)
      );

      await waitFor(() => expect(result.current.logs.status).toBe('error'));
      expect(result.current.logs).toEqual({ status: 'error', message: 'loki down', selector: 'job="banking"' });
      expect(logs).toHaveBeenCalledTimes(1);
    });

    it('is not asked for traces, metrics or profiles, which have no such case', async () => {
      traces.mockResolvedValue({ status: 'empty' });
      metrics.mockResolvedValue({ status: 'empty' });
      profiles.mockResolvedValue({ status: 'empty' });

      const { result } = renderHook(() => usePanelSeries(targets(), range));

      await waitFor(() => expect(result.current.profiles.status).toBe('empty'));
      await waitFor(() => expect(result.current.traces.status).toBe('empty'));
      expect(result.current.metrics.status).toBe('empty');
      expect(quiet).not.toHaveBeenCalledWith('prom-1', expect.anything(), range, expect.anything());
      expect(quiet.mock.calls.every((call) => call[0] === 'loki-1')).toBe(true);
    });
  });

  it('aborts the requests when the page goes away', async () => {
    const { unmount } = renderHook(() => usePanelSeries(targets(), range));
    await waitFor(() => expect(traces).toHaveBeenCalled());
    const signals = [traces, metrics, logs, profiles].map((fetcher) => fetcher.mock.calls[0][3]);

    unmount();

    expect(signals.map((signal) => signal?.aborted)).toEqual([true, true, true, true]);
  });
});
