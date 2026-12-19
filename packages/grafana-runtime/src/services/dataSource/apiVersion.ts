import { getAPIGroup } from '../apiDiscovery/discovery';

/**
 * The version of a data source group, such as `prometheus.datasource.grafana.app`, to call, or
 * `undefined` when the group is not served or discovery cannot answer. The plugin's own frontend
 * reads `jsonData` and its backend answers the `resources`, `health` and `proxy` routes, so the
 * version the plugin promoted wins over any list in core.
 */
export async function resolveDataSourceApiVersion(group: string): Promise<string | undefined> {
  return (await getAPIGroup(group))?.preferredVersion;
}
