import { getDataSourceInstanceList } from '@grafana/runtime';

import { setupDataSources } from '../../testSetup/datasources';
import { mockDataSource } from '../../testSetup/mockDataSource';

import { convertLegacySearches } from './legacySavedSearches';

jest.mock('@grafana/runtime', () => {
  const actual = jest.requireActual('@grafana/runtime');
  return { ...actual, getDataSourceInstanceList: jest.fn(actual.getDataSourceInstanceList) };
});

beforeEach(() => {
  setupDataSources(
    mockDataSource({ name: 'Prometheus', uid: 'prom-uid' }, { alerting: true }),
    mockDataSource({ name: 'Team Loki', uid: 'loki-uid', type: 'loki' }, { alerting: true })
  );
});

async function convert(query: string) {
  const { alert, recording } = await convertLegacySearches([{ id: 'id', name: 'name', query, isDefault: false }]);
  return { alert: alert.map((search) => search.query), recording: recording.map((search) => search.query) };
}

describe('convertLegacySearches', () => {
  it.each([
    ['renames namespace to folder, keeping the name', 'namespace:"Team 01" cpu', 'cpu folder:"Team 01"'],
    ['drops group, type and source', 'group:infra type:alerting source:grafana cpu', 'cpu'],
    ['writes state:inactive as state:normal', 'state:inactive', 'state:normal'],
    ['writes health:err as health:error', 'health:err', 'health:error'],
    [
      'replaces data-source names with UIDs',
      'datasource:Prometheus datasource:"Team Loki"',
      'datasource:prom-uid datasource:loki-uid',
    ],
    ['drops a data-source name that matches no data source', 'datasource:Gone cpu', 'cpu'],
    [
      'keeps labels, plugins and title words',
      'label:team=~api.* plugins:hide high',
      'high label:team=~api.* plugins:hide',
    ],
    ['keeps the rule name as a rule filter', 'rule:"Disk usage" high', 'rule:"Disk usage" high'],
    ['writes a one-word rule name unquoted', 'rule:"latency" namespace:Prod', 'rule:latency folder:Prod'],
    ['keeps a colon in the rule name', 'rule:"db:primary" cpu', 'rule:db:primary cpu'],
  ])('%s', async (_, query, expected) => {
    expect(await convert(query)).toEqual({ alert: [expected], recording: [] });
  });

  it.each([
    ['state:unknown cpu', 'cpu'],
    ['policy:user-defined cpu', 'cpu'],
    ['contactPoint:"on*" cpu', 'cpu'],
    ['dashboard:ab* cpu', 'cpu'],
    ['label:team=api label:env=prod*', 'label:team=api'],
  ])('removes only the values the Alert rules page refuses from %s', async (query, expected) => {
    expect(await convert(query)).toEqual({ alert: [expected], recording: [] });
  });

  it.each([
    ['cpu* label:team=api', 'cpu label:team=api'],
    ['"high load*" cpu', 'high load cpu'],
    ['rule:cpu* high', 'rule:cpu high'],
    ['rule:"cpu* high" disk', 'rule:"cpu high" disk'],
    ['disk 90%', 'disk 90'],
  ])('removes the wildcards the Alert rules page refuses from the title text of %s', async (query, expected) => {
    expect(await convert(query)).toEqual({ alert: [expected], recording: [] });
  });

  it('keeps the Alert-only filters only on searches copied to Alert rules', async () => {
    const query = 'state:firing dashboard:abc contactPoint:email cpu';

    expect(await convert(query)).toEqual({
      alert: ['cpu dashboard:abc contactPoint:email state:firing'],
      recording: [],
    });
    expect(await convert(`type:recording ${query}`)).toEqual({ alert: [], recording: ['cpu'] });
  });

  it.each([
    ['data-source-managed rules', 'source:datasource state:firing'],
    ['no filter left after conversion', 'group:infra'],
    ['nothing left once refused filters are removed', 'policy:default'],
    ['nothing left once wildcards are removed', '*'],
  ])('leaves out a search for %s', async (_, query) => {
    expect(await convert(query)).toEqual({ alert: [], recording: [] });
  });

  it.each([
    ['label:shard=~prod\\d+', false],
    ['label:env!~dev', false],
    ['type:recording label:shard=~prod\\d+', false],
    ['label:team=api', true],
  ])('copies the default %s as default: %s', async (query, isDefault) => {
    const { alert, recording } = await convertLegacySearches([{ id: 'id', name: 'name', query, isDefault: true }]);
    expect([...alert, ...recording].map((search) => search.isDefault)).toEqual([isDefault]);
  });

  it('copies searches without a data source filter when the data source list fails', async () => {
    jest.mocked(getDataSourceInstanceList).mockRejectedValueOnce(new Error('lookup failed'));

    expect(await convert('state:firing cpu')).toEqual({ alert: ['cpu state:firing'], recording: [] });
  });
});
