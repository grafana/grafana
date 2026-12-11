import { type KgEntity } from '../kg/kgTypes';
import { NO_SCOPE, type ScopeChoice } from '../scope/scope';
import { type FilterRole, type TargetFilter } from '../telemetry/mapEntityToFilters';
import { withScope } from '../telemetry/resolveSignalTargets';
import { planSteps, type RoledFilter, type StepMeta } from '../telemetry/stepPlan';

import { type PrometheusSetting } from './metricsClient';

/** The uid the Knowledge Graph falls back to when the stack names no Prometheus datasource. */
export const DEFAULT_METRICS_DATASOURCE_UID = 'grafanacloud-prom';

export type MetricsTarget =
  | {
      status: 'resolved';
      datasourceUid: string;
      filters: TargetFilter[];
      /** Selectors to try, in order, when `filters` find nothing. Left out when there are none. */
      alternatives?: TargetFilter[][];
      /** What each of `filters` and then the alternatives changes from the full label set, in the same order. */
      steps?: StepMeta[];
      /** The steps metrics would add with more labels, which the Query steps drawer lists. */
    }
  // No Prometheus datasource is set up for this service.
  | { status: 'not-configured' }
  // The setting did not load and the default datasource does not exist, so it is unknown whether metrics are set up.
  | { status: 'unknown'; message: string };

/** Datasource settings keyed by datasource name, the shape of `config.datasources`. */
type DatasourcesByName = Record<string, { uid: string }>;

type MetricsEntity = Pick<KgEntity, 'type' | 'env' | 'site' | 'namespace' | 'properties'>;

const text = (value: string | number | undefined): string | undefined => {
  const trimmed = value === undefined ? '' : String(value).trim();
  return trimmed === '' ? undefined : trimmed;
};

const regexEscape = (value: string) => value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

const label = (key: string, operator: TargetFilter['operator'], value: string, role?: FilterRole): RoledFilter => ({
  filter: { key, value, operator, kind: 'label' },
  role,
});

/**
 * The matchers the Knowledge Graph plugin puts on a service's metrics: its `job`, then its `service` label, which
 * either holds the entity's own `service` property or is empty, then the scope it was found in, and without the
 * request types that are not the service's own traffic. Without a job nothing selects the service, so there are
 * none. An `asserts_site` or `namespace` the entity does not have is left out, which also matches series that
 * carry one.
 */
function metricFilters(entity: MetricsEntity): RoledFilter[] | undefined {
  const job = text(entity.properties.job);
  if (job === undefined) {
    return undefined;
  }
  const service = text(entity.properties.service);
  const scope: Array<[string, string | undefined, FilterRole | undefined]> = [
    ['asserts_env', entity.env, 'env'],
    ['asserts_site', entity.site, undefined],
    ['namespace', entity.namespace, 'namespace'],
  ];

  return [
    label('job', '=', job),
    service === undefined
      ? label('service', '=', '', 'service_name')
      : label('service', '=~', `|${regexEscape(service)}`, 'service_name'),
    ...scope.flatMap(([key, value, role]) => (text(value) === undefined ? [] : [label(key, '=', value ?? '', role)])),
    label('asserts_request_type', '!=', 'client_connections'),
    label('asserts_request_type', '!=', 'logger'),
  ];
}

/**
 * Resolves where a service's metrics live. Unlike logs, traces and profiles this does not come from a
 * telemetry mapping: the Knowledge Graph's Metrics tab uses the stack's Prometheus setting, then the default
 * uid, and scopes the query by the entity's own labels. Only Services with a job are handled, the entity type this page
 * lists. A setting that did not load falls back to the default datasource, as the Knowledge Graph does, and a
 * named datasource that is not in `datasources` falls back the same way. A fallback that does not exist
 * leaves no datasource to query.
 */
export function resolveMetricsTarget(
  setting: PrometheusSetting,
  datasources: DatasourcesByName,
  entity: MetricsEntity,
  chosen: ScopeChoice = NO_SCOPE
): MetricsTarget {
  const mapped = entity.type === 'Service' ? metricFilters(entity) : undefined;
  if (mapped === undefined) {
    return { status: 'not-configured' };
  }

  const named = setting.status === 'ok' && setting.name ? datasources[setting.name]?.uid : undefined;
  const fallbackExists = Object.values(datasources).some(
    (datasource) => datasource.uid === DEFAULT_METRICS_DATASOURCE_UID
  );
  const datasourceUid = named ?? (fallbackExists ? DEFAULT_METRICS_DATASOURCE_UID : undefined);

  if (datasourceUid) {
    const roled = withScope(mapped, 'metric', chosen);
    const [first, ...rest] = planSteps('metric', roled);
    const alternatives = rest.map((step) => step.filters);
    return {
      status: 'resolved',
      datasourceUid,
      filters: first.filters,
      ...(alternatives.length > 0 && { alternatives }),
      steps: [first, ...rest].map((step) => step.meta),
    };
  }
  return setting.status === 'error' ? { status: 'unknown', message: setting.message } : { status: 'not-configured' };
}
