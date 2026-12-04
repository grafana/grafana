import { memoize } from 'micro-memoize';
import { useMemo } from 'react';

import { useStoredString } from 'app/core/hooks/useStored';

import { SOLUTION_IDS } from './solutions/constants';
import { detectIrmSignal } from './solutions/irmSignal';
import { kubernetesOutsideOwnScope, kubernetesScope } from './solutions/kubernetesFilter';
import { kubernetesDetection, kubernetesSolution } from './solutions/kubernetesSolution';
import { logsSolution } from './solutions/logsSolution';
import { parseMetricsFilter } from './solutions/metricsFilter';
import { metricsDetection, metricsSolution } from './solutions/metricsSolution';
import { solutionFilterStorageKey } from './solutions/solutionFilter';
import { detectSignal, settleSignals, type SolutionState } from './solutions/solutionState';
import { probeSpanMetrics } from './solutions/spanMetricsSignal';
import { parseSyntheticsFilter } from './solutions/syntheticsFilter';
import { syntheticsDetection, syntheticsSolution } from './solutions/syntheticsSolution';
import { tracesSolution } from './solutions/tracesSolution';
import { type Solution } from './solutions/types';
import { useViewedTeam } from './useViewedTeam';

export interface HomepageSolutions {
  solutions: Solution[];
  /** Aggregate signal snapshot used by the recommendation matrix. */
  signals: () => Promise<SolutionState>;
}

/**
 * Builds one solution set for both homepage sections. Construction starts no queries, and stable
 * object identity keeps their async effects from restarting. The stored card filters and the team
 * the homepage is viewed as are the only reactive inputs: a change recreates just the solutions
 * that read it, so every consumer re-reads their facts.
 */
export function useHomepageSolutions(): HomepageSolutions {
  const [rawKubernetesFilter] = useStoredString(solutionFilterStorageKey('kubernetes'), '');
  const [rawMetricsFilter] = useStoredString(solutionFilterStorageKey('metrics'), '');
  const [rawSyntheticsFilter] = useStoredString(solutionFilterStorageKey('synthetics'), '');
  const viewedTeam = useViewedTeam();

  // Built once: the filter-independent solutions, the span-metrics probe, the detections every
  // recreated filtered solution shares, and the signal snapshot read from them.
  const shared = useMemo(() => {
    const detectKubernetes = kubernetesDetection();
    const detectMetrics = metricsDetection();
    const detectSynthetics = syntheticsDetection();
    const solutions = {
      traces: tracesSolution(),
      logs: logsSolution(),
    };

    // App Observability and IRM are not homepage solutions; only the recommendation matrix reads these signals.
    const spanMetricsSignal = memoize(() => detectSignal(probeSpanMetrics));
    const irmSignal = memoize(detectIrmSignal);

    // Core signals come from their solutions; the filtered ones from the detection their solutions
    // share, so a filter change never re-probes and never restarts recommendation selection.
    const signals = (): Promise<SolutionState> =>
      settleSignals({
        metrics: detectMetrics().then(({ status }) => status),
        logs: solutions.logs.signal(),
        traces: solutions.traces.signal(),
        kubernetes: detectKubernetes().then(({ status }) => status),
        spanMetrics: spanMetricsSignal().then(({ status }) => status),
        synthetics: detectSynthetics().then(({ status }) => status),
        irm: irmSignal(),
      });

    return { detectKubernetes, detectMetrics, detectSynthetics, solutions, signals };
  }, []);

  // Saving or clearing a filter recreates only its solution, so every consumer re-reads its facts.
  // So does viewing the homepage as another team, for the one solution scoped to what a team owns.
  const kubernetes = useMemo(
    () =>
      kubernetesSolution(
        kubernetesScope(rawKubernetesFilter, viewedTeam),
        shared.detectKubernetes,
        kubernetesOutsideOwnScope(rawKubernetesFilter, viewedTeam)
      ),
    [rawKubernetesFilter, viewedTeam, shared]
  );
  const metrics = useMemo(
    () => metricsSolution(parseMetricsFilter(rawMetricsFilter), shared.detectMetrics),
    [rawMetricsFilter, shared]
  );
  const synthetics = useMemo(
    () => syntheticsSolution(parseSyntheticsFilter(rawSyntheticsFilter), shared.detectSynthetics),
    [rawSyntheticsFilter, shared]
  );

  return useMemo(() => {
    // The Record makes a missing solution a type error.
    const byId: Record<Solution['id'], Solution> = { kubernetes, metrics, synthetics, ...shared.solutions };
    return { solutions: SOLUTION_IDS.map((id) => byId[id]), signals: shared.signals };
  }, [kubernetes, metrics, synthetics, shared]);
}
