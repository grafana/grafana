import { type DataSourceInstanceListItem } from '@grafana/data';
import { type GetDataSourceInstanceListFilters, getDataSourceInstanceList } from '@grafana/runtime/unstable';

import { getAlertingDataSourceSettings, getAlertingDataSourceSettingsByName } from './bootDataSettings';
import { isAlertManagerWithConfigAPI } from './predicates';
import { type AlertManagerDataSourceJsonData, AlertManagerImplementation } from './types';

const ALERTMANAGER_TYPE = 'alertmanager';

export interface AlertmanagerDataSourceInstance extends DataSourceInstanceListItem {
  type: typeof ALERTMANAGER_TYPE;
  /** The raw `implementation` setting. `undefined` when the data source does not set it. */
  implementation?: AlertManagerImplementation;
  hasConfigurationAPI: boolean;
  /** The raw data source flag. Whether Grafana sends alerts to it also depends on the org Alertmanager choice. */
  handleGrafanaManagedAlerts: boolean;
  /** The URL that the frontend sends requests to. For proxy access, this is the Grafana data source proxy. */
  url?: string;
}

// `all` keeps the instances whose plugin declares no query capabilities, as config.datasources does.
export const ALERTMANAGER_LIST_FILTERS: GetDataSourceInstanceListFilters = Object.freeze({
  type: [ALERTMANAGER_TYPE],
  all: true,
});

/**
 * Converts the items of an {@link ALERTMANAGER_LIST_FILTERS} list. Keeps the list order. Drops an item without
 * known settings, because the flag defaults are permissive.
 */
export function toAlertmanagerDataSources(items: DataSourceInstanceListItem[]): AlertmanagerDataSourceInstance[] {
  return items.flatMap(({ uid, type, name, meta }) => {
    // A type filter does not stop the list from appending the built-in `-- Grafana --` data source.
    if (type !== ALERTMANAGER_TYPE) {
      return [];
    }

    const settings = getAlertingDataSourceSettings({ uid, type, name, meta });
    if (!settings) {
      return [];
    }

    const jsonData: AlertManagerDataSourceJsonData = settings.jsonData;

    return [
      {
        uid,
        type,
        name,
        meta,
        implementation: jsonData.implementation,
        hasConfigurationAPI: isAlertManagerWithConfigAPI(jsonData),
        handleGrafanaManagedAlerts: jsonData.handleGrafanaManagedAlerts === true,
        url: settings.url,
      },
    ];
  });
}

/**
 * Every Alertmanager data source. The async version of `useAlertmanagerDataSources`, for code that runs outside
 * React or inside async callbacks.
 */
export async function getAlertmanagerDataSources(): Promise<AlertmanagerDataSourceInstance[]> {
  return toAlertmanagerDataSources(await getDataSourceInstanceList(ALERTMANAGER_LIST_FILTERS));
}

/**
 * A plain Prometheus Alertmanager has no configuration API. Exact match only: an unknown value is not Prometheus.
 */
export function isVanillaPrometheusAlertmanager(am: Pick<AlertmanagerDataSourceInstance, 'implementation'>): boolean {
  return am.implementation === AlertManagerImplementation.prometheus;
}

/**
 * Checks the settings of the Alertmanager with this name, without the data source list. Use it only when the
 * list fails, for requests that must pick the right endpoint. `false` for an unknown name.
 */
export function isVanillaPrometheusAlertmanagerInSettings(name: string): boolean {
  const settings = getAlertingDataSourceSettingsByName(name);
  if (settings?.type !== ALERTMANAGER_TYPE) {
    return false;
  }
  const jsonData: AlertManagerDataSourceJsonData = settings.jsonData;
  return isVanillaPrometheusAlertmanager(jsonData);
}
