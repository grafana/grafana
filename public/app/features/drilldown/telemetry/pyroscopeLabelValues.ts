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
 * Lists the `service_name` values Pyroscope holds between two times, the values `withProfileServiceName`
 * chooses from. The Pyroscope datasource is not part of this repo, so the instance is checked for the method
 * rather than typed. Anything that prevents an answer (no such datasource, a datasource without the method, a
 * failed request) gives `undefined`, and the caller then falls back to the entity name, as the Knowledge
 * Graph does. An empty list means Pyroscope answered and holds no services.
 */
export async function fetchProfileServiceNames(
  datasourceUid: string,
  startMs: number,
  endMs: number
): Promise<string[] | undefined> {
  try {
    const datasource: unknown = await getDataSourceInstance(datasourceUid);
    if (!hasLabelValues(datasource)) {
      return undefined;
    }
    const values = await datasource.getLabelValues('{}', 'service_name', startMs, endMs);
    return Array.isArray(values) ? values.filter((value): value is string => typeof value === 'string') : undefined;
  } catch {
    return undefined;
  }
}
