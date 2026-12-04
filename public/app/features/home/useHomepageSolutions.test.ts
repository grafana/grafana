import { act, renderHook } from '@testing-library/react';

import { type DataSourceInstanceListItem, store } from '@grafana/data';

import { detectIrmSignal } from './solutions/irmSignal';
import { kubernetesDetection, kubernetesSolution } from './solutions/kubernetesSolution';
import { logsSolution } from './solutions/logsSolution';
import { metricsDetection, metricsSolution } from './solutions/metricsSolution';
import { solutionFilterStorageKey } from './solutions/solutionFilter';
import { probeSpanMetrics } from './solutions/spanMetricsSignal';
import { syntheticsDetection, syntheticsSolution } from './solutions/syntheticsSolution';
import { tracesSolution } from './solutions/tracesSolution';
import { type Solution, type SolutionId } from './solutions/types';
import { TEAM_SCOPE_OFF, type TeamScope } from './teamScope/teamScope';
import { stubTeamScope } from './teamScope/test-utils';
import { type HomepageSolutions, useHomepageSolutions } from './useHomepageSolutions';

jest.mock('./solutions/kubernetesSolution', () => ({ kubernetesSolution: jest.fn(), kubernetesDetection: jest.fn() }));
jest.mock('./solutions/logsSolution', () => ({ logsSolution: jest.fn() }));
jest.mock('./solutions/metricsSolution', () => ({ metricsSolution: jest.fn(), metricsDetection: jest.fn() }));
jest.mock('./solutions/tracesSolution', () => ({ tracesSolution: jest.fn() }));
jest.mock('./solutions/syntheticsSolution', () => ({ syntheticsSolution: jest.fn(), syntheticsDetection: jest.fn() }));
jest.mock('./solutions/spanMetricsSignal', () => ({ probeSpanMetrics: jest.fn() }));
jest.mock('./solutions/irmSignal', () => ({ detectIrmSignal: jest.fn() }));

// `satisfies` keeps every solution present; `jest.mocked` keeps each factory's own signature.
const mockFactories = jest.mocked({
  kubernetes: kubernetesSolution,
  traces: tracesSolution,
  metrics: metricsSolution,
  logs: logsSolution,
  synthetics: syntheticsSolution,
} satisfies Record<SolutionId, (...args: never[]) => Solution>);
const mockProbeSpanMetrics = jest.mocked(probeSpanMetrics);
const mockDetectIrmSignal = jest.mocked(detectIrmSignal);

const datasource: DataSourceInstanceListItem = {
  uid: 'prometheus',
  name: 'Prometheus',
  type: 'prometheus',
  meta: { id: 'prometheus' } as DataSourceInstanceListItem['meta'],
};
// The detections the owner hands to every filtered solution it creates.
const detectKubernetes = jest.fn(async () => ({ status: 'active' as const, datasource }));
const detectMetrics = jest.fn(async () => ({ status: 'active' as const, datasource }));
const detectSynthetics = jest.fn(async () => ({ status: 'inactive' as const, datasource: null }));

function solution(id: SolutionId, status: 'active' | 'inactive' | 'unknown' = 'inactive'): Solution {
  return {
    id,
    title: id,
    icon: 'chart-line',
    signal: jest.fn(async () => status),
    datasource: jest.fn(async () => (status === 'active' ? datasource : null)),
    needsAttention: jest.fn(async () => false),
    stats: jest.fn(async () => null),
    refinedStats: jest.fn(async () => null),
    sparkline: jest.fn(async () => null),
    cta: jest.fn(async () => null),
    alert: jest.fn(async () => null),
    offer: jest.fn(async () => null),
  };
}

/** Renders the hook on a homepage of `teamScope`: by default one that shows the whole stack. */
function renderSolutions(teamScope: TeamScope = TEAM_SCOPE_OFF) {
  return renderHook(() => useHomepageSolutions(teamScope));
}

/** Stores `scope` as the filter of `id`'s card, bound to the datasource the card reads. */
function storeFilter(id: SolutionId, scope: object) {
  const filter = { datasourceUid: 'prometheus', datasourceName: 'Prometheus', ...scope };
  act(() => {
    store.set(solutionFilterStorageKey(id), JSON.stringify(filter));
  });
  return filter;
}

/** Expects `id`'s solution, and no other, to have been recreated since `first`. */
function expectOnlyRecreated(id: SolutionId, first: HomepageSolutions, current: HomepageSolutions) {
  current.solutions.forEach((solution, i) => {
    if (solution.id === id) {
      expect(solution).not.toBe(first.solutions[i]);
    } else {
      expect(solution).toBe(first.solutions[i]);
    }
  });
  expect(current.signals).toBe(first.signals);
  for (const other of Object.keys(mockFactories) as SolutionId[]) {
    expect(mockFactories[other]).toHaveBeenCalledTimes(other === id ? 2 : 1);
  }
}

let fixtures: Record<SolutionId, Solution>;

beforeEach(() => {
  window.localStorage.clear();
  fixtures = {
    kubernetes: solution('kubernetes', 'active'),
    traces: solution('traces', 'unknown'),
    metrics: solution('metrics', 'active'),
    logs: solution('logs', 'inactive'),
    synthetics: solution('synthetics'),
  };
  for (const id of Object.keys(mockFactories) as SolutionId[]) {
    mockFactories[id].mockReset().mockImplementation(() => fixtures[id]);
  }
  detectKubernetes.mockClear();
  detectMetrics.mockClear();
  detectSynthetics.mockClear();
  jest.mocked(kubernetesDetection).mockReset().mockReturnValue(detectKubernetes);
  jest.mocked(metricsDetection).mockReset().mockReturnValue(detectMetrics);
  jest.mocked(syntheticsDetection).mockReset().mockReturnValue(detectSynthetics);
  mockProbeSpanMetrics.mockReset().mockResolvedValue(datasource);
  mockDetectIrmSignal.mockReset().mockResolvedValue('inactive');
});

describe('useHomepageSolutions', () => {
  it('constructs every solution once without eagerly reading any fact', () => {
    renderSolutions();

    for (const id of Object.keys(mockFactories) as SolutionId[]) {
      expect(mockFactories[id]).toHaveBeenCalledTimes(1);
      for (const getter of [
        fixtures[id].signal,
        fixtures[id].datasource,
        fixtures[id].needsAttention,
        fixtures[id].stats,
        fixtures[id].refinedStats,
        fixtures[id].sparkline,
        fixtures[id].cta,
        fixtures[id].alert,
        fixtures[id].offer,
      ]) {
        expect(getter).not.toHaveBeenCalled();
      }
    }
    expect(mockProbeSpanMetrics).not.toHaveBeenCalled();
    expect(mockDetectIrmSignal).not.toHaveBeenCalled();
    expect(detectKubernetes).not.toHaveBeenCalled();
    expect(detectMetrics).not.toHaveBeenCalled();
    expect(detectSynthetics).not.toHaveBeenCalled();
  });

  it('returns solutions in display order, the same ones for the Overview to place', () => {
    const { result } = renderSolutions();

    expect(result.current.solutions.map(({ id }) => id)).toEqual([
      'kubernetes',
      'metrics',
      'logs',
      'traces',
      'synthetics',
    ]);
    expect(result.current.overview).toBe(result.current.solutions);
  });

  it('keeps the registry and its solution instances stable across rerenders', () => {
    const { result, rerender } = renderSolutions();
    const first = result.current;

    rerender();

    expect(result.current).toBe(first);
    for (const factory of Object.values(mockFactories)) {
      expect(factory).toHaveBeenCalledTimes(1);
    }
  });

  it('assembles the cross-solution signal snapshot only when requested', async () => {
    const { result } = renderSolutions();

    await expect(result.current.signals()).resolves.toEqual({
      metrics: 'active',
      logs: 'inactive',
      traces: 'unknown',
      kubernetes: 'active',
      spanMetrics: 'active',
      synthetics: 'inactive',
      irm: 'inactive',
    });
    // The filtered solutions' signals come from the shared detections, not from a solution instance.
    expect(detectMetrics).toHaveBeenCalledTimes(1);
    expect(detectKubernetes).toHaveBeenCalledTimes(1);
    expect(detectSynthetics).toHaveBeenCalledTimes(1);
    expect(fixtures.metrics.signal).not.toHaveBeenCalled();
    expect(fixtures.kubernetes.signal).not.toHaveBeenCalled();
    expect(fixtures.synthetics.signal).not.toHaveBeenCalled();
    expect(fixtures.logs.signal).toHaveBeenCalledTimes(1);
    expect(fixtures.traces.signal).toHaveBeenCalledTimes(1);
    expect(mockProbeSpanMetrics).toHaveBeenCalledTimes(1);
    expect(mockDetectIrmSignal).toHaveBeenCalledTimes(1);
  });

  it('shares the memoized span-metrics and IRM probes between repeated snapshot reads', async () => {
    const { result } = renderSolutions();

    await Promise.all([result.current.signals(), result.current.signals()]);

    expect(mockProbeSpanMetrics).toHaveBeenCalledTimes(1);
    expect(mockDetectIrmSignal).toHaveBeenCalledTimes(1);
  });

  it('maps a rejecting solution signal to unknown without rejecting the snapshot', async () => {
    fixtures.logs.signal = jest.fn(async () => {
      throw new Error('Loki unavailable');
    });
    const { result } = renderSolutions();

    await expect(result.current.signals()).resolves.toEqual({
      metrics: 'active',
      logs: 'unknown',
      traces: 'unknown',
      kubernetes: 'active',
      spanMetrics: 'active',
      synthetics: 'inactive',
      irm: 'inactive',
    });
  });

  it.each([
    {
      solution: 'metrics' as const,
      scope: { excludes: [{ label: 'instance', regex: 'cache-.*' }] },
      detect: detectMetrics,
    },
    {
      solution: 'synthetics' as const,
      scope: { job: ['canary'], instance: [], probe: [] },
      detect: detectSynthetics,
    },
  ])('recreates only the $solution solution when its filter changes', ({ solution: id, scope, detect }) => {
    mockFactories[id].mockImplementation(() => solution(id, 'active'));
    const { result } = renderSolutions();
    const first = result.current;

    const filter = storeFilter(id, scope);

    expect(mockFactories[id]).toHaveBeenLastCalledWith(filter, detect);
    expectOnlyRecreated(id, first, result.current);
  });

  it('recreates only the kubernetes solution when its filter changes, with the scope the filter applies on its datasource', async () => {
    mockFactories.kubernetes.mockImplementation(() => solution('kubernetes', 'active'));
    const { result } = renderSolutions();
    const first = result.current;

    const filter = storeFilter('kubernetes', { cluster: 'prod', namespaces: [], nodes: [] });

    const [scopeOn, detect] = mockFactories.kubernetes.mock.lastCall ?? [];
    expect(detect).toBe(detectKubernetes);
    await expect(scopeOn?.(datasource)).resolves.toEqual(filter);
    expectOnlyRecreated('kubernetes', first, result.current);
  });

  describe('on a homepage kept to what the owners own', () => {
    it('holds only the solution that can be kept to them, and adds the cards the Knowledge Graph fills in to the Overview', () => {
      const { result } = renderSolutions(stubTeamScope());

      expect(result.current.solutions.map(({ id }) => id)).toEqual(['kubernetes']);
      expect(result.current.overview.map(({ id }) => id)).toEqual([
        'kubernetes',
        'slo',
        'application-observability',
        'database-observability',
        'service-center',
      ]);
    });

    it.each([
      { name: 'has its datasource for owners of a namespace', namespaces: ['loki-dev'], expected: datasource },
      { name: 'has none for owners of no namespace', namespaces: [], expected: null },
    ])('the kubernetes solution $name', async ({ namespaces, expected }) => {
      const { result } = renderSolutions(stubTeamScope({ namespaces: async () => namespaces }));

      await expect(result.current.solutions[0].datasource()).resolves.toBe(expected);
    });

    it('scopes the kubernetes solution to the namespaces the owners own', async () => {
      renderSolutions(stubTeamScope({ namespaces: async () => ['loki-dev'] }));

      const [scopeOn] = mockFactories.kubernetes.mock.lastCall ?? [];
      await expect(scopeOn?.(datasource)).resolves.toEqual({ cluster: '', namespaces: ['loki-dev'], nodes: [] });
    });

    it('recreates the kubernetes solution and the Knowledge Graph cards, and no other solution, when viewed as another team', () => {
      const { result, rerender } = renderHook(({ teamScope }) => useHomepageSolutions(teamScope), {
        initialProps: { teamScope: stubTeamScope() },
      });
      const first = result.current;

      rerender({ teamScope: stubTeamScope({ team: 'loki-team' }) });

      for (const id of Object.keys(mockFactories) as SolutionId[]) {
        expect(mockFactories[id]).toHaveBeenCalledTimes(id === 'kubernetes' ? 2 : 1);
      }
      for (const [i, card] of result.current.overview.entries()) {
        expect(card).not.toBe(first.overview[i]);
      }
      expect(result.current.signals).toBe(first.signals);
    });
  });
});
