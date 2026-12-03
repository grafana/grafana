import { type DataSourceApi } from '@grafana/data';
import { getDataSourceInstance } from '@grafana/runtime';

import { ownedNamespaces, ownsNoNamespace } from '../ownedScope';

import {
  fetchKubernetesLabelValues,
  kubernetesOutsideOwnScope,
  kubernetesScope,
  parseKubernetesFilter,
} from './kubernetesFilter';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
}));

// The Knowledge Graph lookup is a network call with tests of its own.
jest.mock('../ownedScope', () => ({ ownedNamespaces: jest.fn(), ownsNoNamespace: jest.fn() }));

const mockGetDataSourceInstance = jest.mocked(getDataSourceInstance);
const mockOwnedNamespaces = jest.mocked(ownedNamespaces);
const mockOwnsNoNamespace = jest.mocked(ownsNoNamespace);
const getTagValues = jest.fn();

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
  mockOwnedNamespaces.mockReset();
  mockOwnedNamespaces.mockResolvedValue([]);
  mockOwnsNoNamespace.mockReset();
  mockOwnsNoNamespace.mockResolvedValue(false);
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
  it("applies the namespaces the user's teams own while nothing is stored, and no scope when they own none", async () => {
    mockOwnedNamespaces.mockResolvedValue(['loki-dev', 'loki-prod']);
    await expect(kubernetesScope('')({ uid: 'uid-a' })).resolves.toEqual({
      cluster: '',
      namespaces: ['loki-dev', 'loki-prod'],
      nodes: [],
    });

    mockOwnedNamespaces.mockResolvedValue([]);
    await expect(kubernetesScope('')({ uid: 'uid-a' })).resolves.toBeNull();
  });

  it('applies a stored filter on the datasource it was saved for, and no scope on another', async () => {
    mockOwnedNamespaces.mockResolvedValue(['loki-dev']);
    const scopeOn = kubernetesScope(JSON.stringify(stored));

    await expect(scopeOn({ uid: 'uid-a' })).resolves.toEqual(stored);
    // The card flags that filter as not applied and shows the whole fleet; the owned default must not narrow it.
    await expect(scopeOn({ uid: 'uid-b' })).resolves.toBeNull();
    expect(mockOwnedNamespaces).not.toHaveBeenCalled();
  });

  it.each([
    { name: 'the whole-fleet pick of a cleared card', raw: 'all' },
    { name: 'an emptied filter', raw: JSON.stringify({ ...stored, cluster: '', namespaces: [], nodes: [] }) },
    { name: 'an unreadable value', raw: '{not json' },
  ])('applies no scope for $name, whatever the teams own', async ({ raw }) => {
    mockOwnedNamespaces.mockResolvedValue(['loki-dev']);

    await expect(kubernetesScope(raw)({ uid: 'uid-a' })).resolves.toBeNull();
    expect(mockOwnedNamespaces).not.toHaveBeenCalled();
  });
});

describe('kubernetesOutsideOwnScope', () => {
  it("follows what the graph says the user's teams own while nothing is stored", async () => {
    mockOwnsNoNamespace.mockResolvedValue(true);
    await expect(kubernetesOutsideOwnScope('')()).resolves.toBe(true);

    mockOwnsNoNamespace.mockResolvedValue(false);
    await expect(kubernetesOutsideOwnScope('')()).resolves.toBe(false);
  });

  it.each([
    { name: 'a stored filter', raw: JSON.stringify(stored) },
    { name: 'a pick of the whole fleet', raw: 'all' },
  ])("keeps the card the user's own for $name, without asking the graph", async ({ raw }) => {
    mockOwnsNoNamespace.mockResolvedValue(true);

    await expect(kubernetesOutsideOwnScope(raw)()).resolves.toBe(false);
    expect(mockOwnsNoNamespace).not.toHaveBeenCalled();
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
