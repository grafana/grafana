import { getFeatureFlagClient } from '@grafana/runtime/internal';

/**
 * Whether a panel clears the values of a frame it has already rendered.
 *
 * Streamed query packets keep earlier frames in the query runner until the query completes, and
 * clearing a rendered frame also clears the runner's retained values. Panels therefore stop
 * clearing as soon as streaming is enabled for any datasource type.
 */
export function shouldClearPreviousFieldValues(): boolean {
  // @ts-expect-error featuremgmt/registry.go does not support object feature flags yet
  const chunkedTypes: unknown = getFeatureFlagClient().getObjectValue('datasources.querier.fe-chunked-types', {
    types: [],
  });

  const types =
    typeof chunkedTypes === 'object' && chunkedTypes !== null && 'types' in chunkedTypes ? chunkedTypes.types : [];
  return !Array.isArray(types) || types.length === 0;
}
