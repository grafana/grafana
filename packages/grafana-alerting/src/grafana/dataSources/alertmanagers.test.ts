import { renderHook, waitFor } from '@testing-library/react';

import { config } from '@grafana/runtime';

import {
  GRAFANA_BUILT_IN_ALERTMANAGER,
  getAlertmanagerDataSources,
  isGrafanaBuiltInAlertmanager,
  isVanillaPrometheusAlertmanager,
  isVanillaPrometheusAlertmanagerInSettings,
} from './alertmanagers';
import { useAlertmanagerDataSources } from './hooks';
import { DataSourceInstanceSettingsFactory, setupDataSources } from './testSetup/DataSources';
import { type AlertManagerDataSourceJsonData, AlertManagerImplementation } from './types';

function alertmanager(uid: string, jsonData: AlertManagerDataSourceJsonData = {}) {
  return DataSourceInstanceSettingsFactory.build({
    uid,
    name: uid,
    type: 'alertmanager',
    url: `/api/datasources/proxy/uid/${uid}`,
    jsonData,
  });
}

describe('getAlertmanagerDataSources', () => {
  beforeEach(() => {
    setupDataSources(
      alertmanager('mimir', { implementation: AlertManagerImplementation.mimir, handleGrafanaManagedAlerts: true }),
      alertmanager('vanilla', { implementation: AlertManagerImplementation.prometheus }),
      alertmanager('unset'),
      DataSourceInstanceSettingsFactory.build({ uid: 'prom', name: 'prom', type: 'prometheus' }),
      DataSourceInstanceSettingsFactory.build({
        uid: 'grafana',
        name: '-- Grafana --',
        type: 'grafana',
        meta: { ...DataSourceInstanceSettingsFactory.build().meta, id: 'grafana', builtIn: true },
      })
    );
  });

  it('returns the same data sources as useAlertmanagerDataSources', async () => {
    const { result } = renderHook(() => useAlertmanagerDataSources());
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(await getAlertmanagerDataSources()).toEqual(result.current.items);
  });

  it('returns only Alertmanager data sources, with their settings', async () => {
    const dataSources = await getAlertmanagerDataSources();

    expect(dataSources).toHaveLength(3);
    expect(dataSources).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          uid: 'mimir',
          type: 'alertmanager',
          implementation: AlertManagerImplementation.mimir,
          hasConfigurationAPI: true,
          handleGrafanaManagedAlerts: true,
          url: '/api/datasources/proxy/uid/mimir',
        }),
        expect.objectContaining({
          uid: 'vanilla',
          implementation: AlertManagerImplementation.prometheus,
          hasConfigurationAPI: false,
          handleGrafanaManagedAlerts: false,
        }),
        expect.objectContaining({ uid: 'unset', implementation: undefined, hasConfigurationAPI: true }),
      ])
    );
  });

  it('drops a listed data source without settings', async () => {
    // eslint-disable-next-line @grafana/no-config-datasources
    delete config.datasources.unset;

    const dataSources = await getAlertmanagerDataSources();

    expect(dataSources.map((ds) => ds.uid).sort()).toEqual(['mimir', 'vanilla']);
  });
});

describe('isVanillaPrometheusAlertmanager', () => {
  it.each([
    [AlertManagerImplementation.prometheus, true],
    [AlertManagerImplementation.mimir, false],
    [AlertManagerImplementation.cortex, false],
    [undefined, false],
  ])('for implementation %s, returns %s', (implementation, expected) => {
    expect(isVanillaPrometheusAlertmanager({ implementation })).toBe(expected);
  });
});

describe('isVanillaPrometheusAlertmanagerInSettings', () => {
  // Only an Alertmanager data source counts, even with the same setting.
  const promJsonData: AlertManagerDataSourceJsonData = { implementation: AlertManagerImplementation.prometheus };

  beforeEach(() => {
    setupDataSources(
      alertmanager('vanilla', { implementation: AlertManagerImplementation.prometheus }),
      alertmanager('mimir', { implementation: AlertManagerImplementation.mimir }),
      DataSourceInstanceSettingsFactory.build({ uid: 'prom', name: 'prom', type: 'prometheus', jsonData: promJsonData })
    );
  });

  it.each([
    ['vanilla', true],
    ['mimir', false],
    ['prom', false],
    ['unknown', false],
  ])('for the data source %s, returns %s', (name, expected) => {
    expect(isVanillaPrometheusAlertmanagerInSettings(name)).toBe(expected);
  });
});

describe('isGrafanaBuiltInAlertmanager', () => {
  it('is true for the built-in Alertmanager', () => {
    expect(isGrafanaBuiltInAlertmanager(GRAFANA_BUILT_IN_ALERTMANAGER)).toBe(true);
  });

  it('is false for an Alertmanager data source with the uid and name grafana', async () => {
    setupDataSources(alertmanager('grafana'));

    const [dataSource] = await getAlertmanagerDataSources();

    expect(dataSource.uid).toBe('grafana');
    expect(isGrafanaBuiltInAlertmanager(dataSource)).toBe(false);
  });
});
