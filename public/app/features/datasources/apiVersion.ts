import { getAPIGroup } from '@grafana/runtime';
import { getDatasourcePluginMeta } from '@grafana/runtime/internal';

// The plugin's frontend owns `jsonData`, so its group's preferred version wins over a list in core. Local
// until it can be shared with the MT data source fill in @grafana/runtime, which resolves it the same way.
export async function resolveDataSourceAPIVersion(type: string): Promise<string | undefined> {
  // The server registers each group under the canonical plugin ID, so an alias names a group nobody serves.
  const meta = await getDatasourcePluginMeta(type).catch(() => null);
  return (await getAPIGroup(`${meta?.id ?? type}.datasource.grafana.app`))?.preferredVersion;
}
