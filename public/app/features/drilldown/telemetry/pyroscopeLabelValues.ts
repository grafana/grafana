import { getDataSourceInstance } from '@grafana/runtime';

interface LabelValuesSource {
  getLabelValues(query: string, label: string, start: number, end: number): Promise<unknown>;
}

function hasLabelValues(datasource: unknown): datasource is LabelValuesSource {
  return (
    typeof datasource === 'object' &&
    datasource !== null &&
    'getLabelValues' in datasource &&
    typeof datasource.getLabelValues === 'function'
  );
}

/**
 * Lists the values of a label that Pyroscope holds between two times. The Pyroscope datasource is not part of this
 * repo, so the instance is checked for the method rather than typed. Anything that prevents an answer (no such
 * datasource, a datasource without the method, a failed request) gives `undefined`. An empty list means Pyroscope
 * answered and holds no values.
 */
export async function fetchPyroscopeLabelValues(
  datasourceUid: string,
  label: string,
  startMs: number,
  endMs: number
): Promise<string[] | undefined> {
  try {
    const datasource: unknown = await getDataSourceInstance(datasourceUid);
    if (!hasLabelValues(datasource)) {
      return undefined;
    }
    const values = await datasource.getLabelValues('{}', label, startMs, endMs);
    return Array.isArray(values) ? values.filter((value): value is string => typeof value === 'string') : undefined;
  } catch {
    return undefined;
  }
}

/**
 * Lists the `service_name` values Pyroscope holds between two times, the values `withProfileServiceName` chooses
 * from. When Pyroscope does not answer the caller falls back to the entity name, as the Knowledge Graph does.
 */
export function fetchProfileServiceNames(
  datasourceUid: string,
  startMs: number,
  endMs: number
): Promise<string[] | undefined> {
  return fetchPyroscopeLabelValues(datasourceUid, 'service_name', startMs, endMs);
}
