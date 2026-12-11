import { memoize } from 'micro-memoize';
import { useMemo } from 'react';

import { useStoredString } from 'app/core/hooks/useStored';

import { SOLUTION_IDS } from './solutions/constants';
import { detectIrmSignal } from './solutions/irmSignal';
import { knowledgeGraphSolutions } from './solutions/knowledgeGraphSolution';
import { kubernetesScope } from './solutions/kubernetesFilter';
import { kubernetesDetection, kubernetesSolution } from './solutions/kubernetesSolution';
import { logsSolution } from './solutions/logsSolution';
import { parseMetricsFilter } from './solutions/metricsFilter';
import { metricsDetection, metricsSolution } from './solutions/metricsSolution';
import { solutionFilterStorageKey } from './solutions/solutionFilter';
import { detectSignal, settleSignals, type SolutionState } from './solutions/solutionState';
import { probeSpanMetrics } from './solutions/spanMetricsSignal';
import { parseSyntheticsFilter } from './solutions/syntheticsFilter';
import { syntheticsDetection, syntheticsSolution } from './solutions/syntheticsSolution';
import { teamScoped } from './solutions/teamScoped';
import { tracesSolution } from './solutions/tracesSolution';
import { type KnowledgeGraphSolution, type OverviewSolution, type Solution } from './solutions/types';
import { type TeamScope } from './teamScope/teamScope';

export interface HomepageSolutions {
  /**
   * The solutions a recommendation can sit beside. Under team scope, only the ones kept to what the
   * owners own: the others report the whole stack.
   */
  solutions: Solution[];
  /** What the Overview places: the solutions and, under team scope, the cards the Knowledge Graph fills in. */
  overview: OverviewSolution[];
  /** Aggregate signal snapshot used by the recommendation matrix. It tells what the stack holds, whoever looks. */
  signals: () => Promise<SolutionState>;
}

const NO_GRAPH_CARDS: KnowledgeGraphSolution[] = [];

/**
 * Builds the solution sets of both homepage sections. Construction starts no queries, and stable
 * object identity keeps their async effects from restarting. The stored card filters and the
 * owners a team scope keeps the homepage to are the only reactive inputs: a change recreates just
 * the solutions that read it, so every consumer re-reads their facts.
 */
export function useHomepageSolutions(teamScope: TeamScope): HomepageSolutions {
  const [rawKubernetesFilter] = useStoredString(solutionFilterStorageKey('kubernetes'), '');
  const [rawMetricsFilter] = useStoredString(solutionFilterStorageKey('metrics'), '');
  const [rawSyntheticsFilter] = useStoredString(solutionFilterStorageKey('synthetics'), '');
  const owners = teamScope.status === 'on' ? teamScope.owners : null;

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
  // So does a change of owners, for the one solution that can be kept to what they own.
  const kubernetes = useMemo(() => {
    const solution = kubernetesSolution(kubernetesScope(rawKubernetesFilter, owners), shared.detectKubernetes);
    return owners ? teamScoped(solution, async () => (await owners.namespaces()).length > 0) : solution;
  }, [rawKubernetesFilter, owners, shared]);
  const metrics = useMemo(
    () => metricsSolution(parseMetricsFilter(rawMetricsFilter), shared.detectMetrics),
    [rawMetricsFilter, shared]
  );
  const synthetics = useMemo(
    () => syntheticsSolution(parseSyntheticsFilter(rawSyntheticsFilter), shared.detectSynthetics),
    [rawSyntheticsFilter, shared]
  );
  const graphCards = useMemo(() => (owners ? knowledgeGraphSolutions(owners) : NO_GRAPH_CARDS), [owners]);

  return useMemo(() => {
    if (owners) {
      // Under team scope the homepage holds only what traces to the owners: the solutions that
      // report the whole stack stay out of it.
      return { solutions: [kubernetes], overview: [kubernetes, ...graphCards], signals: shared.signals };
    }
    // The Record makes a missing solution a type error.
    const byId: Record<Solution['id'], Solution> = { kubernetes, metrics, synthetics, ...shared.solutions };
    const solutions = SOLUTION_IDS.map((id) => byId[id]);
    return { solutions, overview: solutions, signals: shared.signals };
  }, [owners, kubernetes, metrics, synthetics, graphCards, shared]);
}
