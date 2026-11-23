import { convertLegacyQuery } from './legacySavedSearches';

const DATA_SOURCES = new Map([
  ['Prometheus', 'prom-uid'],
  ['Team Loki', 'loki-uid'],
]);

describe('convertLegacyQuery', () => {
  it.each([
    ['renames namespace to folder, keeping the name', 'namespace:"Team 01" cpu', 'folder:"Team 01" cpu'],
    ['drops group, type and source', 'group:infra type:alerting source:grafana cpu', 'cpu'],
    ['writes state:inactive as state:normal', 'state:inactive', 'state:normal'],
    ['writes health:err as health:error', 'health:err', 'health:error'],
    [
      'replaces data-source names with UIDs',
      'datasource:Prometheus datasource:"Team Loki"',
      'datasource:prom-uid datasource:loki-uid',
    ],
    ['keeps a data-source name that matches no data source', 'datasource:Gone', 'datasource:Gone'],
    [
      'keeps labels, plugins and title words',
      'label:team=~api.* plugins:hide "high load"',
      'label:team=~api.* plugins:hide "high load"',
    ],
  ])('%s', (_, query, expected) => {
    expect(convertLegacyQuery(query, 'alert', DATA_SOURCES)).toBe(expected);
  });

  it('keeps Alert-only filters on Alert rules and drops them on Recording rules', () => {
    const query = 'state:firing dashboard:abc contactPoint:email policy:team cpu';

    expect(convertLegacyQuery(query, 'alert', DATA_SOURCES)).toBe(query);
    expect(convertLegacyQuery(`type:recording ${query}`, 'recording', DATA_SOURCES)).toBe('cpu');
  });
});
