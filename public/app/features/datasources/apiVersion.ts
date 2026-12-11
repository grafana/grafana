import { getAPIGroup } from '@grafana/runtime';
import { getDatasourcePluginMeta } from '@grafana/runtime/internal';

interface DataSourceAPI {
  group: string;
  preferredVersion?: string;
}

// The plugin's frontend owns `jsonData`, so its group's preferred version wins over a list in core. Local
// until it can be shared with the MT data source fill in @grafana/runtime, which resolves it the same way.
export async function resolveDataSourceAPI(type: string): Promise<DataSourceAPI> {
  // The server registers each group under the canonical plugin ID, so an alias names a group nobody serves.
  const meta = await getDatasourcePluginMeta(type).catch(() => null);
  const group = `${meta?.id ?? type}.datasource.grafana.app`;
  return { group, preferredVersion: (await getAPIGroup(group))?.preferredVersion };
}
