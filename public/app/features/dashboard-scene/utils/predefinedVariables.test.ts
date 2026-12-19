import { defaultCustomVariableSpec, type VariableKind } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { type Variable } from 'app/api/clients/dashboard/v2beta1';
import { buildVariableResource } from 'app/features/variables-management/utils';

import { clearPredefinedVariablesCache } from './cache';
import { fetchPredefinedVariables, isPredefinedOrigin, toControlSourceRef } from './predefinedVariables';

const GLOBAL_DASHBOARD_VARIABLES_FLAG = 'grafana.dashboardGlobalVariables';

const mockGet = jest.fn();

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: () => ({ get: mockGet }),
}));

function makeVariable(name: string, folderUid?: string): Variable {
  const kind: VariableKind = {
    kind: 'CustomVariable',
    spec: { ...defaultCustomVariableSpec(), name, query: 'a,b,c' },
  };
  return buildVariableResource(kind, folderUid);
}

function mockListResponses({ global = [], folder = [] }: { global?: Variable[]; folder?: Variable[] }) {
  mockGet.mockImplementation(async (_url: string, params: { labelSelector: string }) => {
    if (params.labelSelector.startsWith('!')) {
      return { items: global, metadata: {} };
    }
    return { items: folder, metadata: {} };
  });
}

describe('fetchPredefinedVariables', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    clearPredefinedVariablesCache();
    setTestFlags({ [GLOBAL_DASHBOARD_VARIABLES_FLAG]: true });
  });

  afterEach(() => {
    setTestFlags({});
  });

  it('returns an empty list without fetching when the feature toggle is off', async () => {
    setTestFlags({ [GLOBAL_DASHBOARD_VARIABLES_FLAG]: false });

    const result = await fetchPredefinedVariables('folder-1');

    expect(result).toEqual([]);
    expect(mockGet).not.toHaveBeenCalled();
  });

  it('fetches only global variables when no folder uid is given', async () => {
    mockListResponses({ global: [makeVariable('region')] });

    const result = await fetchPredefinedVariables();

    expect(mockGet).toHaveBeenCalledTimes(1);
    expect(mockGet.mock.calls[0][1]).toMatchObject({ labelSelector: '!grafana.app/folder' });
    expect(result).not.toBeNull();
    expect(result).toHaveLength(1);
    expect(result![0].spec.name).toBe('region');
    expect(result![0].spec.origin).toEqual({ type: 'global' });
  });

  it('fetches global and folder variables and tags each with its origin', async () => {
    mockListResponses({
      global: [makeVariable('region')],
      folder: [makeVariable('cluster', 'folder-1')],
    });

    const result = await fetchPredefinedVariables('folder-1');

    expect(mockGet).toHaveBeenCalledTimes(2);
    const selectors = mockGet.mock.calls.map((call) => call[1].labelSelector);
    expect(selectors).toEqual(expect.arrayContaining(['!grafana.app/folder', 'grafana.app/folder=folder-1']));

    // Hierarchy order: global, then folder-scoped.
    expect(result).not.toBeNull();
    expect(result!.map((v) => v.spec.name)).toEqual(['region', 'cluster']);
    expect(result![0].spec.origin).toEqual({ type: 'global' });
    expect(result![1].spec.origin).toEqual({ type: 'folder', folderUid: 'folder-1' });
  });

  it('drops global variables shadowed by a folder variable of the same name', async () => {
    mockListResponses({
      global: [makeVariable('region'), makeVariable('cluster')],
      folder: [makeVariable('cluster', 'folder-1')],
    });

    const result = await fetchPredefinedVariables('folder-1');

    expect(result).not.toBeNull();
    expect(result!.map((v) => v.spec.name)).toEqual(['region', 'cluster']);
    expect(result![1].spec.origin).toEqual({ type: 'folder', folderUid: 'folder-1' });
  });

  it('returns null when the fetch errors so callers can keep existing variables', async () => {
    const warnSpy = jest.spyOn(console, 'warn').mockImplementation(() => {});
    mockGet.mockRejectedValue(new Error('boom'));

    const result = await fetchPredefinedVariables('folder-1');

    expect(result).toBeNull();
    expect(warnSpy).toHaveBeenCalled();
    warnSpy.mockRestore();
  });

  it('serves repeat calls for the same folder from cache', async () => {
    mockListResponses({ global: [makeVariable('region')] });

    await fetchPredefinedVariables();
    await fetchPredefinedVariables();

    expect(mockGet).toHaveBeenCalledTimes(1);
  });

  it('does not cache a list that was requested before the cache was cleared', async () => {
    let resolveStale: (value: { items: Variable[]; metadata: {} }) => void = () => {};
    mockGet.mockImplementationOnce(() => new Promise((resolve) => (resolveStale = resolve)));
    const stale = fetchPredefinedVariables();

    clearPredefinedVariablesCache();
    resolveStale({ items: [makeVariable('region')], metadata: {} });
    await stale;

    mockListResponses({ global: [makeVariable('region'), makeVariable('env')] });
    const fresh = await fetchPredefinedVariables();

    expect(mockGet).toHaveBeenCalledTimes(2);
    expect(fresh!.map((v) => v.spec.name)).toEqual(['env', 'region']);
  });

  it('pages through list responses using continue tokens', async () => {
    const pageOne = makeVariable('one');
    const pageTwo = makeVariable('two');
    mockGet.mockImplementation(async (_url: string, params: { labelSelector: string; continue?: string }) => {
      if (params.continue) {
        return { items: [pageTwo], metadata: {} };
      }
      return { items: [pageOne], metadata: { continue: 'next-token' } };
    });

    const result = await fetchPredefinedVariables();

    expect(mockGet).toHaveBeenCalledTimes(2);
    expect(result).not.toBeNull();
    expect(result!.map((v) => v.spec.name)).toEqual(['one', 'two']);
  });
});

describe('isPredefinedOrigin', () => {
  it('recognizes global and folder origins', () => {
    expect(isPredefinedOrigin(toControlSourceRef({ type: 'global' }))).toBe(true);
    expect(isPredefinedOrigin(toControlSourceRef({ type: 'folder', folderUid: 'f1' }))).toBe(true);
  });

  it('rejects datasource origins and empty values', () => {
    expect(isPredefinedOrigin({ type: 'datasource', group: 'prometheus' })).toBe(false);
    expect(isPredefinedOrigin(undefined)).toBe(false);
    expect(isPredefinedOrigin(null)).toBe(false);
  });
});
