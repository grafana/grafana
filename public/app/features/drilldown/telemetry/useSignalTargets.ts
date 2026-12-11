import { useMemo, useState } from 'react';
import { useAsync } from 'react-use';

import { getDataSourceInstanceSettings } from '@grafana/runtime';

import { type DataSourceChoices, withChosenDataSources } from '../datasources/dataSources';
import { type KgEntity } from '../kg/kgTypes';
import { fetchRunsOnWorkload, type KgWorkload } from '../kg/kgWorkload';
import { fetchPrometheusSetting, type PrometheusSetting } from '../metrics/metricsClient';
import {
  DEFAULT_METRICS_DATASOURCE_UID,
  type MetricsTarget,
  resolveMetricsTarget,
} from '../metrics/resolveMetricsTarget';
import { NO_SCOPE, type ScopeChoice } from '../scope/scope';

import { fetchProfileServiceNames } from './pyroscopeLabelValues';
import { withProfileServiceName } from './resolveProfileServiceName';
import {
  extraStep,
  resolveSignalTargets,
  type SignalTarget,
  type SignalTargets,
  withKept,
} from './resolveSignalTargets';
import { workloadLogFilters } from './serviceIdentity';
import { distinctSteps, type PlannedStep } from './stepPlan';
import { fetchTelemetryConfigs } from './telemetryClient';
import { type AllSignalConfigs } from './telemetryTypes';

export type ServiceTargets = SignalTargets & { metric: MetricsTarget };

export type SignalTargetsState =
  | { status: 'loading' }
  // Targets by entity id. Profile targets gain their Pyroscope service name once Pyroscope answers.
  | { status: 'ready'; targets: ReadonlyMap<number, ServiceTargets> };

const NO_CHOICES: DataSourceChoices = {};
const WINDOW_MS = 60 * 60 * 1000;
const MINUTE_MS = 60 * 1000;

interface Loaded {
  configs: AllSignalConfigs;
  setting: PrometheusSetting;
  /** The Prometheus datasources that exist among the named one and the default, by name or uid. */
  datasources: Record<string, { uid: string }>;
}

async function findDatasourceUid(ref: string): Promise<string | undefined> {
  try {
    return (await getDataSourceInstanceSettings(ref))?.uid;
  } catch {
    return undefined;
  }
}

async function metricsDatasources(setting: PrometheusSetting): Promise<Record<string, { uid: string }>> {
  const refs = [...(setting.status === 'ok' && setting.name ? [setting.name] : []), DEFAULT_METRICS_DATASOURCE_UID];
  const uids = await Promise.all(refs.map(findDatasourceUid));
  return Object.fromEntries(refs.flatMap((ref, index) => (uids[index] ? [[ref, { uid: uids[index] }]] : [])));
}

function failedConfigs(message: string): AllSignalConfigs {
  const failed = { status: 'error' as const, message };
  return { log: failed, trace: failed, profile: failed, metric: failed };
}

// The workload's stream goes after the selectors the target already has, as the last thing logs try.
function withWorkloadLogs(target: SignalTarget, workload: KgWorkload | undefined): SignalTarget {
  if (target.status !== 'resolved' || workload === undefined) {
    return target;
  }
  const own: PlannedStep[] = [target.filters, ...(target.alternatives ?? [])].map((filters, index) => ({
    filters,
    meta: target.steps?.[index] ?? { kind: 'full', dropped: [] },
  }));
  const [first, ...rest] = distinctSteps([
    ...own,
    ...workloadLogFilters(workload).map((filters) =>
      extraStep('workload', target.filters, withKept(filters, target.keep ?? []))
    ),
  ]);
  const alternatives = rest.map((step) => step.filters);
  return alternatives.length > 0
    ? { ...target, alternatives, steps: [first, ...rest].map((step) => step.meta) }
    : target;
}

/**
 * Resolves, for each entity, where its logs, traces, profiles and metrics live. The telemetry configs and the
 * Prometheus setting load once per Knowledge Graph datasource. Pyroscope is asked for its service names once
 * per profiles datasource, over the hour before the page opened rounded to the minute, so a render never moves
 * the window. `entities` can be a new array on every render: only its content is read.
 */
export function useSignalTargets(
  kgDatasourceUid: string,
  entities: readonly KgEntity[],
  choices: DataSourceChoices = NO_CHOICES,
  scope: ScopeChoice = NO_SCOPE
): SignalTargetsState {
  const [range] = useState(() => {
    const end = Math.floor(Date.now() / MINUTE_MS) * MINUTE_MS;
    return { startMs: end - WINDOW_MS, endMs: end };
  });

  const loaded = useAsync(async (): Promise<Loaded> => {
    try {
      const [configs, setting] = await Promise.all([
        fetchTelemetryConfigs(kgDatasourceUid),
        fetchPrometheusSetting(kgDatasourceUid),
      ]);
      return { configs, setting, datasources: await metricsDatasources(setting) };
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      const setting: PrometheusSetting = { status: 'error', message };
      return { configs: failedConfigs(message), setting, datasources: await metricsDatasources(setting) };
    }
  }, [kgDatasourceUid]);

  // The choices as a string, so a new object with the same data sources does not resolve every target again.
  const choicesKey = JSON.stringify(choices);
  const scopeKey = JSON.stringify(scope);

  const withoutNames = useMemo(() => {
    if (!loaded.value) {
      return undefined;
    }
    const { configs, setting, datasources } = loaded.value;
    // A data source the user chose replaces the one the config named, before anything is asked of it, so the
    // Pyroscope names below come from the data source the profiles will be read from.
    const chosen: DataSourceChoices = JSON.parse(choicesKey);
    const chosenScope: ScopeChoice = JSON.parse(scopeKey);
    return entities.map((entity): [KgEntity, ServiceTargets] => [
      entity,
      withChosenDataSources(
        {
          ...resolveSignalTargets(configs, entity, chosenScope),
          metric: resolveMetricsTarget(setting, datasources, entity, chosenScope),
        },
        chosen
      ),
    ]);
  }, [loaded.value, entities, choicesKey, scopeKey]);

  // A string key keeps the Pyroscope lookups from rerunning when only the array identity changes.
  const profileUidKey = useMemo(() => {
    const uids = new Set<string>();
    for (const [entity, targets] of withoutNames ?? []) {
      if (entity.type === 'Service' && targets.profile.status === 'resolved') {
        uids.add(targets.profile.datasourceUid);
      }
    }
    return [...uids].sort().join('\n');
  }, [withoutNames]);

  const names = useAsync(async (): Promise<Record<string, string[] | undefined>> => {
    const uids = profileUidKey === '' ? [] : profileUidKey.split('\n');
    const lists = await Promise.all(uids.map((uid) => fetchProfileServiceNames(uid, range.startMs, range.endMs)));
    return Object.fromEntries(uids.map((uid, index) => [uid, lists[index]]));
  }, [profileUidKey, range]);

  // An instrumented service has none of the Kubernetes labels its logs and profiles carry, so the workload it runs on
  // is asked for. A Kubernetes entity is that workload already. A string key keeps the lookups from rerunning when
  // only the array identity changes.
  const instrumentedKey = useMemo(
    () =>
      JSON.stringify(
        entities
          .filter((entity) => entity.type === 'Service' && entity.properties.otel_service !== undefined)
          .map((entity) => [entity.id, entity.env])
      ),
    [entities]
  );

  const workloads = useAsync(async (): Promise<ReadonlyMap<number, KgWorkload>> => {
    const wanted: Array<[number, string | undefined]> = JSON.parse(instrumentedKey);
    const found = await Promise.all(
      wanted.map(([id, env]) =>
        fetchRunsOnWorkload({
          datasourceUid: kgDatasourceUid,
          entity: { id, env },
          startMs: range.startMs,
          endMs: range.endMs,
        })
      )
    );
    return new Map(wanted.flatMap(([id], index) => (found[index] ? [[id, found[index]] as const] : [])));
  }, [kgDatasourceUid, instrumentedKey, range]);

  return useMemo((): SignalTargetsState => {
    if (!withoutNames) {
      return { status: 'loading' };
    }
    const targets = new Map<number, ServiceTargets>();
    for (const [entity, resolved] of withoutNames) {
      const workload = workloads.value?.get(entity.id);
      const profile = withProfileServiceName(
        resolved.profile,
        entity,
        resolved.profile.status === 'resolved' ? names.value?.[resolved.profile.datasourceUid] : undefined,
        workload
      );
      targets.set(entity.id, { ...resolved, log: withWorkloadLogs(resolved.log, workload), profile });
    }
    return { status: 'ready', targets };
  }, [withoutNames, names.value, workloads.value]);
}
