import { type DataSourceApi, type DataSourceInstanceListItem, type DataSourceInstanceSettings } from '@grafana/data';

import { setBackendSrv } from '../backendSrv';
import { type DataSourceSrv, setDataSourceSrv } from '../dataSourceSrv';
import { setLogger } from '../logging/registry';
import { setTemplateSrv, type TemplateSrv } from '../templateSrv';

import { getDataSourceCacheGeneration, subscribeToDataSourceCache } from './cacheGeneration';
import {
  FALLBACK_TO_LEGACY_LIST_WARNING,
  FALLBACK_TO_LEGACY_SETTINGS_WARNING,
  NUMERIC_ID_REF_WARNING,
} from './constants';
import { setExpressionDataSourceInstance } from './expressionDs';
import {
  _resetForTests,
  getDataSourceInstanceList,
  getDataSourceInstanceSettings,
  getDefaultDataSourceInstanceListItem,
  hasDataSourceInstance,
  initDataSourceInstanceSettings,
  reloadDataSourceInstanceSettings,
  setDataSourceInstanceSettings,
  syncDataSourceInstanceSettings,
  upsertRuntimeDataSourceInstanceSettings,
} from './settings';

// The expression singleton retains its full instance settings as a public
// field; the runtime APIs read settings off the registered instance.
function expressionInstance(settings: DataSourceInstanceSettings): DataSourceApi {
  return { instanceSettings: settings } as unknown as DataSourceApi;
}

function ds(overrides: Partial<DataSourceInstanceSettings>): DataSourceInstanceSettings {
  return {
    id: 1,
    uid: 'uid',
    name: 'name',
    type: 'test-db',
    access: 'direct',
    jsonData: {},
    readOnly: false,
    meta: {
      id: 'test-db',
      name: 'Test DB',
      type: 'datasource',
      module: '',
      baseUrl: '',
      info: {
        author: { name: '' },
        description: '',
        links: [],
        logos: { small: '', large: '' },
        screenshots: [],
        updated: '',
        version: '',
      },
      metrics: true,
    },
    ...overrides,
  } as DataSourceInstanceSettings;
}

const fixtures: Record<string, DataSourceInstanceSettings> = {
  Alpha: ds({ id: 1, uid: 'uid-alpha', name: 'Alpha', type: 'test-db' }),
  Bravo: ds({
    id: 2,
    uid: 'uid-bravo',
    name: 'Bravo',
    type: 'test-db',
    isDefault: true,
  }),
  Charlie: ds({
    id: 3,
    uid: 'uid-charlie',
    name: 'Charlie',
    type: 'test-db',
    meta: { ...ds({}).meta, id: 'charlie', metrics: false, tracing: true },
  }),
  '-- Grafana --': ds({
    id: 4,
    uid: '-- Grafana --',
    name: '-- Grafana --',
    type: 'grafana',
    meta: { ...ds({}).meta, id: 'grafana', metrics: true },
  }),
  '-- Mixed --': ds({
    id: 5,
    uid: '-- Mixed --',
    name: '-- Mixed --',
    type: 'mixed',
    meta: { ...ds({}).meta, id: 'mixed', metrics: true },
  }),
  '-- Dashboard --': ds({
    id: 6,
    uid: '-- Dashboard --',
    name: '-- Dashboard --',
    type: 'dashboard',
    meta: { ...ds({}).meta, id: 'dashboard', metrics: true },
  }),
  Expression: ds({
    id: 0,
    uid: '__expr__',
    name: 'Expression',
    type: '__expr__',
    meta: { ...ds({}).meta, id: '__expr__', metrics: false },
  }),
};

const templateSrv: TemplateSrv = {
  getVariables: () => [],
  replace: (value?: string) => {
    if (value === '${myds}') {
      return 'Alpha';
    }
    if (value === '${missing}') {
      return 'Nonexistent';
    }
    // Charlie's numeric id. Reachable only through the id map: '3' is neither a uid nor a name.
    if (value === '${dsById}') {
      return '3';
    }
    return value ?? '';
  },
  containsTemplate: () => false,
  updateTimeRange: () => {},
  getVariableName: () => undefined,
} as unknown as TemplateSrv;

const backendGet = jest.fn();
const logWarning = jest.fn();

beforeAll(() => {
  setTemplateSrv(templateSrv);
  setBackendSrv({
    get: backendGet,
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
  } as any);
});

beforeEach(() => {
  _resetForTests();
  backendGet.mockReset();
  logWarning.mockClear();
  setLogger('grafana/runtime.plugins.datasource', {
    logDebug: jest.fn(),
    logError: jest.fn(),
    logInfo: jest.fn(),
    logMeasurement: jest.fn(),
    logWarning,
  });
  // No legacy srv by default — reloadDataSourceInstanceSettings() should use the fetch path.
  setDataSourceSrv(undefined as unknown as DataSourceSrv);
});

describe('instanceSettings', () => {
  describe('getDataSourceInstanceSettings', () => {
    it('returns the cached value for a known uid without fetching', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const result = await getDataSourceInstanceSettings('uid-alpha');
      expect(result?.name).toBe('Alpha');
      expect(backendGet).not.toHaveBeenCalled();
    });

    it('returns the cached value for a known name', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const result = await getDataSourceInstanceSettings('Charlie');
      expect(result?.uid).toBe('uid-charlie');
    });

    it('falls back to the default when ref is null', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const result = await getDataSourceInstanceSettings(null);
      expect(result?.name).toBe('Bravo');
    });

    it('falls back to the default when ref is undefined', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const result = await getDataSourceInstanceSettings(undefined);
      expect(result?.name).toBe('Bravo');
    });

    it('falls back to -- Grafana -- when no instance is the org default', async () => {
      initDataSourceInstanceSettings(fixtures, '-- Grafana --');
      const result = await getDataSourceInstanceSettings(null);
      expect(result?.name).toBe('-- Grafana --');
    });

    it('interpolates template variable refs and preserves the raw ref', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const result = await getDataSourceInstanceSettings('${myds}');
      expect(result?.uid).toBe('${myds}');
      expect(result?.rawRef).toEqual({ type: 'test-db', uid: 'uid-alpha' });
    });

    it('returns undefined when cache has not been initialized', async () => {
      const result = await getDataSourceInstanceSettings('uid-alpha');
      expect(result).toBeUndefined();
      expect(backendGet).not.toHaveBeenCalled();
    });

    it('resolves expression references by uid, name, and legacy id', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      setExpressionDataSourceInstance(expressionInstance(fixtures.Expression));
      const byUid = await getDataSourceInstanceSettings('__expr__');
      const byName = await getDataSourceInstanceSettings('Expression');
      const byLegacyId = await getDataSourceInstanceSettings('-100');

      expect(byUid?.uid).toBe('__expr__');
      expect(byName?.uid).toBe('__expr__');
      expect(byLegacyId?.uid).toBe('__expr__');
    });

    it('resolves a DataSourceRef with type but no uid to a matching datasource', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const result = await getDataSourceInstanceSettings({ type: 'test-db' });
      expect(result).toBeDefined();
      expect(result?.type).toBe('test-db');
      // Prefers the default datasource of that type.
      expect(result?.isDefault).toBe(true);
    });

    it('falls back to the first datasource when type matches but none is default', async () => {
      const noDefault: Record<string, DataSourceInstanceSettings> = {
        Alpha: ds({ id: 1, uid: 'uid-alpha', name: 'Alpha', type: 'test-db' }),
        Charlie: ds({ id: 3, uid: 'uid-charlie', name: 'Charlie', type: 'test-db' }),
      };
      initDataSourceInstanceSettings(noDefault, 'Alpha');
      const result = await getDataSourceInstanceSettings({ type: 'test-db' });
      expect(result).toBeDefined();
      expect(result?.type).toBe('test-db');
    });

    it('resolves a type-only DataSourceRef to an instance of the type when -- Grafana -- is the default', async () => {
      const grafana = fixtures['-- Grafana --'];
      initDataSourceInstanceSettings(
        {
          ...fixtures,
          Bravo: { ...fixtures.Bravo, isDefault: false },
          '-- Grafana --': { ...grafana, meta: { ...grafana.meta, builtIn: true } },
        },
        '-- Grafana --'
      );

      const result = await getDataSourceInstanceSettings({ type: 'test-db' });

      expect(result?.uid).toBe('uid-alpha');
    });

    it('returns a result for a type-only DataSourceRef even when no exact match exists', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const result = await getDataSourceInstanceSettings({ type: 'nonexistent' });
      // Matching legacy DatasourceSrv: findByType delegates to applyFilters
      // which always appends Grafana DS, so a non-matching type still resolves.
      expect(result).toBeDefined();
    });

    it('resolves by numeric id as a string fallback', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const result = await getDataSourceInstanceSettings('3');
      expect(result?.name).toBe('Charlie');
    });

    it('resolves a template variable that interpolates to a numeric datasource id', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const result = await getDataSourceInstanceSettings('${dsById}');

      expect(result?.rawRef).toEqual({ type: 'test-db', uid: 'uid-charlie' });
      expect(result?.name).toBe('${dsById}');
      expect(result?.uid).toBe('${dsById}');
    });

    it('returns undefined when a template variable resolves to a missing datasource', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const result = await getDataSourceInstanceSettings('${missing}');
      expect(result).toBeUndefined();
    });

    // Scenarios the legacy DatasourceSrv.getInstanceSettings handles that weren't covered above.
    describe('the "default" keyword and DataSourceRef objects', () => {
      it('resolves the literal string "default" to the configured default datasource', async () => {
        initDataSourceInstanceSettings(fixtures, 'Bravo');
        const result = await getDataSourceInstanceSettings('default');
        expect(result?.name).toBe('Bravo');
      });

      it('resolves a DataSourceRef object by uid', async () => {
        initDataSourceInstanceSettings(fixtures, 'Bravo');
        const result = await getDataSourceInstanceSettings({ uid: 'uid-alpha' });
        expect(result?.name).toBe('Alpha');
      });

      it('prefers uid over type when a DataSourceRef has both', async () => {
        initDataSourceInstanceSettings(fixtures, 'Bravo');
        const result = await getDataSourceInstanceSettings({ uid: 'uid-charlie', type: 'test-db' });
        expect(result?.uid).toBe('uid-charlie');
      });
    });

    describe('expression references in object form', () => {
      it('resolves a DataSourceRef with the new expression type (__expr__)', async () => {
        initDataSourceInstanceSettings(fixtures, 'Bravo');
        setExpressionDataSourceInstance(expressionInstance(fixtures.Expression));
        const result = await getDataSourceInstanceSettings({ type: '__expr__' });
        expect(result?.uid).toBe('__expr__');
      });

      it('resolves a DataSourceRef with the legacy expression type (-100)', async () => {
        initDataSourceInstanceSettings(fixtures, 'Bravo');
        setExpressionDataSourceInstance(expressionInstance(fixtures.Expression));
        const result = await getDataSourceInstanceSettings({ type: '-100' });
        expect(result?.uid).toBe('__expr__');
      });

      it('resolves a DataSourceRef with the expression uid but no type', async () => {
        initDataSourceInstanceSettings(fixtures, 'Bravo');
        setExpressionDataSourceInstance(expressionInstance(fixtures.Expression));
        const result = await getDataSourceInstanceSettings({ uid: '__expr__' });
        expect(result?.uid).toBe('__expr__');
      });
    });

    describe('template variables', () => {
      it('resolves a variable that interpolates to "default"', async () => {
        setTemplateSrv({
          ...templateSrv,
          replace: (value?: string) => (value === '${dsVar}' ? 'default' : (value ?? '')),
        } as unknown as TemplateSrv);
        initDataSourceInstanceSettings(fixtures, 'Bravo');

        const result = await getDataSourceInstanceSettings('${dsVar}');
        expect(result?.uid).toBe('${dsVar}');
        expect(result?.isDefault).toBe(false);
        expect(result?.rawRef).toEqual({ type: 'test-db', uid: 'uid-bravo' });

        setTemplateSrv(templateSrv);
      });

      it('uses the first value of a multi-value variable', async () => {
        // The interpolation callback (3rd arg to replace) collapses an array to its
        // first element; drive replace through that callback to mirror production.
        setTemplateSrv({
          ...templateSrv,
          replace: (value: string, _scopedVars: unknown, format: (v: unknown) => unknown) =>
            value === '${multi}' ? String(format(['Alpha', 'Bravo'])) : value,
        } as unknown as TemplateSrv);
        initDataSourceInstanceSettings(fixtures, 'Bravo');

        const result = await getDataSourceInstanceSettings('${multi}');
        expect(result?.rawRef).toEqual({ type: 'test-db', uid: 'uid-alpha' });

        setTemplateSrv(templateSrv);
      });

      it('resolves a name that contains $ but is not a variable through the plain lookup', async () => {
        // The shared templateSrv mock returns unknown values unchanged, so
        // interpolation is a no-op and the lookup must fall through. The variable
        // wrapper would carry the ref string as uid and a rawRef; the genuine
        // settings carry neither.
        const dollar = ds({ id: 9, uid: 'uid-dollar', name: 'cost$db' });
        initDataSourceInstanceSettings({ ...fixtures, [dollar.name]: dollar }, 'Bravo');

        const result = await getDataSourceInstanceSettings('cost$db');
        expect(result?.uid).toBe('uid-dollar');
        expect(result?.rawRef).toBeUndefined();
      });

      it('interpolates a variable that is not at the start of the ref', async () => {
        setTemplateSrv({
          ...templateSrv,
          replace: (value?: string) => (value === 'logs-${stage}-loki' ? 'Alpha' : (value ?? '')),
        } as unknown as TemplateSrv);
        initDataSourceInstanceSettings(fixtures, 'Bravo');

        const result = await getDataSourceInstanceSettings('logs-${stage}-loki');
        expect(result?.uid).toBe('logs-${stage}-loki');
        expect(result?.rawRef).toEqual({ type: 'test-db', uid: 'uid-alpha' });

        setTemplateSrv(templateSrv);
      });

      it('returns the genuine settings for a name with embedded variable syntax that matches exactly', async () => {
        const literal = ds({ id: 9, uid: 'uid-literal', name: 'logs-${stage}-loki' });
        setTemplateSrv({
          ...templateSrv,
          replace: (value?: string) => value?.replace('${stage}', 'prod') ?? '',
        } as unknown as TemplateSrv);
        initDataSourceInstanceSettings({ ...fixtures, [literal.name]: literal }, 'Bravo');

        const result = await getDataSourceInstanceSettings('logs-${stage}-loki');
        expect(result?.uid).toBe('uid-literal');
        expect(result?.rawRef).toBeUndefined();

        setTemplateSrv(templateSrv);
      });

      it('forwards scopedVars to the template service', async () => {
        const replace = jest.fn().mockReturnValue('Alpha');
        setTemplateSrv({ ...templateSrv, replace } as unknown as TemplateSrv);
        initDataSourceInstanceSettings(fixtures, 'Bravo');

        const scopedVars = { foo: { text: 'x', value: 1 } };
        await getDataSourceInstanceSettings('${withScope}', scopedVars);

        expect(replace).toHaveBeenCalledWith('${withScope}', scopedVars, expect.any(Function));

        setTemplateSrv(templateSrv);
      });
    });
  });

  describe('getDataSourceInstanceList', () => {
    it('returns an array of list items', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const items = await getDataSourceInstanceList();
      expect(Array.isArray(items)).toBe(true);
    });

    it('filters out built-in grafana / mixed / dashboard by default', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const items = await getDataSourceInstanceList();
      const names = items.map((x) => x.name);
      expect(names).not.toContain('-- Mixed --');
      expect(names).not.toContain('-- Dashboard --');
      expect(names).toContain('Alpha');
      expect(names).toContain('Bravo');
    });

    it('honours the `mixed` filter', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const items = await getDataSourceInstanceList({ mixed: true });
      expect(items.some((x) => x.name === '-- Mixed --')).toBe(true);
    });

    it('honours the `tracing` filter and excludes metrics-only sources', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const items = await getDataSourceInstanceList({ tracing: true });
      const names = items.map((x) => x.name);
      expect(names).toEqual(['Charlie']);
    });

    it('honours the `metrics` filter', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const items = await getDataSourceInstanceList({ metrics: true });
      const names = items.map((x) => x.name);
      expect(names).toContain('Alpha');
      expect(names).not.toContain('Charlie');
    });

    it('honours the `logs` filter', async () => {
      const withLogs: Record<string, DataSourceInstanceSettings> = {
        Loki: ds({
          id: 10,
          uid: 'uid-loki',
          name: 'Loki',
          type: 'loki',
          meta: { ...ds({}).meta, id: 'loki', metrics: false, logs: true },
        }),
        Alpha: fixtures.Alpha,
      };
      initDataSourceInstanceSettings(withLogs, 'Alpha');
      const items = await getDataSourceInstanceList({ logs: true });
      const names = items.map((x) => x.name);
      expect(names).toContain('Loki');
      expect(names).not.toContain('Alpha');
    });

    it('honours the `annotations` filter', async () => {
      const withAnnotations: Record<string, DataSourceInstanceSettings> = {
        Annotator: ds({
          id: 10,
          uid: 'uid-annotator',
          name: 'Annotator',
          type: 'annotator',
          meta: { ...ds({}).meta, id: 'annotator', metrics: false, annotations: true },
        }),
        Alpha: fixtures.Alpha,
      };
      initDataSourceInstanceSettings(withAnnotations, 'Alpha');
      const items = await getDataSourceInstanceList({ annotations: true });
      const names = items.map((x) => x.name);
      expect(names).toContain('Annotator');
      expect(names).not.toContain('Alpha');
    });

    it('honours the `alerting` filter', async () => {
      const withAlerting: Record<string, DataSourceInstanceSettings> = {
        Alerter: ds({
          id: 10,
          uid: 'uid-alerter',
          name: 'Alerter',
          type: 'alerter',
          meta: { ...ds({}).meta, id: 'alerter', metrics: false, alerting: true },
        }),
        Alpha: fixtures.Alpha,
      };
      initDataSourceInstanceSettings(withAlerting, 'Alpha');
      const items = await getDataSourceInstanceList({ alerting: true });
      const names = items.map((x) => x.name);
      expect(names).toContain('Alerter');
      expect(names).not.toContain('Alpha');
    });

    it('honours the `type` filter with a string', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const items = await getDataSourceInstanceList({ type: 'test-db' });
      // Grafana DS is always appended, so filter the base items.
      const baseItems = items.filter((x) => x.meta.id !== 'grafana');
      expect(baseItems.every((x) => x.type === 'test-db')).toBe(true);
      expect(baseItems.length).toBeGreaterThan(0);
    });

    it('honours the `type` filter with an array', async () => {
      const mixed: Record<string, DataSourceInstanceSettings> = {
        Prom: ds({
          id: 10,
          uid: 'uid-prom',
          name: 'Prom',
          type: 'prometheus',
          meta: { ...ds({}).meta, id: 'prometheus', metrics: true },
        }),
        Alpha: fixtures.Alpha,
      };
      initDataSourceInstanceSettings(mixed, 'Alpha');
      const items = await getDataSourceInstanceList({ type: ['prometheus', 'test-db'] });
      expect(items.length).toBe(2);
    });

    it('honours a custom `filter` function', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const items = await getDataSourceInstanceList({ filter: (x) => x.name === 'Alpha' });
      const names = items.map((x) => x.name);
      expect(names).toEqual(['Alpha']);
    });

    it('does not apply the custom `filter` to -- Mixed -- or -- Dashboard -- (matching legacy getList semantics)', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      // A filter that would exclude built-ins if applied universally.
      const items = await getDataSourceInstanceList({
        mixed: true,
        dashboard: true,
        filter: (x) => !x.name.startsWith('--'),
      });
      const names = items.map((x) => x.name);
      expect(names).toContain('-- Mixed --');
      expect(names).toContain('-- Dashboard --');
      expect(names).not.toContain('-- Grafana --');
    });

    it('excludes datasources with no capabilities unless `all` is set', async () => {
      const noCapability: Record<string, DataSourceInstanceSettings> = {
        NoOp: ds({
          id: 10,
          uid: 'uid-noop',
          name: 'NoOp',
          type: 'noop',
          meta: {
            ...ds({}).meta,
            id: 'noop',
            metrics: false,
            annotations: false,
            tracing: false,
            logs: false,
            alerting: false,
          },
        }),
        Alpha: fixtures.Alpha,
      };
      initDataSourceInstanceSettings(noCapability, 'Alpha');

      const withoutAll = await getDataSourceInstanceList();
      expect(withoutAll.map((x) => x.name)).not.toContain('NoOp');

      const withAll = await getDataSourceInstanceList({ all: true });
      expect(withAll.map((x) => x.name)).toContain('NoOp');
    });

    it('honours the `dashboard` filter', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const items = await getDataSourceInstanceList({ dashboard: true });
      expect(items.some((x) => x.name === '-- Dashboard --')).toBe(true);
    });

    it('includes Grafana DS by default but excludes it when tracing filter is set', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');

      const defaultItems = await getDataSourceInstanceList();
      expect(defaultItems.some((x) => x.name === '-- Grafana --')).toBe(true);

      const tracingItems = await getDataSourceInstanceList({ tracing: true });
      expect(tracingItems.some((x) => x.name === '-- Grafana --')).toBe(false);
    });

    it('does not add built-in datasources when alerting filter is set', async () => {
      const withAlerting: Record<string, DataSourceInstanceSettings> = {
        ...fixtures,
        Alerter: ds({
          id: 10,
          uid: 'uid-alerter',
          name: 'Alerter',
          type: 'alerter',
          meta: { ...ds({}).meta, id: 'alerter', metrics: false, alerting: true },
        }),
      };
      initDataSourceInstanceSettings(withAlerting, 'Bravo');
      const items = await getDataSourceInstanceList({ alerting: true, mixed: true });
      expect(items.some((x) => x.name === '-- Mixed --')).toBe(false);
      expect(items.some((x) => x.name === '-- Grafana --')).toBe(false);
    });

    it('does not include runtime datasources in list results', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      upsertRuntimeDataSourceInstanceSettings(ds({ uid: 'runtime-ds', name: 'Runtime', type: 'runtime' }));

      const items = await getDataSourceInstanceList({ all: true });
      expect(items.some((x) => x.uid === 'runtime-ds')).toBe(false);
    });

    it('injects datasource variables when `variables` filter is set', async () => {
      setTemplateSrv({
        ...templateSrv,
        getVariables: () => [{ type: 'datasource', name: 'dsVar', current: { value: 'uid-alpha' } }],
      } as unknown as TemplateSrv);

      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const items = await getDataSourceInstanceList({ variables: true });
      const names = items.map((x) => x.name);
      expect(names).toContain('${dsVar}');

      // Restore original templateSrv
      setTemplateSrv(templateSrv);
    });

    it('sorts items by name case-insensitively, regardless of insertion order', async () => {
      const unordered: Record<string, DataSourceInstanceSettings> = {
        zulu: ds({ id: 30, uid: 'uid-zulu', name: 'zulu' }),
        Charlie: ds({ id: 31, uid: 'uid-charlie', name: 'Charlie' }),
        alpha: ds({ id: 32, uid: 'uid-alpha', name: 'alpha' }),
        Bravo: ds({ id: 33, uid: 'uid-bravo', name: 'Bravo' }),
      };
      initDataSourceInstanceSettings(unordered, 'Bravo');

      const items = await getDataSourceInstanceList();

      expect(items.map((x) => x.name)).toEqual(['alpha', 'Bravo', 'Charlie', 'zulu']);
    });

    it('appends built-in datasources after the sorted items', async () => {
      const unordered: Record<string, DataSourceInstanceSettings> = {
        '-- Grafana --': fixtures['-- Grafana --'],
        '-- Dashboard --': fixtures['-- Dashboard --'],
        '-- Mixed --': fixtures['-- Mixed --'],
        Zulu: ds({ id: 30, uid: 'uid-zulu', name: 'Zulu' }),
        Alpha: ds({ id: 31, uid: 'uid-alpha', name: 'Alpha' }),
      };
      initDataSourceInstanceSettings(unordered, 'Alpha');

      const items = await getDataSourceInstanceList({ mixed: true, dashboard: true });

      expect(items.map((x) => x.name)).toEqual(['Alpha', 'Zulu', '-- Mixed --', '-- Dashboard --', '-- Grafana --']);
    });

    describe('pluginId and type matching', () => {
      it('matches pluginId via meta.aliasIDs', async () => {
        const withAlias: Record<string, DataSourceInstanceSettings> = {
          CloudWatch: ds({
            id: 20,
            uid: 'uid-cw',
            name: 'CloudWatch',
            type: 'cloudwatch',
            meta: { ...ds({}).meta, id: 'cloudwatch', aliasIDs: ['aws-cloudwatch'], metrics: true },
          }),
          Alpha: fixtures.Alpha,
        };
        initDataSourceInstanceSettings(withAlias, 'Alpha');
        const items = await getDataSourceInstanceList({ pluginId: 'aws-cloudwatch' });
        // pluginId filter suppresses the always-appended built-ins, so only the match remains.
        expect(items.map((x) => x.name)).toEqual(['CloudWatch']);
      });

      it('matches the type filter via meta.aliasIDs', async () => {
        const withAlias: Record<string, DataSourceInstanceSettings> = {
          Real: ds({
            id: 21,
            uid: 'uid-real',
            name: 'Real',
            type: 'real-type',
            meta: { ...ds({}).meta, id: 'real', aliasIDs: ['legacy-type'], metrics: true },
          }),
          Alpha: fixtures.Alpha,
        };
        initDataSourceInstanceSettings(withAlias, 'Alpha');
        const items = await getDataSourceInstanceList({ type: 'legacy-type' });
        expect(items.some((x) => x.name === 'Real')).toBe(true);
        expect(items.some((x) => x.name === 'Alpha')).toBe(false);
      });

      it('does not append built-in datasources when pluginId is set', async () => {
        initDataSourceInstanceSettings(fixtures, 'Bravo');
        const items = await getDataSourceInstanceList({ pluginId: 'test-db', mixed: true, dashboard: true });
        const names = items.map((x) => x.name);
        expect(names).not.toContain('-- Mixed --');
        expect(names).not.toContain('-- Dashboard --');
        expect(names).not.toContain('-- Grafana --');
      });
    });

    describe('datasource variable injection', () => {
      it('uses the first value of a multi-value datasource variable', async () => {
        setTemplateSrv({
          ...templateSrv,
          getVariables: () => [{ type: 'datasource', name: 'dsVar', current: { value: ['uid-alpha', 'uid-bravo'] } }],
        } as unknown as TemplateSrv);
        initDataSourceInstanceSettings(fixtures, 'Bravo');

        const items = await getDataSourceInstanceList({ variables: true });
        const injected = items.find((x) => x.name === '${dsVar}');
        // The first value (uid-alpha) resolves to Alpha.
        expect(injected?.type).toBeDefined();
        expect(injected?.type).toBe('test-db');

        setTemplateSrv(templateSrv);
      });

      it('resolves a datasource variable whose value is "default"', async () => {
        setTemplateSrv({
          ...templateSrv,
          getVariables: () => [{ type: 'datasource', name: 'dsVar', current: { value: 'default' } }],
        } as unknown as TemplateSrv);
        initDataSourceInstanceSettings(fixtures, 'Bravo');

        const items = await getDataSourceInstanceList({ variables: true });
        const injected = items.find((x) => x.name === '${dsVar}');
        // 'default' maps to the configured default datasource (Bravo).
        expect(injected).toBeDefined();
        expect(injected?.uid).toBe('${dsVar}');
        expect(injected?.type).toBe('test-db');

        setTemplateSrv(templateSrv);
      });

      it.each([
        { current: '$__all', options: ['uid-loki', 'uid-alpha'], type: 'loki' },
        { current: ['$__all'], options: ['$__all', 'uid-loki', 'uid-alpha'], type: 'loki' },
        { current: '$__all', options: ['default', 'uid-loki'], type: 'test-db' },
      ])('uses the first option when the value is $current and the options are $options', async (testCase) => {
        setTemplateSrv({
          ...templateSrv,
          getVariables: () => [
            {
              type: 'datasource',
              name: 'dsVar',
              current: { value: testCase.current },
              options: testCase.options.map((value) => ({ value, text: value, selected: false })),
            },
          ],
        } as unknown as TemplateSrv);
        const loki = ds({ id: 40, uid: 'uid-loki', name: 'Loki', type: 'loki' });
        initDataSourceInstanceSettings({ ...fixtures, Loki: loki }, 'Bravo');

        try {
          const items = await getDataSourceInstanceList({ variables: true });
          expect(items.find((x) => x.uid === '${dsVar}')?.type).toBe(testCase.type);
        } finally {
          setTemplateSrv(templateSrv);
        }
      });

      it.each([
        { allValue: 'uid-loki', type: 'loki' },
        { allValue: '.*', type: undefined },
      ])('resolves All to the custom All value $allValue', async ({ allValue, type }) => {
        setTemplateSrv({
          ...templateSrv,
          getVariables: () => [
            {
              type: 'datasource',
              name: 'dsVar',
              allValue,
              current: { value: '$__all' },
              options: [{ value: 'uid-alpha', text: 'Alpha', selected: false }],
            },
          ],
        } as unknown as TemplateSrv);
        const loki = ds({ id: 40, uid: 'uid-loki', name: 'Loki', type: 'loki' });
        initDataSourceInstanceSettings({ ...fixtures, Loki: loki }, 'Bravo');

        try {
          const items = await getDataSourceInstanceList({ variables: true });
          expect(items.find((x) => x.uid === '${dsVar}')?.type).toBe(type);
        } finally {
          setTemplateSrv(templateSrv);
        }
      });
    });
  });

  describe('getDefaultDataSourceInstanceListItem', () => {
    function listItem(overrides: Partial<DataSourceInstanceListItem>): DataSourceInstanceListItem {
      return { uid: 'uid', type: 'test-db', name: 'name', meta: ds({}).meta, ...overrides };
    }

    it('returns the item whose instance settings are flagged as default', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const items = [listItem({ uid: 'uid-alpha', name: 'Alpha' }), listItem({ uid: 'uid-bravo', name: 'Bravo' })];

      expect((await getDefaultDataSourceInstanceListItem(items))?.name).toBe('Bravo');
    });

    it('returns undefined when no item is flagged', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const items = [listItem({ uid: 'uid-alpha', name: 'Alpha' }), listItem({ uid: 'uid-charlie', name: 'Charlie' })];

      expect(await getDefaultDataSourceInstanceListItem(items)).toBeUndefined();
    });

    it('returns the configured default even when its settings do not carry the flag', async () => {
      initDataSourceInstanceSettings({ ...fixtures, Bravo: { ...fixtures.Bravo, isDefault: false } }, 'Bravo');
      const items = [listItem({ uid: 'uid-alpha', name: 'Alpha' }), listItem({ uid: 'uid-bravo', name: 'Bravo' })];

      expect((await getDefaultDataSourceInstanceListItem(items))?.name).toBe('Bravo');
    });

    it('ignores a flag on an instance that is not the configured default', async () => {
      initDataSourceInstanceSettings({ ...fixtures, Charlie: { ...fixtures.Charlie, isDefault: true } }, 'Bravo');
      const items = [listItem({ uid: 'uid-charlie', name: 'Charlie' }), listItem({ uid: 'uid-bravo', name: 'Bravo' })];

      expect((await getDefaultDataSourceInstanceListItem(items))?.name).toBe('Bravo');
    });

    it('returns undefined when the default ref falls back to a built-in', async () => {
      const grafana = { ...fixtures['-- Grafana --'], meta: { ...fixtures['-- Grafana --'].meta, builtIn: true } };
      initDataSourceInstanceSettings(
        { ...fixtures, Bravo: { ...fixtures.Bravo, isDefault: false }, '-- Grafana --': grafana },
        '-- Grafana --'
      );

      const items = await getDataSourceInstanceList({ all: true });

      expect(items.map((item) => item.name)).toContain('-- Grafana --');
      expect(await getDefaultDataSourceInstanceListItem(items)).toBeUndefined();
    });

    it('returns undefined for an item whose uid is not a known instance', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');

      expect(await getDefaultDataSourceInstanceListItem([listItem({ uid: 'uid-unknown' })])).toBeUndefined();
    });

    it('does not report the list items as carrying the default flag', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');

      const items = await getDataSourceInstanceList();

      expect(items.every((item) => !('isDefault' in item))).toBe(true);
    });

    it('returns undefined for an empty list', async () => {
      expect(await getDefaultDataSourceInstanceListItem([])).toBeUndefined();
    });

    it('resolves the org default from an unfiltered list', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');

      const items = await getDataSourceInstanceList();

      expect((await getDefaultDataSourceInstanceListItem(items))?.name).toBe('Bravo');
    });

    it('returns undefined when the instance carrying the org default is filtered out', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');

      // Only Charlie is a tracing source, so the flagged Bravo is not part of the list.
      const items = await getDataSourceInstanceList({ tracing: true });

      expect(items.map((x) => x.name)).toEqual(['Charlie']);
      expect(await getDefaultDataSourceInstanceListItem(items)).toBeUndefined();
    });

    it('never returns an appended built-in', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');

      const items = await getDataSourceInstanceList({ type: 'nonexistent', all: true, mixed: true, dashboard: true });

      expect(items.map((x) => x.name)).toEqual(['-- Mixed --', '-- Dashboard --', '-- Grafana --']);
      expect(await getDefaultDataSourceInstanceListItem(items)).toBeUndefined();
    });

    it('finds the flagged instance in a list that also carries built-ins', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');

      const items = await getDataSourceInstanceList({ type: 'test-db', all: true, mixed: true });

      expect((await getDefaultDataSourceInstanceListItem(items))?.name).toBe('Bravo');
    });
  });

  describe('hasDataSourceInstance', () => {
    it('returns true when at least one instance of the type exists', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      expect(await hasDataSourceInstance('test-db')).toBe(true);
    });

    it('returns false for an unknown type (the appended -- Grafana -- does not count)', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      expect(await hasDataSourceInstance('nonexistent')).toBe(false);
    });

    it('returns true for a capability-less type (all: true)', async () => {
      const noCapability: Record<string, DataSourceInstanceSettings> = {
        NoOp: ds({
          id: 10,
          uid: 'uid-noop',
          name: 'NoOp',
          type: 'noop',
          meta: {
            ...ds({}).meta,
            id: 'noop',
            metrics: false,
            annotations: false,
            tracing: false,
            logs: false,
            alerting: false,
          },
        }),
      };
      initDataSourceInstanceSettings(noCapability, 'NoOp');
      expect(await hasDataSourceInstance('noop')).toBe(true);
    });

    it('resolves the type via meta.aliasIDs', async () => {
      const withAlias: Record<string, DataSourceInstanceSettings> = {
        Real: ds({
          id: 21,
          uid: 'uid-real',
          name: 'Real',
          type: 'real-type',
          meta: { ...ds({}).meta, id: 'real', aliasIDs: ['legacy-type'], metrics: true },
        }),
      };
      initDataSourceInstanceSettings(withAlias, 'Real');
      expect(await hasDataSourceInstance('legacy-type')).toBe(true);
    });
  });

  describe('reload', () => {
    it('invalidates the cache and refetches', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      backendGet.mockResolvedValue({
        datasources: { Alpha: fixtures.Alpha },
        defaultDatasource: 'Alpha',
      });

      await reloadDataSourceInstanceSettings();

      expect(backendGet).toHaveBeenCalledWith('/api/frontend/settings');
      const result = await getDataSourceInstanceSettings(null);
      expect(result?.name).toBe('Alpha');
    });

    it('delegates to DataSourceSrv.reload when a legacy srv is registered, without fetching directly', async () => {
      const reload = jest.fn();
      setDataSourceSrv({ reload } as unknown as DataSourceSrv);

      await reloadDataSourceInstanceSettings();

      expect(reload).toHaveBeenCalledTimes(1);
      expect(backendGet).not.toHaveBeenCalled();
    });

    it('coalesces concurrent reloads into a single underlying reload', async () => {
      const reload = jest.fn().mockResolvedValue(undefined);
      setDataSourceSrv({ reload } as unknown as DataSourceSrv);

      // Both calls start before the first settles, so they share one in-flight reload.
      await Promise.all([reloadDataSourceInstanceSettings(), reloadDataSourceInstanceSettings()]);

      expect(reload).toHaveBeenCalledTimes(1);
    });

    it('starts a fresh reload once the previous one has settled', async () => {
      const reload = jest.fn().mockResolvedValue(undefined);
      setDataSourceSrv({ reload } as unknown as DataSourceSrv);

      await reloadDataSourceInstanceSettings();
      await reloadDataSourceInstanceSettings();

      expect(reload).toHaveBeenCalledTimes(2);
    });

    it('notifies subscribers once after a successful cache refresh', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const generationBeforeReload = getDataSourceCacheGeneration();
      const listener = jest.fn();
      const unsubscribe = subscribeToDataSourceCache(listener);
      backendGet.mockResolvedValue({
        datasources: { Alpha: fixtures.Alpha },
        defaultDatasource: 'Alpha',
      });

      await reloadDataSourceInstanceSettings();

      expect(getDataSourceCacheGeneration()).toBe(generationBeforeReload + 1);
      expect(listener).toHaveBeenCalledTimes(1);
      unsubscribe();
    });

    it('does not notify subscribers when the cache refresh fails', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const generationBeforeReload = getDataSourceCacheGeneration();
      const listener = jest.fn();
      const unsubscribe = subscribeToDataSourceCache(listener);
      backendGet.mockRejectedValue(new Error('reload failed'));

      await expect(reloadDataSourceInstanceSettings()).rejects.toThrow('reload failed');

      expect(getDataSourceCacheGeneration()).toBe(generationBeforeReload);
      expect(listener).not.toHaveBeenCalled();
      unsubscribe();
    });

    it('notifies subscribers once when concurrent reloads share a cache refresh', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const generationBeforeReload = getDataSourceCacheGeneration();
      const listener = jest.fn();
      const unsubscribe = subscribeToDataSourceCache(listener);
      let resolveBackend!: (value: { datasources: typeof fixtures; defaultDatasource: string }) => void;
      backendGet.mockReturnValue(
        new Promise((resolve) => {
          resolveBackend = resolve;
        })
      );

      const firstReload = reloadDataSourceInstanceSettings();
      const secondReload = reloadDataSourceInstanceSettings();
      resolveBackend({ datasources: fixtures, defaultDatasource: 'Bravo' });
      await Promise.all([firstReload, secondReload]);

      expect(getDataSourceCacheGeneration()).toBe(generationBeforeReload + 1);
      expect(listener).toHaveBeenCalledTimes(1);
      expect(backendGet).toHaveBeenCalledTimes(1);
      unsubscribe();
    });
  });

  describe('syncDataSourceInstanceSettings', () => {
    it('populates the cache from a prefetched payload without fetching', async () => {
      initDataSourceInstanceSettings({ Bravo: fixtures.Bravo }, 'Bravo');

      await syncDataSourceInstanceSettings({ datasources: { Alpha: fixtures.Alpha }, defaultDatasource: 'Alpha' });

      expect(backendGet).not.toHaveBeenCalled();
      const list = await getDataSourceInstanceList({ all: true });
      expect(list.map((x) => x.name)).toEqual(['Alpha']);
      expect((await getDataSourceInstanceSettings(null))?.name).toBe('Alpha');
    });

    it('preserves a built-in datasource and keeps it out of the list', async () => {
      setExpressionDataSourceInstance(expressionInstance(fixtures.Expression));
      initDataSourceInstanceSettings(fixtures, 'Bravo');

      // Sync a payload that does not include the expression datasource.
      await syncDataSourceInstanceSettings({ datasources: { Alpha: fixtures.Alpha }, defaultDatasource: 'Alpha' });

      expect((await getDataSourceInstanceSettings('__expr__'))?.uid).toBe('__expr__');
      const items = await getDataSourceInstanceList({ all: true });
      expect(items.some((x) => x.uid === '__expr__')).toBe(false);
    });

    it('preserves a runtime datasource', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      upsertRuntimeDataSourceInstanceSettings(ds({ uid: 'runtime-ds', name: 'Runtime', type: 'runtime' }));

      await syncDataSourceInstanceSettings({ datasources: { Alpha: fixtures.Alpha }, defaultDatasource: 'Alpha' });

      expect((await getDataSourceInstanceSettings('runtime-ds'))?.name).toBe('Runtime');
    });

    it('does not notify a subscriber after it unsubscribes', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const listener = jest.fn();
      const unsubscribe = subscribeToDataSourceCache(listener);
      unsubscribe();

      await syncDataSourceInstanceSettings({ datasources: { Alpha: fixtures.Alpha }, defaultDatasource: 'Alpha' });

      expect((await getDataSourceInstanceSettings(null))?.name).toBe('Alpha');
      expect(listener).not.toHaveBeenCalled();
    });
  });

  describe('setDataSourceInstanceSettings', () => {
    it('populates the cache so lookups by uid, name and id resolve', async () => {
      setDataSourceInstanceSettings(fixtures, 'Bravo');

      expect((await getDataSourceInstanceSettings('uid-alpha'))?.name).toBe('Alpha');
      expect((await getDataSourceInstanceSettings('Charlie'))?.uid).toBe('uid-charlie');
      expect((await getDataSourceInstanceSettings('3'))?.name).toBe('Charlie');
      expect((await getDataSourceInstanceSettings(null))?.name).toBe('Bravo');
      expect(backendGet).not.toHaveBeenCalled();
    });

    it('derives the default from isDefault when defaultDatasourceName is omitted', async () => {
      setDataSourceInstanceSettings(fixtures);
      expect((await getDataSourceInstanceSettings(null))?.name).toBe('Bravo');
    });

    it('leaves the default unset when omitted and nothing is flagged as default', async () => {
      setDataSourceInstanceSettings({ Alpha: fixtures.Alpha });
      expect(await getDataSourceInstanceSettings(null)).toBeUndefined();
    });

    it('fully resets prior state, including runtime and expression data sources', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      upsertRuntimeDataSourceInstanceSettings(ds({ uid: 'runtime-ds', name: 'Runtime', type: 'runtime' }));
      setExpressionDataSourceInstance(expressionInstance(fixtures.Expression));

      setDataSourceInstanceSettings({ Alpha: fixtures.Alpha }, 'Alpha');

      expect(await getDataSourceInstanceSettings('runtime-ds')).toBeUndefined();
      expect(await getDataSourceInstanceSettings('__expr__')).toBeUndefined();
      expect(await getDataSourceInstanceSettings('uid-bravo')).toBeUndefined();
      expect((await getDataSourceInstanceSettings('uid-alpha'))?.name).toBe('Alpha');
    });

    it('does not mutate the passed fixtures', async () => {
      // populateMaps normalizes a missing uid to the name; that must happen on a
      // clone, not on the caller's fixture object.
      const noUid = ds({ id: 7, name: 'NoUid', type: 'test-db' });
      // @ts-expect-error - simulating boot data entries without a uid
      noUid.uid = undefined;

      setDataSourceInstanceSettings({ NoUid: noUid }, 'NoUid');

      expect(noUid.uid).toBeUndefined();
      expect((await getDataSourceInstanceSettings('NoUid'))?.uid).toBe('NoUid');
    });

    describe('when process is under development', () => {
      let originalNodeEnv = process.env.NODE_ENV;
      beforeEach(() => {
        process.env.NODE_ENV = 'development';
      });

      afterEach(() => {
        process.env.NODE_ENV = originalNodeEnv;
      });

      it('setDataSourceInstanceSettings should throw', () => {
        expect(() => setDataSourceInstanceSettings(fixtures, 'Bravo')).toThrow(
          new Error('setDataSourceInstanceSettings() function can only be called from tests.')
        );
      });
    });
  });

  describe('setExpressionDataSourceInstance', () => {
    it('makes the expression datasource available by uid after init', async () => {
      setExpressionDataSourceInstance(expressionInstance(fixtures.Expression));
      initDataSourceInstanceSettings({}, '');
      const result = await getDataSourceInstanceSettings('__expr__');
      expect(result?.uid).toBe('__expr__');
    });

    it('resolves by name via isExpressionReference path', async () => {
      setExpressionDataSourceInstance(expressionInstance(fixtures.Expression));
      initDataSourceInstanceSettings({}, '');
      const result = await getDataSourceInstanceSettings('Expression');
      expect(result?.uid).toBe('__expr__');
    });

    it('resolves by legacy id -100 via isExpressionReference path', async () => {
      setExpressionDataSourceInstance(expressionInstance(fixtures.Expression));
      initDataSourceInstanceSettings({}, '');
      const result = await getDataSourceInstanceSettings('-100');
      expect(result?.uid).toBe('__expr__');
    });

    it('returns undefined for an expression ref when no instance is registered', async () => {
      initDataSourceInstanceSettings({}, '');
      const result = await getDataSourceInstanceSettings('__expr__');
      expect(result).toBeUndefined();
    });

    it('is not returned by getDataSourceInstanceList (matching legacy)', async () => {
      // The expression datasource lives only on the registered instance, never
      // in the name/uid maps the list is built from.
      const { Expression: _expr, ...withoutExpression } = fixtures;
      setExpressionDataSourceInstance(expressionInstance(fixtures.Expression));
      initDataSourceInstanceSettings(withoutExpression, 'Bravo');
      const items = await getDataSourceInstanceList({ all: true });
      expect(items.some((x) => x.uid === '__expr__')).toBe(false);
    });

    it('survives a cache repopulate via no-arg reload', async () => {
      setExpressionDataSourceInstance(expressionInstance(fixtures.Expression));
      initDataSourceInstanceSettings(fixtures, 'Bravo');

      // Reload with a payload that does not include the expression datasource.
      backendGet.mockResolvedValue({ datasources: { Alpha: fixtures.Alpha }, defaultDatasource: 'Alpha' });
      await reloadDataSourceInstanceSettings();

      const result = await getDataSourceInstanceSettings('__expr__');
      expect(result?.uid).toBe('__expr__');
      expect(backendGet).toHaveBeenCalledWith('/api/frontend/settings');
    });

    it('coexists with a runtime datasource and both survive a repopulate', async () => {
      setExpressionDataSourceInstance(expressionInstance(fixtures.Expression));
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const runtime = ds({ uid: 'runtime-ds', name: 'Runtime', type: 'runtime' });
      upsertRuntimeDataSourceInstanceSettings(runtime);

      backendGet.mockResolvedValue({ datasources: { Alpha: fixtures.Alpha }, defaultDatasource: 'Alpha' });
      await reloadDataSourceInstanceSettings();

      expect((await getDataSourceInstanceSettings('__expr__'))?.uid).toBe('__expr__');
      expect((await getDataSourceInstanceSettings('runtime-ds'))?.name).toBe('Runtime');
    });
  });

  describe('upsertRuntimeDataSourceInstanceSettings', () => {
    it('makes the settings available to getDataSourceInstanceSettings', async () => {
      initDataSourceInstanceSettings({}, '');
      const runtime = ds({ uid: 'runtime-ds', name: 'Runtime', type: 'runtime' });
      upsertRuntimeDataSourceInstanceSettings(runtime);
      const result = await getDataSourceInstanceSettings('runtime-ds');
      expect(result?.name).toBe('Runtime');
    });

    it('throws when the uid is already registered', () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      expect(() => upsertRuntimeDataSourceInstanceSettings(ds({ uid: 'uid-alpha', name: 'Dup' }))).toThrow(
        /already been registered/
      );
    });

    it('survives a refetch', async () => {
      initDataSourceInstanceSettings(fixtures, 'Bravo');
      const runtime = ds({ uid: 'runtime-ds', name: 'Runtime', type: 'runtime' });
      upsertRuntimeDataSourceInstanceSettings(runtime);

      backendGet.mockResolvedValue({ datasources: fixtures, defaultDatasource: 'Bravo' });
      await reloadDataSourceInstanceSettings();

      const result = await getDataSourceInstanceSettings('runtime-ds');
      expect(result?.name).toBe('Runtime');
    });
  });

  describe('legacy DataSourceSrv fallback', () => {
    describe('getDataSourceInstanceSettings', () => {
      it('falls back to the legacy srv and logs a warning when the new cache misses but legacy resolves', async () => {
        initDataSourceInstanceSettings({}, '');
        const getInstanceSettings = jest.fn().mockReturnValue(fixtures.Alpha);
        setDataSourceSrv({ getInstanceSettings } as unknown as DataSourceSrv);

        const result = await getDataSourceInstanceSettings('uid-alpha');

        expect(result).toBe(fixtures.Alpha);
        expect(getInstanceSettings).toHaveBeenCalledWith('uid-alpha', undefined);
        expect(logWarning).toHaveBeenCalledTimes(1);
        expect(logWarning).toHaveBeenCalledWith(FALLBACK_TO_LEGACY_SETTINGS_WARNING, { ref: 'uid-alpha' });
      });

      it('returns undefined and does not log when both the new cache and the legacy srv miss', async () => {
        initDataSourceInstanceSettings({}, '');
        const getInstanceSettings = jest.fn().mockReturnValue(undefined);
        setDataSourceSrv({ getInstanceSettings } as unknown as DataSourceSrv);

        const result = await getDataSourceInstanceSettings('uid-alpha');

        expect(result).toBeUndefined();
        expect(getInstanceSettings).toHaveBeenCalledTimes(1);
        expect(logWarning).not.toHaveBeenCalled();
      });

      it('never consults the legacy srv when the new cache hits', async () => {
        initDataSourceInstanceSettings(fixtures, 'Bravo');
        const getInstanceSettings = jest.fn();
        setDataSourceSrv({ getInstanceSettings } as unknown as DataSourceSrv);

        const result = await getDataSourceInstanceSettings('uid-alpha');

        expect(result?.name).toBe('Alpha');
        expect(getInstanceSettings).not.toHaveBeenCalled();
        expect(logWarning).not.toHaveBeenCalled();
      });
    });

    describe('getDataSourceInstanceList', () => {
      it('falls back to the legacy srv and logs a warning when the new list is empty but legacy is not', async () => {
        initDataSourceInstanceSettings({}, '');
        const getList = jest.fn().mockReturnValue([fixtures.Alpha]);
        setDataSourceSrv({ getList } as unknown as DataSourceSrv);

        const items = await getDataSourceInstanceList({ metrics: true });

        expect(items).toEqual([
          {
            uid: fixtures.Alpha.uid,
            type: fixtures.Alpha.type,
            apiVersion: fixtures.Alpha.apiVersion,
            name: fixtures.Alpha.name,
            meta: fixtures.Alpha.meta,
          },
        ]);
        expect(getList).toHaveBeenCalledWith({ metrics: true });
        expect(logWarning).toHaveBeenCalledTimes(1);
        expect(logWarning).toHaveBeenCalledWith(FALLBACK_TO_LEGACY_LIST_WARNING, {
          filters: JSON.stringify({ metrics: true }),
        });
      });

      it('returns the empty list and does not log when both the new list and the legacy srv are empty', async () => {
        initDataSourceInstanceSettings({}, '');
        const getList = jest.fn().mockReturnValue([]);
        setDataSourceSrv({ getList } as unknown as DataSourceSrv);

        const items = await getDataSourceInstanceList({ metrics: true });

        expect(items).toEqual([]);
        expect(getList).toHaveBeenCalledTimes(1);
        expect(logWarning).not.toHaveBeenCalled();
      });

      it('never consults the legacy srv when the new list is non-empty', async () => {
        initDataSourceInstanceSettings(fixtures, 'Bravo');
        const getList = jest.fn();
        setDataSourceSrv({ getList } as unknown as DataSourceSrv);

        const items = await getDataSourceInstanceList();

        expect(items.length).toBeGreaterThan(0);
        expect(getList).not.toHaveBeenCalled();
        expect(logWarning).not.toHaveBeenCalled();
      });
    });

    describe('getDefaultDataSourceInstanceListItem', () => {
      it('resolves the default from the legacy srv with a single lookup when the new cache misses', async () => {
        initDataSourceInstanceSettings({}, '');
        const getList = jest.fn().mockReturnValue([fixtures.Alpha, fixtures.Bravo]);
        const getInstanceSettings = jest.fn().mockReturnValue(fixtures.Bravo);
        setDataSourceSrv({ getList, getInstanceSettings } as unknown as DataSourceSrv);
        const items = await getDataSourceInstanceList({ metrics: true });
        logWarning.mockClear();

        expect((await getDefaultDataSourceInstanceListItem(items))?.name).toBe('Bravo');
        expect(getInstanceSettings).toHaveBeenCalledTimes(1);
        expect(getInstanceSettings).toHaveBeenCalledWith(null, undefined);
        expect(logWarning).toHaveBeenCalledTimes(1);
        expect(logWarning).toHaveBeenCalledWith(FALLBACK_TO_LEGACY_SETTINGS_WARNING, { ref: 'default' });
      });

      it('returns undefined and does not log when both the new cache and the legacy srv miss', async () => {
        initDataSourceInstanceSettings({}, '');
        const getInstanceSettings = jest.fn().mockReturnValue(undefined);
        setDataSourceSrv({ getInstanceSettings } as unknown as DataSourceSrv);

        const items = [{ uid: 'uid-unknown', type: 'test-db', name: 'Unknown', meta: ds({}).meta }];

        expect(await getDefaultDataSourceInstanceListItem(items)).toBeUndefined();
        expect(getInstanceSettings).toHaveBeenCalledWith(null, undefined);
        expect(logWarning).not.toHaveBeenCalled();
      });

      it('never consults the legacy srv when the new cache hits', async () => {
        initDataSourceInstanceSettings(fixtures, 'Bravo');
        const getInstanceSettings = jest.fn();
        setDataSourceSrv({ getInstanceSettings } as unknown as DataSourceSrv);

        const items = await getDataSourceInstanceList();

        expect((await getDefaultDataSourceInstanceListItem(items))?.name).toBe('Bravo');
        expect(getInstanceSettings).not.toHaveBeenCalled();
      });

      it('never consults the legacy srv for a template-variable item the cache resolves', async () => {
        initDataSourceInstanceSettings(fixtures, 'Bravo');
        const getInstanceSettings = jest.fn();
        setDataSourceSrv({ getInstanceSettings } as unknown as DataSourceSrv);
        const variableItem = { uid: '${myds}', type: 'test-db', name: '${myds}', meta: ds({}).meta };

        const items = [variableItem, ...(await getDataSourceInstanceList())];

        expect((await getDefaultDataSourceInstanceListItem(items))?.name).toBe('Bravo');
        expect(getInstanceSettings).not.toHaveBeenCalled();
        expect(logWarning).not.toHaveBeenCalled();
      });
    });
  });
});

describe('numeric id refs', () => {
  function numericIdWarnings() {
    return logWarning.mock.calls.filter(([message]) => message === NUMERIC_ID_REF_WARNING);
  }

  it('logs the id, the source and a stack naming the API when a ref resolves through a numeric id', async () => {
    initDataSourceInstanceSettings(fixtures, 'Bravo');

    const result = await getDataSourceInstanceSettings('3');

    expect(result?.name).toBe('Charlie');
    expect(numericIdWarnings()).toEqual([
      [
        NUMERIC_ID_REF_WARNING,
        { id: '3', path: 'bootData', stack: expect.stringMatching(/at (async )?getDataSourceInstanceSettings \(/) },
      ],
    ]);
  });

  it('logs when a template variable interpolates to a numeric id', async () => {
    initDataSourceInstanceSettings(fixtures, 'Bravo');

    await getDataSourceInstanceSettings('${dsById}');

    expect(numericIdWarnings()).toHaveLength(1);
    expect(numericIdWarnings()[0][1]).toMatchObject({ id: '3' });
  });

  it('logs a repeated lookup from the same call path once', async () => {
    initDataSourceInstanceSettings(fixtures, 'Bravo');

    for (let i = 0; i < 3; i++) {
      await getDataSourceInstanceSettings('3');
    }

    expect(numericIdWarnings()).toHaveLength(1);
  });

  it.each([
    { desc: 'a uid', ref: 'uid-charlie' },
    { desc: 'a name', ref: 'Charlie' },
  ])('does not log when the ref is $desc', async ({ ref }) => {
    initDataSourceInstanceSettings(fixtures, 'Bravo');

    const result = await getDataSourceInstanceSettings(ref);

    expect(result?.uid).toBe('uid-charlie');
    expect(numericIdWarnings()).toEqual([]);
  });

  it('does not log when a numeric string is a data source name', async () => {
    initDataSourceInstanceSettings({ ...fixtures, '3': ds({ id: 9, uid: 'uid-three', name: '3' }) }, 'Bravo');

    const result = await getDataSourceInstanceSettings('3');

    expect(result?.uid).toBe('uid-three');
    expect(numericIdWarnings()).toEqual([]);
  });
});
