import { type DataSourceInstanceListItem, PluginType } from '@grafana/data';
import { type GetDataSourceInstanceListFilters, getDataSourceInstanceList } from '@grafana/runtime/unstable';

import { getAlertingDataSourceSettings, getAlertingDataSourceSettingsByName } from './bootDataSettings';
import { isAlertManagerWithConfigAPI } from './predicates';
import { type AlertManagerDataSourceJsonData, AlertManagerImplementation } from './types';

const ALERTMANAGER_TYPE = 'alertmanager';
// Not 'grafana': the built-in `-- Grafana --` data source uses that type, and 'grafana' is also a legal data source uid.
const BUILT_IN_ALERTMANAGER_TYPE = 'grafana-alertmanager';
const BUILT_IN_ALERTMANAGER_NAME = 'grafana';
const GRAFANA_ICON_URL = 'public/build/img/grafana_icon.svg';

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

/**
 * The Alertmanager that runs inside Grafana. It is not a data source. Its uid and name are both `grafana`, which is
 * also the value in the Alertmanager API paths.
 */
export interface BuiltInAlertmanager extends DataSourceInstanceListItem {
  uid: typeof BUILT_IN_ALERTMANAGER_NAME;
  name: typeof BUILT_IN_ALERTMANAGER_NAME;
  type: typeof BUILT_IN_ALERTMANAGER_TYPE;
  hasConfigurationAPI: true;
}

export type Alertmanager = BuiltInAlertmanager | AlertmanagerDataSourceInstance;

export const GRAFANA_BUILT_IN_ALERTMANAGER: BuiltInAlertmanager = Object.freeze({
  uid: BUILT_IN_ALERTMANAGER_NAME,
  name: BUILT_IN_ALERTMANAGER_NAME,
  type: BUILT_IN_ALERTMANAGER_TYPE,
  hasConfigurationAPI: true,
  meta: {
    id: BUILT_IN_ALERTMANAGER_TYPE,
    name: 'Grafana Alertmanager',
    type: PluginType.datasource,
    module: '',
    baseUrl: '',
    builtIn: true,
    info: {
      author: { name: 'Grafana Labs' },
      description: 'The Alertmanager that runs inside Grafana',
      links: [],
      logos: { small: GRAFANA_ICON_URL, large: GRAFANA_ICON_URL },
      screenshots: [],
      updated: '',
      version: '',
    },
  },
});

/** Checks the sentinel type, not the uid, because a data source can also have the uid `grafana`. */
export function isGrafanaBuiltInAlertmanager(am: Alertmanager): am is BuiltInAlertmanager {
  return am.type === BUILT_IN_ALERTMANAGER_TYPE;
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
