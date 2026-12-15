import { type DataSourceApi } from '@grafana/data';
import { getDataSourceInstance } from '@grafana/runtime';

import { stubOwners } from '../teamScope/test-utils';

import {
  fetchKubernetesLabelValues,
  kubernetesScope,
  parseKubernetesFilter,
  summarizeKubernetesScope,
} from './kubernetesFilter';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
}));

const mockGetDataSourceInstance = jest.mocked(getDataSourceInstance);
const getTagValues = jest.fn();

/** The owners of `namespaces`. */
const ownersOf = (namespaces: string[]) => stubOwners({ namespaces: async () => namespaces });

const stored = {
  datasourceUid: 'uid-a',
  datasourceName: 'Prometheus',
  cluster: 'prod',
  namespaces: ['team-a'],
  nodes: ['node-1'],
};

beforeEach(() => {
  getTagValues.mockReset();
  mockGetDataSourceInstance.mockReset();
  mockGetDataSourceInstance.mockResolvedValue({ getTagValues } as unknown as DataSourceApi);
});

describe('parseKubernetesFilter', () => {
  it('reads a missing, malformed or wrongly shaped value as fleet-wide', () => {
    expect(parseKubernetesFilter(undefined)).toBeNull();
    expect(parseKubernetesFilter('{not json')).toBeNull();
    expect(parseKubernetesFilter(JSON.stringify({ ...stored, namespaces: 'team-a' }))).toBeNull();
  });

  it('trims values, drops blank entries and reads what is left empty as fleet-wide', () => {
    expect(
      parseKubernetesFilter(JSON.stringify({ ...stored, cluster: ' prod ', namespaces: ['', ' a '], nodes: [] }))
    ).toEqual({ ...stored, cluster: 'prod', namespaces: ['a'], nodes: [] });
    expect(parseKubernetesFilter(JSON.stringify({ ...stored, cluster: ' ', namespaces: [''], nodes: [] }))).toBeNull();
  });
});

describe('kubernetesScope', () => {
  it('applies a stored filter as it is on the datasource it was saved for, and no scope on another, where the homepage is kept to no owners', async () => {
    const scopeOn = kubernetesScope(JSON.stringify(stored), null);

    await expect(scopeOn({ uid: 'uid-a' })).resolves.toEqual(stored);
    await expect(scopeOn({ uid: 'uid-b' })).resolves.toBeNull();
  });

  it('applies the namespaces the owners own while nothing is stored, and no scope when they own none', async () => {
    await expect(kubernetesScope('', ownersOf(['loki-dev', 'loki-prod']))({ uid: 'uid-a' })).resolves.toEqual({
      cluster: '',
      namespaces: ['loki-dev', 'loki-prod'],
      nodes: [],
    });

    await expect(kubernetesScope('', ownersOf([]))({ uid: 'uid-a' })).resolves.toBeNull();
  });

  it('applies a stored filter as it is while the owners own no namespace', async () => {
    await expect(kubernetesScope(JSON.stringify(stored), ownersOf([]))({ uid: 'uid-a' })).resolves.toEqual(stored);
  });

  it('keeps a stored filter within the namespaces the owners own, dropping the ones it names outside them', async () => {
    const filter = { ...stored, namespaces: ['team-a', 'someone-elses'] };
    const scopeOn = kubernetesScope(JSON.stringify(filter), ownersOf(['loki-dev', 'team-a']));

    await expect(scopeOn({ uid: 'uid-a' })).resolves.toEqual({ ...filter, namespaces: ['team-a'] });
  });

  it('keeps every owned namespace, with the rest of the filter, when it names none of them', async () => {
    const scopeOn = kubernetesScope(JSON.stringify(stored), ownersOf(['loki-dev', 'loki-prod']));

    await expect(scopeOn({ uid: 'uid-a' })).resolves.toEqual({ ...stored, namespaces: ['loki-dev', 'loki-prod'] });
  });

  it('applies the owned namespaces, not the whole fleet, on a datasource the filter was not saved for', async () => {
    const scopeOn = kubernetesScope(JSON.stringify(stored), ownersOf(['loki-dev']));

    await expect(scopeOn({ uid: 'uid-b' })).resolves.toEqual({ cluster: '', namespaces: ['loki-dev'], nodes: [] });
  });

  it.each([
    { name: 'the whole-fleet pick an earlier build stored for a cleared card', raw: 'all' },
    { name: 'an emptied filter', raw: JSON.stringify({ ...stored, cluster: '', namespaces: [], nodes: [] }) },
    { name: 'an unreadable value', raw: '{not json' },
  ])('goes back to the namespaces the owners own for $name, never to the whole fleet', async ({ raw }) => {
    await expect(kubernetesScope(raw, ownersOf(['loki-dev']))({ uid: 'uid-a' })).resolves.toEqual({
      cluster: '',
      namespaces: ['loki-dev'],
      nodes: [],
    });
  });

  it('rejects, rather than falling back to the whole fleet, when what the owners own cannot be read', async () => {
    const owners = stubOwners({ namespaces: () => Promise.reject(new Error('graph down')) });

    await expect(kubernetesScope(JSON.stringify(stored), owners)({ uid: 'uid-a' })).rejects.toThrow('graph down');
  });
});

describe('summarizeKubernetesScope', () => {
  const scope = { cluster: 'prod', namespaces: ['loki-dev', 'loki-prod'], nodes: ['node-1'] };

  it('lists every part of a scope where no namespace is owned', () => {
    expect(summarizeKubernetesScope(scope, [])).toBe('Cluster: prod · Namespaces: loki-dev, loki-prod · Nodes: node-1');
  });

  it('counts the namespaces, instead of listing them, when they are every one the owners own', () => {
    expect(summarizeKubernetesScope(scope, ['loki-prod', 'loki-dev'])).toBe(
      "Cluster: prod · your teams' 2 namespaces · Nodes: node-1"
    );
    expect(summarizeKubernetesScope({ cluster: '', namespaces: ['loki-dev'], nodes: [] }, ['loki-dev'])).toBe(
      "your teams' namespace"
    );
  });

  it('lists the namespaces when they are only some of what the owners own', () => {
    expect(summarizeKubernetesScope({ cluster: '', namespaces: ['loki-dev'], nodes: [] }, ['loki-dev', 'mimir'])).toBe(
      'Namespaces: loki-dev'
    );
  });
});

describe('fetchKubernetesLabelValues', () => {
  it('asks the datasource for the label values of the source metric within the cluster', async () => {
    getTagValues.mockResolvedValue([{ text: 'team-a', value: 'team-a' }]);

    await expect(fetchKubernetesLabelValues('uid-a', 'namespace', 'prod')).resolves.toEqual(['team-a']);

    expect(mockGetDataSourceInstance).toHaveBeenCalledWith({ uid: 'uid-a' });
    expect(getTagValues).toHaveBeenCalledWith(
      expect.objectContaining({
        key: 'namespace',
        filters: [{ key: 'cluster', operator: '=', value: 'prod' }],
        queries: [{ refId: 'values', expr: 'kube_namespace_status_phase' }],
      })
    );

    // No local cache: the datasource owns reuse, so every call reaches it.
    await fetchKubernetesLabelValues('uid-a', 'namespace', '');

    expect(getTagValues).toHaveBeenCalledTimes(2);
    expect(getTagValues).toHaveBeenLastCalledWith(expect.objectContaining({ filters: [] }));
  });

  it('reads as empty when the datasource cannot list label values', async () => {
    mockGetDataSourceInstance.mockResolvedValue({} as DataSourceApi);

    await expect(fetchKubernetesLabelValues('uid-c', 'cluster', '')).resolves.toEqual([]);
  });
});
