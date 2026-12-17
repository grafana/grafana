import { type DataSourceApi, type DataSourceInstanceSettings, type DataSourcePluginMeta } from '@grafana/data';

import { type DataSourceSrv, setDataSourceSrv } from '../dataSourceSrv';
import { setLogger } from '../logging/registry';
import { setTemplateSrv, type TemplateSrv } from '../templateSrv';
import { NoUserSessionError } from '../user';

import { setDataSourceCacheSource, toListItem } from './cache';
import { FALLBACK_TO_LEGACY_REF_WARNING } from './constants';
import { setExpressionDataSourceInstance } from './expressionDs';
import { _resetForTests, setDataSourceInstanceSettings } from './settings';
import { type DataSourceCacheSource, type DataSourceListSnapshot } from './sources/types';
import { getDataSourceRefSync, waitForDataSourceCacheFill } from './syncRef';

function ds(overrides: Partial<DataSourceInstanceSettings>): DataSourceInstanceSettings {
  return {
    id: 1,
    uid: 'uid',
    name: 'name',
    type: 'test-db',
    access: 'proxy',
    jsonData: {},
    readOnly: false,
    meta: { id: 'test-db', name: 'Test DB', type: 'datasource', metrics: true } as DataSourcePluginMeta,
    ...overrides,
  };
}

const alpha = ds({ id: 1, uid: 'uid-alpha', name: 'Alpha', type: 'test-db' });
const bravo = ds({ id: 2, uid: 'uid-bravo', name: 'Bravo', type: 'default-db', isDefault: true });
const versioned = ds({ id: 3, uid: 'uid-versioned', name: 'Versioned', type: 'test-db', apiVersion: 'v1' });
const fixtures = { Alpha: alpha, Bravo: bravo, Versioned: versioned };

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

// A source without an initial snapshot, as the MT source is: the cache stays empty until the fill.
function mtSource(loadList: () => Promise<DataSourceListSnapshot>): DataSourceCacheSource {
  return {
    kind: 'mt',
    getInitialSnapshot: () => undefined,
    loadList: jest.fn(loadList),
    refreshList: jest.fn(),
    loadSettings: jest.fn(),
  };
}

function useMtSource(loadList: () => Promise<DataSourceListSnapshot>): DataSourceCacheSource {
  _resetForTests();
  const source = mtSource(loadList);
  setDataSourceCacheSource(source);
  return source;
}

const mtSnapshot: DataSourceListSnapshot = { items: [toListItem(alpha), toListItem(bravo)], defaultUid: 'uid-bravo' };

const logWarning = jest.fn();
const legacyGetInstanceSettings = jest.fn();

beforeEach(() => {
  logWarning.mockClear();
  legacyGetInstanceSettings.mockReset();
  setLogger('grafana/runtime.plugins.datasource', {
    logDebug: jest.fn(),
    logError: jest.fn(),
    logInfo: jest.fn(),
    logMeasurement: jest.fn(),
    logWarning,
  });
  setDataSourceSrv({ getInstanceSettings: legacyGetInstanceSettings } as unknown as DataSourceSrv);
  setTemplateSrv({ replace: (target?: string) => target ?? '' } as unknown as TemplateSrv);
  setDataSourceInstanceSettings(fixtures, 'Bravo');
});

describe('getDataSourceRefSync', () => {
  describe('with the boot source', () => {
    it('resolves a uid', () => {
      expect(getDataSourceRefSync('uid-alpha')).toEqual({ uid: 'uid-alpha', type: 'test-db' });
    });

    it('resolves a name', () => {
      expect(getDataSourceRefSync('Alpha')).toEqual({ uid: 'uid-alpha', type: 'test-db' });
    });

    it('resolves a numeric id', () => {
      expect(getDataSourceRefSync('1')).toEqual({ uid: 'uid-alpha', type: 'test-db' });
    });

    it('resolves a ref object by its uid', () => {
      expect(getDataSourceRefSync({ uid: 'uid-alpha' })).toEqual({ uid: 'uid-alpha', type: 'test-db' });
    });

    it.each([null, undefined, 'default'])('resolves %p to the default data source', (ref) => {
      expect(getDataSourceRefSync(ref)).toEqual({ uid: 'uid-bravo', type: 'default-db' });
    });

    it('resolves a type-only ref to a data source of that type', () => {
      expect(getDataSourceRefSync({ type: 'test-db' })?.type).toBe('test-db');
    });

    it('resolves a type-only ref without a match to the default data source', () => {
      expect(getDataSourceRefSync({ type: 'nonexistent' })).toEqual({ uid: 'uid-bravo', type: 'default-db' });
    });

    it('carries the apiVersion of the instance settings, as getDataSourceRef on the legacy settings does', () => {
      expect(getDataSourceRefSync('uid-versioned')).toEqual({
        uid: 'uid-versioned',
        type: 'test-db',
        apiVersion: 'v1',
      });
    });

    it('does not consult the legacy DataSourceSrv on a hit', () => {
      getDataSourceRefSync('uid-alpha');

      expect(legacyGetInstanceSettings).not.toHaveBeenCalled();
      expect(logWarning).not.toHaveBeenCalled();
    });

    it('returns undefined without a warning when neither the cache nor the legacy DataSourceSrv knows the ref', () => {
      expect(getDataSourceRefSync('uid-missing')).toBeUndefined();
      expect(legacyGetInstanceSettings).toHaveBeenCalledWith('uid-missing', undefined);
      expect(logWarning).not.toHaveBeenCalled();
    });
  });

  describe('template variables', () => {
    beforeEach(() => {
      setTemplateSrv({
        replace: (target?: string) => target?.replace(/\$\{?ds\}?/, 'uid-alpha') ?? '',
      } as unknown as TemplateSrv);
    });

    it.each(['$ds', '${ds}'])('keeps the raw variable %p as the uid and takes the type of the current value', (ref) => {
      expect(getDataSourceRefSync(ref)).toEqual({ uid: ref, type: 'test-db' });
    });

    it('keeps the raw variable of a ref object', () => {
      expect(getDataSourceRefSync({ uid: '$ds' })).toEqual({ uid: '$ds', type: 'test-db' });
    });

    it('interpolates with scopedVars', () => {
      setTemplateSrv({
        replace: (target?: string, scopedVars?: Record<string, { value: string }>) =>
          target?.replace('$ds', scopedVars?.ds.value ?? '') ?? '',
      } as unknown as TemplateSrv);

      expect(getDataSourceRefSync('$ds', { ds: { text: 'Bravo', value: 'uid-bravo' } })).toEqual({
        uid: '$ds',
        type: 'default-db',
      });
    });
  });

  describe('expression refs', () => {
    const expression = ds({ id: 0, uid: '__expr__', name: 'Expression', type: '__expr__' });

    it.each(['__expr__', '-100', { uid: '__expr__' }, { type: '__expr__', uid: '__expr__' }])(
      'resolves %p to the expression data source',
      (ref) => {
        setExpressionDataSourceInstance({ instanceSettings: expression } as unknown as DataSourceApi);

        expect(getDataSourceRefSync(ref)).toEqual({ uid: '__expr__', type: '__expr__' });
      }
    );

    it('falls back to the legacy DataSourceSrv when the expression data source is not registered', () => {
      legacyGetInstanceSettings.mockReturnValue(expression);

      expect(getDataSourceRefSync('__expr__')).toEqual({ uid: '__expr__', type: '__expr__' });
      expect(logWarning).toHaveBeenCalledWith(FALLBACK_TO_LEGACY_REF_WARNING, { ref: '__expr__' });
    });
  });

  describe('with an MT source whose fill has not finished', () => {
    beforeEach(() => {
      useMtSource(() => deferred<DataSourceListSnapshot>().promise);
    });

    it('falls back to the legacy DataSourceSrv and logs a warning', () => {
      legacyGetInstanceSettings.mockReturnValue(alpha);

      expect(getDataSourceRefSync('uid-alpha')).toEqual({ uid: 'uid-alpha', type: 'test-db' });
      expect(legacyGetInstanceSettings).toHaveBeenCalledWith('uid-alpha', undefined);
      expect(logWarning).toHaveBeenCalledWith(FALLBACK_TO_LEGACY_REF_WARNING, { ref: 'uid-alpha' });
    });

    it('falls back for the default data source', () => {
      legacyGetInstanceSettings.mockReturnValue(bravo);

      expect(getDataSourceRefSync(null)).toEqual({ uid: 'uid-bravo', type: 'default-db' });
      expect(logWarning).toHaveBeenCalledWith(FALLBACK_TO_LEGACY_REF_WARNING, { ref: 'default' });
    });

    it('passes scopedVars through and keeps the shape of the legacy templated result', () => {
      const scopedVars = { ds: { text: 'Alpha', value: 'uid-alpha' } };
      legacyGetInstanceSettings.mockReturnValue({ ...alpha, uid: '$ds', name: '$ds' });

      expect(getDataSourceRefSync('$ds', scopedVars)).toEqual({ uid: '$ds', type: 'test-db' });
      expect(legacyGetInstanceSettings).toHaveBeenCalledWith('$ds', scopedVars);
    });

    it('carries the apiVersion of the legacy settings', () => {
      legacyGetInstanceSettings.mockReturnValue(versioned);

      expect(getDataSourceRefSync('uid-versioned')).toEqual({
        uid: 'uid-versioned',
        type: 'test-db',
        apiVersion: 'v1',
      });
    });

    it('returns undefined when no legacy DataSourceSrv is registered', () => {
      setDataSourceSrv(undefined as unknown as DataSourceSrv);

      expect(getDataSourceRefSync('uid-alpha')).toBeUndefined();
      expect(logWarning).not.toHaveBeenCalled();
    });
  });

  describe('with a filled MT source', () => {
    beforeEach(async () => {
      useMtSource(() => Promise.resolve(mtSnapshot));
      await waitForDataSourceCacheFill();
    });

    it('resolves from the cache without the legacy DataSourceSrv', () => {
      expect(getDataSourceRefSync('uid-alpha')).toEqual({ uid: 'uid-alpha', type: 'test-db' });
      expect(getDataSourceRefSync(null)).toEqual({ uid: 'uid-bravo', type: 'default-db' });
      expect(legacyGetInstanceSettings).not.toHaveBeenCalled();
      expect(logWarning).not.toHaveBeenCalled();
    });
  });
});

describe('waitForDataSourceCacheFill', () => {
  it('resolves at once with the boot source', async () => {
    await expect(waitForDataSourceCacheFill()).resolves.toBeUndefined();
  });

  it('resolves once the MT fill has finished, after which sync lookups hit', async () => {
    const list = deferred<DataSourceListSnapshot>();
    useMtSource(() => list.promise);

    const waiting = waitForDataSourceCacheFill();
    list.resolve(mtSnapshot);
    await waiting;

    expect(getDataSourceRefSync('uid-alpha')).toEqual({ uid: 'uid-alpha', type: 'test-db' });
    expect(legacyGetInstanceSettings).not.toHaveBeenCalled();
  });

  it('resolves when the fill fails', async () => {
    useMtSource(() => Promise.reject(new Error('boom')));

    await expect(waitForDataSourceCacheFill()).resolves.toBeUndefined();
  });

  it('resolves when there is no user session', async () => {
    useMtSource(() => Promise.reject(new NoUserSessionError()));

    await expect(waitForDataSourceCacheFill()).resolves.toBeUndefined();
  });
});
