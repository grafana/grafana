import { type KgEntity } from '../kg/kgTypes';

import { type TelemetryConfig } from './telemetryTypes';

/** What a filter says about the service, which decides how the page scope is added to it. */
export type FilterRole = 'service_name' | 'env' | 'cluster' | 'namespace';

export interface TargetFilter {
  key: string;
  /** For `=~` the regular expression source, which the query builder quotes. */
  value: string;
  /** The telemetry configs only map equality. The metrics selector also needs a regular expression and a negation. */
  operator: '=' | '=~' | '!=';
  /** A label filter goes in the stream selector. A field filter is structured metadata, which only log configs map. */
  kind: 'label' | 'field';
}

type MappableEntity = Pick<KgEntity, 'name' | 'type' | 'env' | 'site' | 'namespace' | 'properties'>;

/**
 * The values a config's mapping can read. This differs from the matching data on purpose, as in the
 * Knowledge Graph: the namespace is under `namespace` here and under `asserts_namespace` there, so a
 * mapping on `asserts_namespace` finds no value. The scope keys come last and override same-named properties.
 */
function mappingData(entity: MappableEntity): Record<string, string | number | undefined> {
  return {
    ...entity.properties,
    name: entity.name,
    type: entity.type,
    asserts_entity_type: entity.type,
    asserts_env: entity.env,
    asserts_site: entity.site,
    namespace: entity.namespace,
  };
}

/** The entity properties that hold the name the service reports its telemetry under. */
const SERVICE_NAME_PROPERTIES = new Set(['name', 'otel_service']);

const ROLE_OF_PROPERTY: Record<string, FilterRole> = { asserts_env: 'env', namespace: 'namespace' };

/** A filter and its role. Only the first filter on the service name has that role, because the others are extra ways to say it. */
export interface RoledMapped {
  filter: TargetFilter;
  role?: FilterRole;
}

function mapProperties(
  mapping: Record<string, string>,
  data: Record<string, string | number | undefined>,
  kind: TargetFilter['kind']
): RoledMapped[] {
  const filters: RoledMapped[] = [];
  for (const [property, label] of Object.entries(mapping)) {
    const value = data[property];
    // A property the entity lacks is left out, so an entity missing a mapped dimension gets a smaller filter set.
    if (value === undefined || value === '') {
      continue;
    }
    const role =
      kind === 'label'
        ? SERVICE_NAME_PROPERTIES.has(property)
          ? filters.some((item) => item.role === 'service_name')
            ? undefined
            : 'service_name'
          : ROLE_OF_PROPERTY[property]
        : undefined;
    filters.push({ filter: { key: label, value: String(value), operator: '=', kind }, role });
  }
  return filters;
}

/** The label filters, then the field filters, that a telemetry config implies for an entity, with their roles. */
export function mapEntityToRoledFilters(config: TelemetryConfig, entity: MappableEntity): RoledMapped[] {
  const data = mappingData(entity);
  return [...mapProperties(config.labelMapping, data, 'label'), ...mapProperties(config.fieldMapping, data, 'field')];
}

const sameFilter = (a: TargetFilter, b: TargetFilter) =>
  a.key === b.key && a.operator === b.operator && a.value === b.value && a.kind === b.kind;

/** The filters with each distinct one once, in order, so a label chosen on the page that repeats the env is sent once. */
export function uniqueFilters(filters: readonly TargetFilter[]): TargetFilter[] {
  return filters.reduce<TargetFilter[]>(
    (kept, filter) => (kept.some((other) => sameFilter(other, filter)) ? kept : [...kept, filter]),
    []
  );
}

/** The label filters, then the field filters, that a telemetry config implies for an entity. */
export function mapEntityToFilters(config: TelemetryConfig, entity: MappableEntity): TargetFilter[] {
  return mapEntityToRoledFilters(config, entity).map(({ filter }) => filter);
}
