import { type KgEntity } from '../kg/kgTypes';

import { type ConfigMatcher, type TelemetryConfig } from './telemetryTypes';

export type MatchData = Record<string, string | number>;

type MatchableEntity = Pick<KgEntity, 'name' | 'type' | 'env' | 'site' | 'namespace' | 'properties'>;

/**
 * The values a matcher can name: the entity's own properties plus the derived keys the Knowledge Graph
 * adds. The derived keys come last, so a property of the same name does not override them. A missing
 * scope value is an empty string, which `IS NULL` treats as null.
 */
export function buildMatchData(entity: MatchableEntity): MatchData {
  return {
    ...entity.properties,
    name: entity.name,
    type: entity.type,
    asserts_entity_type: entity.type,
    asserts_env: entity.env ?? '',
    asserts_site: entity.site ?? '',
    asserts_namespace: entity.namespace ?? '',
  };
}

function isNull(value: string | number | undefined): boolean {
  return value == null || value === '';
}

/** True when the property is a number and compares to the first matcher value. A matcher with no value never matches. */
function compareNumber(
  value: string | number | undefined,
  values: string[] | undefined,
  compare: (property: number, limit: number) => boolean
): boolean {
  if (!values || values.length === 0 || isNull(value)) {
    return false;
  }
  const property = Number(value);
  return !isNaN(property) && compare(property, Number(values[0]));
}

/**
 * One matcher against the entity's data, following the Knowledge Graph's own matching.
 * - `=`, `STARTS WITH` and `CONTAINS` need at least one value and pass when any value matches.
 * - `<>` passes when every value differs, and passes with no values.
 * - `>`, `>=`, `<` and `<=` compare against the first value only and fail on a missing or non-numeric property.
 * - An operator this code does not know fails.
 * Properties compare as text, so the number 3 equals the value "3".
 */
export function matchesMatcher(data: MatchData, { property, op, values }: ConfigMatcher): boolean {
  const value = data[property];
  const hasValues = values !== undefined && values.length > 0;

  switch (op) {
    case '=':
      return hasValues && values.some((v) => value?.toString() === v);
    case '<>':
      return !hasValues || values.every((v) => value?.toString() !== v);
    case 'CONTAINS':
      return hasValues && values.some((v) => value?.toString().includes(v) === true);
    case 'STARTS WITH':
      return hasValues && values.some((v) => value?.toString().startsWith(v) === true);
    case 'IS NOT NULL':
      return !isNull(value);
    case 'IS NULL':
      return isNull(value);
    case '>':
      return compareNumber(value, values, (a, b) => a > b);
    case '>=':
      return compareNumber(value, values, (a, b) => a >= b);
    case '<':
      return compareNumber(value, values, (a, b) => a < b);
    case '<=':
      return compareNumber(value, values, (a, b) => a <= b);
    default:
      return false;
  }
}

/**
 * Picks the config the Knowledge Graph would use for an entity: among the configs whose matchers all
 * pass, the one with the lowest priority number, the first listed on a tie. A config with no matchers
 * always passes. The Knowledge Graph also filters by `defaultConfig` when nothing matches, but a default
 * config that passes is already among the matches, so that step never changes the result and is left out.
 */
export function selectTelemetryConfig(
  configs: readonly TelemetryConfig[],
  entity: MatchableEntity
): TelemetryConfig | undefined {
  const data = buildMatchData(entity);
  let best: TelemetryConfig | undefined;
  for (const config of configs) {
    if (config.match.every((matcher) => matchesMatcher(data, matcher)) && (!best || config.priority < best.priority)) {
      best = config;
    }
  }
  return best;
}
