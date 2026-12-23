import { Store, type Scope } from '@grafana/data';
import { contextSrv } from 'app/core/services/context_srv';

import {
  RECENT_SCOPES_CHANGED_EVENT,
  RECENT_SCOPES_MAX,
  getRecentScopesKey,
  readStoredRecentScopes,
  writeRecentScope,
  type StoredRecentScopeSet,
} from './recentScopesStorage';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  config: {
    ...jest.requireActual('@grafana/runtime').config,
    buildInfo: { version: '10.0.0' },
  },
}));

const LEGACY_RECENT_SCOPES_KEY = 'grafana.scopes.recent';

function makeScope(name: string, defaultPath?: string[]): Scope {
  return {
    metadata: { name },
    spec: { title: name, filters: [], ...(defaultPath ? { defaultPath } : {}) },
  };
}

describe('recentScopesStorage', () => {
  let testStore: Store;
  const originalOrgId = contextSrv.user.orgId;
  const originalUserId = contextSrv.user.id;

  beforeEach(() => {
    testStore = new Store();
    window.localStorage.clear();
    contextSrv.user.orgId = 7;
    contextSrv.user.id = 42;
  });

  afterEach(() => {
    window.localStorage.clear();
    contextSrv.user.orgId = originalOrgId;
    contextSrv.user.id = originalUserId;
  });

  describe('getRecentScopesKey', () => {
    it('encodes the current org ID and user ID in the storage key', () => {
      expect(getRecentScopesKey()).toBe('grafana.scopes.recent.7.42');
    });

    it('falls back to 0 when org ID or user ID is missing', () => {
      contextSrv.user.orgId = Number.NaN;
      contextSrv.user.id = Number.NaN;
      expect(getRecentScopesKey()).toBe('grafana.scopes.recent.0.0');
    });
  });

  describe('readStoredRecentScopes', () => {
    it('returns empty array for empty string in store', () => {
      testStore.set(getRecentScopesKey(), '');
      expect(readStoredRecentScopes(testStore)).toEqual([]);
    });

    it('returns empty array when the scoped key is missing', () => {
      expect(readStoredRecentScopes(testStore)).toEqual([]);
    });

    it('returns empty array for malformed JSON', () => {
      testStore.set(getRecentScopesKey(), 'not-json{{{');
      expect(readStoredRecentScopes(testStore)).toEqual([]);
    });

    it('returns empty array when JSON is not an array', () => {
      testStore.set(getRecentScopesKey(), JSON.stringify({ scopeIds: ['a'] }));
      expect(readStoredRecentScopes(testStore)).toEqual([]);
    });

    it('skips entries with empty scopeIds', () => {
      const data = [{ scopeIds: [], version: '10.0.0' }];
      testStore.set(getRecentScopesKey(), JSON.stringify(data));
      expect(readStoredRecentScopes(testStore)).toEqual([]);
    });

    it('skips null entries', () => {
      const data = [null, { scopeIds: ['scope-a'], version: '10.0.0' }];
      testStore.set(getRecentScopesKey(), JSON.stringify(data));
      expect(readStoredRecentScopes(testStore)).toHaveLength(1);
    });

    it('skips non-object entries', () => {
      const data = ['string', 42, { scopeIds: ['scope-a'], version: '10.0.0' }];
      testStore.set(getRecentScopesKey(), JSON.stringify(data));
      expect(readStoredRecentScopes(testStore)).toHaveLength(1);
    });

    it('handles store.get throwing (e.g. sandboxed iframe SecurityError)', () => {
      const getSpy = jest.spyOn(testStore, 'get').mockImplementation(() => {
        throw new DOMException('SecurityError');
      });
      try {
        expect(readStoredRecentScopes(testStore)).toEqual([]);
      } finally {
        getSpy.mockRestore();
      }
    });

    it('strips scopeNodeId when version does not match current build', () => {
      const data: StoredRecentScopeSet[] = [{ scopeIds: ['scope-a'], scopeNodeId: 'node-1', version: 'old-version' }];
      testStore.set(getRecentScopesKey(), JSON.stringify(data));
      const result = readStoredRecentScopes(testStore);
      expect(result).toHaveLength(1);
      expect(result[0].scopeNodeId).toBeUndefined();
      expect(result[0].scopeIds).toEqual(['scope-a']);
    });

    it('preserves scopeNodeId when version matches current build', () => {
      const data = [{ scopeIds: ['scope-a'], scopeNodeId: 'node-1', version: '10.0.0' }];
      testStore.set(getRecentScopesKey(), JSON.stringify(data));
      const result = readStoredRecentScopes(testStore);
      expect(result[0].scopeNodeId).toBe('node-1');
    });

    it('preserves valid multi-scope entries', () => {
      const data = [{ scopeIds: ['scope-a', 'scope-b'], version: '10.0.0' }];
      testStore.set(getRecentScopesKey(), JSON.stringify(data));
      const result = readStoredRecentScopes(testStore);
      expect(result).toHaveLength(1);
      expect(result[0].scopeIds).toEqual(['scope-a', 'scope-b']);
    });

    it('reads only the current user and org scoped key', () => {
      testStore.set('grafana.scopes.recent.7.42', JSON.stringify([{ scopeIds: ['user-a-scope'], version: '10.0.0' }]));
      testStore.set('grafana.scopes.recent.7.99', JSON.stringify([{ scopeIds: ['user-b-scope'], version: '10.0.0' }]));
      testStore.set('grafana.scopes.recent.8.42', JSON.stringify([{ scopeIds: ['org-2-scope'], version: '10.0.0' }]));

      expect(readStoredRecentScopes(testStore)).toEqual([{ scopeIds: ['user-a-scope'], version: '10.0.0' }]);
    });

    it('does not return scopes written by another user', () => {
      writeRecentScope(testStore, [makeScope('user-a-scope')]);

      contextSrv.user.id = 99;
      expect(readStoredRecentScopes(testStore)).toEqual([]);
    });

    it('does not return scopes written in another org for the same user', () => {
      writeRecentScope(testStore, [makeScope('org-1-scope')]);

      contextSrv.user.orgId = 8;
      expect(readStoredRecentScopes(testStore)).toEqual([]);
    });

    it('removes the legacy unscoped grafana.scopes.recent key', () => {
      testStore.set(LEGACY_RECENT_SCOPES_KEY, JSON.stringify([{ scopeIds: ['legacy-scope'], version: '10.0.0' }]));

      expect(readStoredRecentScopes(testStore)).toEqual([]);
      expect(testStore.get(LEGACY_RECENT_SCOPES_KEY)).toBeUndefined();
    });
  });

  describe('writeRecentScope', () => {
    const dispatchEventSpy = jest.spyOn(window, 'dispatchEvent').mockImplementation(() => true);

    beforeEach(() => {
      dispatchEventSpy.mockClear();
      dispatchEventSpy.mockImplementation(() => true);
    });

    afterAll(() => {
      dispatchEventSpy.mockRestore();
    });

    it('writes to the org- and user-scoped storage key', () => {
      writeRecentScope(testStore, [makeScope('scope-a')]);

      expect(testStore.get('grafana.scopes.recent.7.42')).toBe(
        JSON.stringify([{ scopeIds: ['scope-a'], version: '10.0.0' }])
      );
      expect(testStore.get(LEGACY_RECENT_SCOPES_KEY)).toBeUndefined();
    });

    it('stores a new entry with correct shape', () => {
      writeRecentScope(testStore, [makeScope('scope-a')]);
      const stored = JSON.parse(testStore.get(getRecentScopesKey()));
      expect(stored).toHaveLength(1);
      expect(stored[0].scopeIds).toEqual(['scope-a']);
      expect(stored[0].version).toBe('10.0.0');
    });

    it('dispatches RECENT_SCOPES_CHANGED_EVENT on write', () => {
      writeRecentScope(testStore, [makeScope('scope-a')]);
      expect(dispatchEventSpy).toHaveBeenCalledTimes(1);
      const event = dispatchEventSpy.mock.calls[0][0] as Event;
      expect(event.type).toBe(RECENT_SCOPES_CHANGED_EVENT);
    });

    it('does not write when scopes array is empty', () => {
      writeRecentScope(testStore, []);
      expect(testStore.get(getRecentScopesKey())).toBeUndefined();
      expect(dispatchEventSpy).not.toHaveBeenCalled();
    });

    it('deduplicates by fingerprint (same scopeIds in any order)', () => {
      const existing = [{ scopeIds: ['scope-b', 'scope-a'], version: '10.0.0' }];
      testStore.set(getRecentScopesKey(), JSON.stringify(existing));
      writeRecentScope(testStore, [makeScope('scope-a'), makeScope('scope-b')]);
      const stored = JSON.parse(testStore.get(getRecentScopesKey()));
      expect(stored).toHaveLength(1);
      expect(stored[0].scopeIds).toEqual(['scope-a', 'scope-b']);
    });

    it('caps at RECENT_SCOPES_MAX entries', () => {
      const existing = Array.from({ length: RECENT_SCOPES_MAX }, (_, i) => ({
        scopeIds: [`scope-${i}`],
        version: '10.0.0',
      }));
      testStore.set(getRecentScopesKey(), JSON.stringify(existing));
      writeRecentScope(testStore, [makeScope('scope-new')]);
      const stored = JSON.parse(testStore.get(getRecentScopesKey()));
      expect(stored).toHaveLength(RECENT_SCOPES_MAX);
      expect(stored[0].scopeIds).toEqual(['scope-new']);
    });

    it('omits scopeNodeId when scope has a defaultPath', () => {
      writeRecentScope(testStore, [makeScope('scope-a', ['parent', 'leaf'])], 'leaf-node');
      const stored = JSON.parse(testStore.get(getRecentScopesKey()));
      expect(stored[0].scopeNodeId).toBeUndefined();
    });

    it('stores scopeNodeId when scope lacks a defaultPath', () => {
      writeRecentScope(testStore, [makeScope('scope-a')], 'leaf-node');
      const stored = JSON.parse(testStore.get(getRecentScopesKey()));
      expect(stored[0].scopeNodeId).toBe('leaf-node');
    });

    it('silently does nothing when store.set throws (e.g. sandboxed iframe)', () => {
      const setSpy = jest.spyOn(testStore, 'set').mockImplementation(() => {
        throw new DOMException('SecurityError');
      });
      try {
        expect(() => writeRecentScope(testStore, [makeScope('scope-a')])).not.toThrow();
        expect(dispatchEventSpy).not.toHaveBeenCalled();
      } finally {
        setSpy.mockRestore();
      }
    });

    it('does not leak a write from one user into another user key', () => {
      writeRecentScope(testStore, [makeScope('user-a-scope')]);

      contextSrv.user.id = 99;
      writeRecentScope(testStore, [makeScope('user-b-scope')]);

      expect(JSON.parse(testStore.get('grafana.scopes.recent.7.99'))).toEqual([
        { scopeIds: ['user-b-scope'], version: '10.0.0' },
      ]);
      expect(JSON.parse(testStore.get('grafana.scopes.recent.7.42'))).toEqual([
        { scopeIds: ['user-a-scope'], version: '10.0.0' },
      ]);
    });

    it('does not leak a write from one org into another org key for the same user', () => {
      writeRecentScope(testStore, [makeScope('org-1-scope')]);

      contextSrv.user.orgId = 8;
      writeRecentScope(testStore, [makeScope('org-2-scope')]);

      expect(JSON.parse(testStore.get('grafana.scopes.recent.8.42'))).toEqual([
        { scopeIds: ['org-2-scope'], version: '10.0.0' },
      ]);
      expect(JSON.parse(testStore.get('grafana.scopes.recent.7.42'))).toEqual([
        { scopeIds: ['org-1-scope'], version: '10.0.0' },
      ]);
    });

    it('removes the legacy unscoped grafana.scopes.recent key on write', () => {
      testStore.set(LEGACY_RECENT_SCOPES_KEY, JSON.stringify([{ scopeIds: ['legacy-scope'], version: '10.0.0' }]));

      writeRecentScope(testStore, [makeScope('scope-a')]);

      expect(testStore.get(LEGACY_RECENT_SCOPES_KEY)).toBeUndefined();
      expect(JSON.parse(testStore.get('grafana.scopes.recent.7.42'))).toEqual([
        { scopeIds: ['scope-a'], version: '10.0.0' },
      ]);
    });

    describe('QuotaExceededError retry', () => {
      function makeQuotaError() {
        return new DOMException('Storage quota exceeded', 'QuotaExceededError');
      }

      it('retries with one fewer entry on the scoped key and dispatches event when retry succeeds', () => {
        const existing = [
          { scopeIds: ['scope-0'], version: '10.0.0' },
          { scopeIds: ['scope-1'], version: '10.0.0' },
        ];
        testStore.set(getRecentScopesKey(), JSON.stringify(existing));

        const originalSet = testStore.set.bind(testStore);
        let setCallCount = 0;
        const setSpy = jest.spyOn(testStore, 'set').mockImplementation((key, value, options) => {
          setCallCount++;
          if (setCallCount === 1) {
            throw makeQuotaError();
          }
          originalSet(key, value, options);
        });

        try {
          writeRecentScope(testStore, [makeScope('scope-new')]);

          expect(setSpy).toHaveBeenCalledTimes(2);
          expect(setSpy).toHaveBeenNthCalledWith(1, 'grafana.scopes.recent.7.42', expect.any(String), {
            throwOnFailure: true,
          });
          expect(setSpy).toHaveBeenNthCalledWith(2, 'grafana.scopes.recent.7.42', expect.any(String), {
            throwOnFailure: true,
          });
          const retryStored = JSON.parse(setSpy.mock.calls[1][1] as string);
          expect(retryStored).toHaveLength(2);
          expect(retryStored[0].scopeIds).toEqual(['scope-new']);
          expect(dispatchEventSpy).toHaveBeenCalledTimes(1);
        } finally {
          setSpy.mockRestore();
        }
      });

      it('does not dispatch event when both set and retry throw', () => {
        const existing = [
          { scopeIds: ['scope-0'], version: '10.0.0' },
          { scopeIds: ['scope-1'], version: '10.0.0' },
        ];
        testStore.set(getRecentScopesKey(), JSON.stringify(existing));

        const setSpy = jest.spyOn(testStore, 'set').mockImplementation(() => {
          throw makeQuotaError();
        });

        try {
          expect(() => writeRecentScope(testStore, [makeScope('scope-new')])).not.toThrow();
          expect(setSpy).toHaveBeenNthCalledWith(1, 'grafana.scopes.recent.7.42', expect.any(String), {
            throwOnFailure: true,
          });
          expect(setSpy).toHaveBeenNthCalledWith(2, 'grafana.scopes.recent.7.42', expect.any(String), {
            throwOnFailure: true,
          });
          expect(dispatchEventSpy).not.toHaveBeenCalled();
        } finally {
          setSpy.mockRestore();
        }
      });

      it('does not retry when updated list has only one entry', () => {
        const setSpy = jest.spyOn(testStore, 'set').mockImplementation(() => {
          throw makeQuotaError();
        });

        try {
          writeRecentScope(testStore, [makeScope('scope-a')]);

          expect(setSpy).toHaveBeenCalledTimes(1);
          expect(setSpy).toHaveBeenCalledWith('grafana.scopes.recent.7.42', expect.any(String), {
            throwOnFailure: true,
          });
          expect(dispatchEventSpy).not.toHaveBeenCalled();
        } finally {
          setSpy.mockRestore();
        }
      });
    });
  });
});
