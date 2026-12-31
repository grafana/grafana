import { type DataSourceInstanceListItem, type DataSourcePluginMeta } from '@grafana/data';

import { joinConnectionsWithMetas, toInstanceSettings, toListSnapshot } from './mappers';
import { type DataSourceConnection, type DataSourceResource } from './types';

function meta(overrides: Partial<DataSourcePluginMeta>): DataSourcePluginMeta {
  return {
    id: 'prometheus',
    name: 'Prometheus',
    type: 'datasource',
    metrics: true,
    ...overrides,
  } as DataSourcePluginMeta;
}

function connection(overrides: Partial<DataSourceConnection>): DataSourceConnection {
  return {
    title: 'Prom',
    name: 'uid-prom',
    group: 'prometheus.datasource.grafana.app',
    plugin: 'prometheus',
    ...overrides,
  };
}

function resource(spec: Partial<DataSourceResource['spec']>, labels?: Record<string, string>): DataSourceResource {
  return { metadata: { name: 'uid-prom', labels }, spec: { title: 'Prom', ...spec } };
}

const prometheus = meta({ id: 'prometheus', name: 'Prometheus' });
const postgres = meta({ id: 'grafana-postgresql-datasource', name: 'PostgreSQL', aliasIDs: ['postgres'] });
const grafanaBuiltIn = meta({ id: 'grafana', name: '-- Grafana --', builtIn: true });
const mixedBuiltIn = meta({ id: 'mixed', name: '-- Mixed --', builtIn: true });

describe('toListSnapshot', () => {
  it('maps a connection to a list item with the plugin meta and the served version', () => {
    const { snapshot } = toListSnapshot([connection({})], [prometheus]);

    expect(snapshot.items).toEqual([{ uid: 'uid-prom', name: 'Prom', type: 'prometheus', meta: prometheus }]);
  });

  it('takes the default from the default label', () => {
    const { snapshot } = toListSnapshot(
      [connection({ name: 'a' }), connection({ name: 'b', labels: { default: 'true' } })],
      [prometheus, grafanaBuiltIn]
    );

    expect(snapshot.defaultUid).toBe('b');
  });

  it('falls back to -- Grafana -- as the default when no connection has the label, as boot data does', () => {
    const { snapshot } = toListSnapshot([connection({})], [prometheus, grafanaBuiltIn]);

    expect(snapshot.defaultUid).toBe('grafana');
  });

  it('normalizes an aliased plugin type to the plugin id', () => {
    const { snapshot } = toListSnapshot(
      [connection({ name: 'uid-pg', plugin: 'postgres', group: 'postgres.datasource.grafana.app' })],
      [postgres]
    );

    expect(snapshot.items[0].type).toBe('grafana-postgresql-datasource');
    expect(snapshot.items[0].meta).toBe(postgres);
  });

  it('derives the plugin type from the group when the connection omits it', () => {
    const { snapshot } = toListSnapshot([connection({ plugin: undefined })], [prometheus]);

    expect(snapshot.items[0].type).toBe('prometheus');
  });

  it('drops connections whose plugin has no meta and reports their types', () => {
    const { snapshot, droppedTypes } = toListSnapshot(
      [connection({}), connection({ name: 'uid-x', plugin: 'not-installed' })],
      [prometheus]
    );

    expect(snapshot.items.map((item) => item.uid)).toEqual(['uid-prom']);
    expect(droppedTypes).toEqual(['not-installed']);
  });

  it('synthesizes built-ins from the metas flagged builtIn, with the same uid and id as boot data', () => {
    const { snapshot } = toListSnapshot([], [prometheus, grafanaBuiltIn, mixedBuiltIn]);

    expect(snapshot.items).toEqual([
      { uid: 'grafana', name: '-- Grafana --', type: 'datasource', meta: grafanaBuiltIn },
      { uid: '-- Mixed --', name: '-- Mixed --', type: 'datasource', meta: mixedBuiltIn },
    ]);
    expect(snapshot.uidById).toEqual({ '-1': 'grafana' });
    expect(snapshot.settings?.grafana).toEqual({
      id: -1,
      uid: 'grafana',
      name: '-- Grafana --',
      type: 'datasource',
      meta: grafanaBuiltIn,
      jsonData: {},
      readOnly: false,
      isDefault: false,
    });
  });
});

describe('joinConnectionsWithMetas', () => {
  it('joins a connection with the meta of its installed plugin', () => {
    const joined = joinConnectionsWithMetas([connection({ labels: { default: 'true' } })], [prometheus]);

    expect(joined).toEqual([
      {
        uid: 'uid-prom',
        name: 'Prom',
        type: 'prometheus',
        isDefault: true,
        meta: prometheus,
      },
    ]);
  });

  it('keeps a connection whose plugin has no meta, without a meta and with the stored type', () => {
    const joined = joinConnectionsWithMetas(
      [connection({ name: 'uid-x', plugin: 'not-installed', group: 'not-installed.datasource.grafana.app' })],
      [prometheus]
    );

    expect(joined).toEqual([
      {
        uid: 'uid-x',
        name: 'Prom',
        type: 'not-installed',
        isDefault: false,
      },
    ]);
  });

  it('normalizes an aliased plugin type to the plugin id', () => {
    const joined = joinConnectionsWithMetas([connection({ plugin: 'postgres' })], [postgres]);

    expect(joined[0].type).toBe('grafana-postgresql-datasource');
    expect(joined[0].meta).toBe(postgres);
  });

  it('derives the stored type of an orphan from the group when the connection omits it', () => {
    const joined = joinConnectionsWithMetas(
      [connection({ plugin: undefined, group: 'not-installed.datasource.grafana.app' })],
      [prometheus]
    );

    expect(joined[0].type).toBe('not-installed');
    expect(joined[0].meta).toBeUndefined();
  });

  it('does not add the built-in data sources', () => {
    expect(joinConnectionsWithMetas([], [prometheus, grafanaBuiltIn])).toEqual([]);
  });
});

describe('toInstanceSettings', () => {
  const item: DataSourceInstanceListItem = {
    uid: 'uid-prom',
    name: 'Prom',
    type: 'prometheus',
    meta: prometheus,
  };

  it('maps a proxy data source with the proxy URL and the id from the deprecated internal id label', () => {
    const { settings, isDirectAccess } = toInstanceSettings(
      resource(
        { access: 'proxy', url: 'http://prom:9090', readOnly: true, jsonData: { httpMethod: 'POST' } },
        { 'grafana.app/deprecatedInternalID': '12' }
      ),
      item,
      connection({ labels: { default: 'true' } }),
      'v0alpha1'
    );

    expect(isDirectAccess).toBe(false);
    expect(settings).toEqual({
      id: 12,
      uid: 'uid-prom',
      name: 'Prom',
      type: 'prometheus',
      apiVersion: 'v0alpha1',
      meta: prometheus,
      isDefault: true,
      access: 'proxy',
      readOnly: true,
      url: '/api/datasources/proxy/uid/uid-prom',
      jsonData: { httpMethod: 'POST', directUrl: 'http://prom:9090' },
    });
  });

  it('leaves out the basic auth fields for a proxy data source, as boot data does', () => {
    const { settings } = toInstanceSettings(
      resource({ access: 'proxy', basicAuth: true, basicAuthUser: 'admin', user: 'u', withCredentials: true }),
      item,
      connection({}),
      'v0alpha1'
    );

    expect(settings).not.toHaveProperty('basicAuth');
    expect(settings).not.toHaveProperty('username');
    expect(settings).not.toHaveProperty('withCredentials');
    expect(settings.url).toBe('/api/datasources/proxy/uid/uid-prom');
  });

  it('keeps the upstream URL and withCredentials, but no credentials, for a direct data source', () => {
    const { settings, isDirectAccess } = toInstanceSettings(
      resource({
        access: 'direct',
        url: 'http://prom:9090',
        basicAuth: true,
        basicAuthUser: 'admin',
        withCredentials: true,
      }),
      item,
      connection({}),
      'v0alpha1'
    );

    expect(isDirectAccess).toBe(true);
    expect(settings.url).toBe('http://prom:9090');
    expect(settings.withCredentials).toBe(true);
    expect(settings).not.toHaveProperty('basicAuth');
    expect(settings).not.toHaveProperty('password');
  });

  it('defaults access to proxy and readOnly to false when the spec omits them', () => {
    const { settings } = toInstanceSettings(resource({}), item, connection({}), 'v0alpha1');

    expect(settings.access).toBe('proxy');
    expect(settings.readOnly).toBe(false);
  });

  it('reports the API version the settings were loaded from', () => {
    const { settings } = toInstanceSettings(resource({}), item, connection({}), 'v1beta1');

    expect(settings.apiVersion).toBe('v1beta1');
  });

  it('does not mutate the resource jsonData', () => {
    const jsonData = { httpMethod: 'POST' };

    toInstanceSettings(resource({ url: 'http://prom:9090', jsonData }), item, connection({}), 'v0alpha1');

    expect(jsonData).toEqual({ httpMethod: 'POST' });
  });

  it.each([
    { plugin: 'mssql', jsonData: {}, expected: { database: 'db' } },
    { plugin: 'mysql', jsonData: { database: '' }, expected: { database: 'db' } },
    { plugin: 'grafana-postgresql-datasource', jsonData: { database: 'kept' }, expected: { database: 'kept' } },
  ])('backfills jsonData.database from the spec for $plugin when it is empty', ({ plugin, jsonData, expected }) => {
    const { settings } = toInstanceSettings(
      resource({ database: 'db', jsonData }),
      { ...item, type: plugin },
      connection({ plugin }),
      'v0alpha1'
    );

    expect(settings.jsonData).toEqual(expected);
  });

  it.each(['influxdb', 'elasticsearch'])('sets the top-level database for %s', (plugin) => {
    const { settings } = toInstanceSettings(
      resource({ database: 'logs' }),
      { ...item, type: plugin },
      connection({ plugin }),
      'v0alpha1'
    );

    expect(settings.database).toBe('logs');
  });

  it.each(['prometheus', 'grafana-amazonprometheus-datasource', 'grafana-azureprometheus-datasource'])(
    'sets jsonData.directUrl to the upstream URL for %s',
    (plugin) => {
      const { settings } = toInstanceSettings(
        resource({ url: 'http://prom:9090' }),
        { ...item, type: plugin },
        connection({ plugin }),
        'v0alpha1'
      );

      expect(settings.jsonData).toEqual({ directUrl: 'http://prom:9090' });
    }
  );

  it('matches the per-type tweaks on the stored type, before alias normalization', () => {
    // Boot data matches on ds.Type, so an aliased `postgres` gets no database backfill.
    const { settings } = toInstanceSettings(
      resource({ database: 'db' }),
      { ...item, type: 'grafana-postgresql-datasource' },
      connection({ plugin: 'postgres' }),
      'v0alpha1'
    );

    expect(settings.jsonData).toEqual({});
  });
});
