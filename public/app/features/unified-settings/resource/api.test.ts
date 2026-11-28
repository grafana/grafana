import { type BackendSrv, getBackendSrv } from '@grafana/runtime';

import { type SettingsResourceRef } from '../types';

import {
  getResource,
  loadResourceModel,
  mergePatch,
  resetResourceApiCacheForTests,
  resourceUrl,
  saveResourceSpec,
} from './api';
import preferencesOpenApi from './fixtures/preferences.grafana.app-v1.openapi.json';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const backend = { get: jest.fn(), patch: jest.fn(), post: jest.fn() };
const PREFERENCES: SettingsResourceRef = {
  group: 'preferences.grafana.app',
  version: 'v1',
  resource: 'preferences',
  name: 'namespace',
  namespaced: true,
};
const GVK = { group: 'preferences.grafana.app', version: 'v1', kind: 'Preferences' };

beforeEach(() => {
  jest.clearAllMocks();
  resetResourceApiCacheForTests();
  jest.mocked(getBackendSrv).mockReturnValue(backend as unknown as BackendSrv);
});

describe('resourceUrl', () => {
  it('is namespaced when the resource says so, cluster-scoped otherwise', () => {
    expect(resourceUrl(PREFERENCES)).toBe('/apis/preferences.grafana.app/v1/namespaces/default/preferences/namespace');
    const { namespaced: _namespaced, ...clusterScoped } = PREFERENCES;
    expect(resourceUrl(clusterScoped)).toBe('/apis/preferences.grafana.app/v1/preferences/namespace');
  });
});

describe('loadResourceModel', () => {
  it('builds the form model from the OpenAPI of the group version, fetched once', async () => {
    backend.get.mockResolvedValue(preferencesOpenApi);
    const first = await loadResourceModel(PREFERENCES);
    await loadResourceModel({ ...PREFERENCES, name: 'user-abc' });
    expect(backend.get).toHaveBeenCalledTimes(1);
    expect(backend.get).toHaveBeenCalledWith('/openapi/v3/apis/preferences.grafana.app/v1', undefined, undefined, {
      showErrorAlert: false,
    });
    expect(first?.gvk).toEqual(GVK);
    expect(first?.model.pluginId).toBe('preferences.grafana.app/preferences');
    expect(first?.model.fieldsByKey.theme).toBeDefined();
  });

  it('retries after a failed fetch', async () => {
    backend.get.mockRejectedValueOnce({ status: 503 }).mockResolvedValueOnce(preferencesOpenApi);
    await expect(loadResourceModel(PREFERENCES)).rejects.toEqual({ status: 503 });
    await expect(loadResourceModel(PREFERENCES)).resolves.toBeDefined();
  });
});

describe('getResource', () => {
  it('reads spec, version and annotations', async () => {
    backend.get.mockResolvedValue({
      metadata: { name: 'namespace', resourceVersion: '12', annotations: { 'grafana.app/managedBy': 'repo', n: 1 } },
      spec: { theme: 'dark' },
    });
    await expect(getResource(PREFERENCES)).resolves.toEqual({
      spec: { theme: 'dark' },
      resourceVersion: '12',
      annotations: { 'grafana.app/managedBy': 'repo' },
      exists: true,
    });
  });

  it('treats a missing object as an empty one', async () => {
    backend.get.mockRejectedValue({ status: 404, data: {} });
    await expect(getResource(PREFERENCES)).resolves.toEqual({ spec: {}, annotations: {}, exists: false });
  });

  it('passes other failures on', async () => {
    backend.get.mockRejectedValue({ status: 403, data: {} });
    await expect(getResource(PREFERENCES)).rejects.toEqual({ status: 403, data: {} });
  });
});

describe('mergePatch', () => {
  it('sends changes, additions and removals as null, recursing into objects and replacing arrays', () => {
    expect(
      mergePatch(
        { theme: 'dark', timezone: 'utc', navbar: { bookmarkUrls: ['/a'] }, queryHistory: { homeTab: 'query' } },
        { theme: 'light', language: 'en', navbar: { bookmarkUrls: ['/a', '/b'] }, queryHistory: { homeTab: 'query' } }
      )
    ).toEqual({ theme: 'light', timezone: null, language: 'en', navbar: { bookmarkUrls: ['/a', '/b'] } });
  });

  it('is empty when nothing changed', () => {
    expect(mergePatch({ a: { b: 1 } }, { a: { b: 1 } })).toEqual({});
  });
});

describe('saveResourceSpec', () => {
  it('patches spec with the loaded version as precondition', async () => {
    backend.patch.mockResolvedValue({ metadata: { resourceVersion: '13' }, spec: { theme: 'light' } });
    const saved = await saveResourceSpec(
      PREFERENCES,
      GVK,
      { spec: { theme: 'dark', timezone: 'utc' }, resourceVersion: '12', annotations: {}, exists: true },
      { theme: 'light' }
    );
    expect(backend.patch).toHaveBeenCalledWith(
      '/apis/preferences.grafana.app/v1/namespaces/default/preferences/namespace',
      { metadata: { resourceVersion: '12' }, spec: { theme: 'light', timezone: null } },
      { showErrorAlert: false, headers: { 'Content-Type': 'application/merge-patch+json' } }
    );
    expect(saved).toMatchObject({ resourceVersion: '13', spec: { theme: 'light' }, exists: true });
  });

  it('creates an object that does not exist yet', async () => {
    backend.post.mockResolvedValue({ metadata: { resourceVersion: '1' }, spec: { theme: 'light' } });
    await saveResourceSpec(PREFERENCES, GVK, { spec: {}, annotations: {}, exists: false }, { theme: 'light' });
    expect(backend.post).toHaveBeenCalledWith(
      '/apis/preferences.grafana.app/v1/namespaces/default/preferences',
      {
        apiVersion: 'preferences.grafana.app/v1',
        kind: 'Preferences',
        metadata: { name: 'namespace' },
        spec: { theme: 'light' },
      },
      { showErrorAlert: false }
    );
    expect(backend.patch).not.toHaveBeenCalled();
  });
});
