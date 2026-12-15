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

function targets(overrides: Partial<ServiceTargets> = {}): ServiceTargets {
  return {
    trace: resolved('tempo-1', label('resource.service.name', 'banking')),
    metric: { status: 'resolved', datasourceUid: 'prom-1', filters: [label('service', 'banking')] },
    log: resolved('loki-1', label('service_name', 'banking')),
    profile: resolved('pyro-1', label('service_name', 'banking')),
    ...overrides,
  };
}

const data = (name: string): PanelResult => ({ status: 'data', series: [{ name, times: [1], values: [2] }] });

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
      traces: data('ok'),
      metrics: data('p95'),
      logs: data('errors'),
      profiles: data('cpu'),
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
    expect(result.current.logs).toEqual({ status: 'error', message: 'loki down', httpStatus: 502 });
    expect(result.current.traces).toEqual({ status: 'error', message: 'unexpected' });
    expect(result.current.metrics).toMatchObject(data('p95'));
  });

  it('loads a panel again when its query changes, showing loading rather than the earlier answer, and aborts the earlier request', async () => {
    const second = deferred();
    profiles.mockResolvedValueOnce(data('first')).mockReturnValueOnce(second.promise);
    const { result, rerender } = renderHook(({ current }) => usePanelSeries(current, range), {
      initialProps: { current: targets() },
    });
    await waitFor(() => expect(result.current.profiles).toMatchObject(data('first')));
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
    expect(result.current.profiles).toMatchObject(data('second'));
    expect(traces).toHaveBeenCalledTimes(1);
  });

  it('ignores an answer that arrives after its query was replaced', async () => {
    const stale = deferred();
    profiles.mockReturnValueOnce(stale.promise).mockResolvedValueOnce(data('current'));
    const { result, rerender } = renderHook(({ current }) => usePanelSeries(current, range), {
      initialProps: { current: targets() },
    });

    rerender({ current: targets({ profile: resolved('pyro-1', label('service_name', 'other')) }) });
    await waitFor(() => expect(result.current.profiles).toMatchObject(data('current')));
    await act(async () => stale.resolve(data('stale')));

    expect(result.current.profiles).toMatchObject(data('current'));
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
    await waitFor(() => expect(result.current.profiles).toMatchObject(data('current')));
    await act(async () => failStale(new Error('late failure')));

    expect(result.current.profiles).toMatchObject(data('current'));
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

  describe('one query per signal', () => {
    const empty: PanelResult = { status: 'empty' };

    it('sends a filter that appears twice once', async () => {
      const twice = [label('job', 'banking'), label('cluster', 'ops'), label('cluster', 'ops')];

      renderHook(() => usePanelSeries(targets({ log: resolved('loki-1', ...twice) }), range));

      await waitFor(() => expect(logs).toHaveBeenCalled());
      expect(logs.mock.calls[0][1]).toBe(
        'sum(count_over_time({job="banking", cluster="ops"} | detected_level="error" [60s]))'
      );
    });

    it('asks each datasource once, and shows an error with its message', async () => {
      profiles.mockResolvedValueOnce({ status: 'error', message: 'pyroscope down', httpStatus: 502 });

      const { result } = renderHook(() => usePanelSeries(targets(), range));

      await waitFor(() => expect(result.current.profiles.status).toBe('error'));
      expect(result.current.profiles).toEqual({ status: 'error', message: 'pyroscope down', httpStatus: 502 });
      expect(profiles).toHaveBeenCalledTimes(1);
    });

    it('is empty when the datasource has no data for the selector, after one request', async () => {
      traces.mockResolvedValue(empty);

      const { result } = renderHook(() => usePanelSeries(targets(), range));

      await waitFor(() => expect(result.current.traces.status).toBe('empty'));
      expect(result.current.traces).toEqual({ status: 'empty' });
      expect(traces).toHaveBeenCalledTimes(1);
    });

    it('loads again when the filters change', async () => {
      const { result, rerender } = renderHook(({ current }) => usePanelSeries(current, range), {
        initialProps: { current: targets() },
      });
      await waitFor(() => expect(result.current.traces.status).toBe('data'));

      rerender({ current: targets({ trace: resolved('tempo-1', label('other', 'x')) }) });

      expect(result.current.traces).toEqual({ status: 'loading' });
      await waitFor(() => expect(result.current.traces.status).toBe('data'));
      expect(traces).toHaveBeenCalledTimes(2);
    });
  });

  describe('a log stream with lines and no error lines', () => {
    const zero: PanelResult = { status: 'data', series: [{ name: 'errors', times: [1, 2], values: [0, 0] }] };

    it('counts as zero errors, when the stream has lines', async () => {
      logs.mockResolvedValue({ status: 'empty' });
      quiet.mockResolvedValue(zero);

      const { result } = renderHook(() => usePanelSeries(targets(), range));

      await waitFor(() => expect(result.current.logs.status).toBe('data'));
      expect(result.current.logs).toEqual(zero);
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

    it('is empty when the stream has no line either', async () => {
      logs.mockResolvedValue({ status: 'empty' });

      const { result } = renderHook(() => usePanelSeries(targets(), range));

      await waitFor(() => expect(result.current.logs.status).toBe('empty'));
      expect(quiet).toHaveBeenCalledTimes(1);
      expect(result.current.logs).toEqual({ status: 'empty' });
    });

    it('stops at an error from the lines query', async () => {
      logs.mockResolvedValue({ status: 'empty' });
      quiet.mockResolvedValue({ status: 'error', message: 'loki down' });

      const { result } = renderHook(() => usePanelSeries(targets(), range));

      await waitFor(() => expect(result.current.logs.status).toBe('error'));
      expect(result.current.logs).toEqual({ status: 'error', message: 'loki down' });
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
