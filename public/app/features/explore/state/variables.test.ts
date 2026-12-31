import { dateTime } from '@grafana/data';
import { FlagKeys } from '@grafana/runtime/internal';
import { CustomVariable, SceneVariableSet, SceneVariableValueChangedEvent, TextBoxVariable } from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { TemplateSrv } from 'app/features/templating/template_srv';
import { configureStore } from 'app/store/configureStore';

import { makeExplorePaneState } from './utils';
import {
  addExploreVariable,
  buildExploreScopedVars,
  createExploreVariableSet,
  removeExploreVariable,
  setExploreVariables,
  variablesReducer,
  variablesUpdatedAction,
} from './variables';
import {
  deserializeVariables,
  hasPersistedVariableStateChanged,
  MAX_EXPLORE_URL_VARIABLE_QUERY_LENGTH,
  MAX_EXPLORE_URL_VARIABLES,
  parseUrlVariable,
  parseUrlVariables,
  serializeVariableSet,
} from './variablesSerialization';

describe('explore variables state management', () => {
  beforeEach(() => {
    setTestFlags({ [FlagKeys.GrafanaExploreVariables]: true });
  });

  afterEach(() => {
    setTestFlags({});
  });

  describe('initial state', () => {
    it('initializes with an empty unparented SceneVariableSet', () => {
      const state = makeExplorePaneState();
      expect(state.variableSet).toBeInstanceOf(SceneVariableSet);
      expect(state.variableSet.state.variables).toHaveLength(0);
      expect(state.variableSet.parent).toBeUndefined();
    });
  });

  describe('thunks and pure reducer', () => {
    function createTestStore() {
      const store = configureStore();
      store.getState().explore.panes = {
        left: makeExplorePaneState({
          cache: [{ key: 'k', value: makeExplorePaneState().queryResponse }],
        }),
      };
      return store;
    }

    it('adds, removes, and replaces variables without re-parenting warnings and clears cache', () => {
      const warnSpy = jest.spyOn(console, 'warn').mockImplementation();
      const store = createTestStore();

      const v1 = new CustomVariable({ name: 'first', query: 'a,b' });
      const v2 = new CustomVariable({ name: 'second', query: 'x,y' });

      store.dispatch(addExploreVariable({ exploreId: 'left', variable: v1 }));
      store.dispatch(addExploreVariable({ exploreId: 'left', variable: v2 }));

      let pane = store.getState().explore.panes['left']!;
      expect(pane.variableSet.state.variables.map((v) => v.state.name)).toEqual(['first', 'second']);
      expect(pane.cache).toEqual([]);

      // Removing a missing name is a no-op
      store.dispatch(removeExploreVariable({ exploreId: 'left', name: 'missing' }));
      expect(store.getState().explore.panes['left']!.variableSet.state.variables).toHaveLength(2);

      store.dispatch(removeExploreVariable({ exploreId: 'left', name: 'first' }));
      expect(store.getState().explore.panes['left']!.variableSet.state.variables.map((v) => v.state.name)).toEqual([
        'second',
      ]);

      store.dispatch(
        setExploreVariables({
          exploreId: 'left',
          variables: [new CustomVariable({ name: 'fresh', query: '1,2' })],
        })
      );
      pane = store.getState().explore.panes['left']!;
      expect(pane.variableSet.state.variables.map((v) => v.state.name)).toEqual(['fresh']);
      expect(warnSpy).not.toHaveBeenCalled();
      warnSpy.mockRestore();
    });

    it('initializes options and default value and emits SceneVariableValueChangedEvent when replacing on an active set', () => {
      const store = createTestStore();
      const variableSet = store.getState().explore.panes['left']!.variableSet;
      const deactivate = variableSet.activate();

      const valueChangedHandler = jest.fn();
      const sub = variableSet.subscribeToEvent(SceneVariableValueChangedEvent, valueChangedHandler);

      // Variable without an initial value (e.g. restored from a URL that omitted `value`)
      const variable = new CustomVariable({ name: 'env', query: 'dev,prod' });
      store.dispatch(setExploreVariables({ exploreId: 'left', variables: [variable] }));

      expect(variable.state.options.map((o) => o.value)).toEqual(['dev', 'prod']);
      expect(variable.getValue()).toBe('dev');
      expect(variable.getValueText()).toBe('dev');
      expect(valueChangedHandler).toHaveBeenCalledTimes(1);

      sub.unsubscribe();
      deactivate();
    });

    it('variablesReducer is pure and clears cache while keeping variableSet reference', () => {
      const state = makeExplorePaneState({
        cache: [{ key: 'k', value: makeExplorePaneState().queryResponse }],
      });

      const next = variablesReducer(state, variablesUpdatedAction({ exploreId: 'left' }));
      expect(next.variableSet).toBe(state.variableSet);
      expect(next.cache).toEqual([]);
    });
  });

  describe('buildExploreScopedVars and TemplateSrv interpolation', () => {
    const templateSrv = new TemplateSrv();

    it('returns base scopedVars untouched when the feature toggle is disabled', () => {
      setTestFlags({});
      const base = { corrVar: { text: '1', value: '1' } };
      const set = createExploreVariableSet([
        new CustomVariable({ name: 'env', query: 'dev,prod', value: 'prod', text: 'prod' }),
      ]);
      expect(buildExploreScopedVars(set, base)).toBe(base);
    });

    it('returns base scopedVars untouched when there are no Explore variables', () => {
      const base = { corrVar: { text: '1', value: '1' } };
      const result = buildExploreScopedVars(createExploreVariableSet(), base);
      expect(result).toBe(base);
    });

    it('interpolates single, multi, custom All value, and JSON multi-prop variables through TemplateSrv', () => {
      const single = new CustomVariable({ name: 'env', query: 'dev,prod', value: 'prod', text: 'prod' });
      const multi = new CustomVariable({
        name: 'region',
        query: 'us,eu,ap',
        isMulti: true,
        value: ['us', 'eu'],
        text: ['us', 'eu'],
      });
      const withCustomAll = new CustomVariable({
        name: 'service',
        query: 'api,web',
        includeAll: true,
        allValue: '.*',
        value: '$__all',
        text: 'All',
      });
      const jsonVar = new CustomVariable({
        name: 'cluster',
        valuesFormat: 'json',
        query: '[{"text":"US East","value":"use1","tier":"gold"}]',
        value: 'use1',
        text: 'US East',
      });
      jsonVar.setState({ options: jsonVar.transformJsonToOptions(jsonVar.state.query) });

      const set = createExploreVariableSet([single, multi, withCustomAll, jsonVar]);
      const now = dateTime('2026-01-01T00:00:00Z');
      const range = { from: now, to: now, raw: { from: 'now-1h', to: 'now' } };
      const scopedVars = buildExploreScopedVars(set, { corr: { text: 'abc', value: 'abc' } }, range, 'utc');

      expect(
        templateSrv.replace(
          '{env="$env",region=~"${region:pipe}",svc=~"$service",tier="${cluster.tier}",c="$corr"}',
          scopedVars
        )
      ).toBe('{env="prod",region=~"us|eu",svc=~".*",tier="gold",c="abc"}');
      expect(templateSrv.replace('$__from', scopedVars)).toBe(String(now.valueOf()));
    });

    it('keeps concurrent request scopes isolated with independent time ranges and zero warnings', () => {
      const warnSpy = jest.spyOn(console, 'warn').mockImplementation();
      const set = createExploreVariableSet([
        new CustomVariable({ name: 'env', query: 'dev,prod', value: 'dev', text: 'dev' }),
      ]);

      const t1 = dateTime('2026-01-01T00:00:00Z');
      const t2 = dateTime('2026-01-02T00:00:00Z');
      const scope1 = buildExploreScopedVars(set, {}, { from: t1, to: t1, raw: { from: 'now-1h', to: 'now' } }, 'utc');
      const scope2 = buildExploreScopedVars(set, {}, { from: t2, to: t2, raw: { from: 'now-2h', to: 'now' } }, 'utc');

      // Building scope2 must not mutate scope1's time range
      expect(templateSrv.replace('$env:$__from', scope1)).toBe(`dev:${t1.valueOf()}`);
      expect(templateSrv.replace('$env:$__from', scope2)).toBe(`dev:${t2.valueOf()}`);
      expect(warnSpy).not.toHaveBeenCalled();
      warnSpy.mockRestore();
    });

    it('works without mutating parent even when given a raw unparented SceneVariableSet', () => {
      const rawSet = new SceneVariableSet({
        variables: [new CustomVariable({ name: 'env', query: 'dev,prod', value: 'prod', text: 'prod' })],
      });
      const scopedVars = buildExploreScopedVars(rawSet, {});
      expect(rawSet.parent).toBeUndefined();
      expect(templateSrv.replace('{env="$env"}', scopedVars)).toBe('{env="prod"}');
    });
  });

  describe('SceneVariableValueChangedEvent', () => {
    it('fires when a variable value changes on an activated set', () => {
      const variable = new CustomVariable({ name: 'job', query: 'a,b', value: 'a', text: 'a' });
      const variableSet = createExploreVariableSet([variable]);
      const deactivate = variableSet.activate();

      const handler = jest.fn();
      const sub = variableSet.subscribeToEvent(SceneVariableValueChangedEvent, handler);

      variable.changeValueTo('b', 'b');
      expect(handler).toHaveBeenCalledTimes(1);

      sub.unsubscribe();
      deactivate();
    });
  });

  describe('URL boundary validation and serialization', () => {
    it('rejects malformed variable entries at the URL boundary', () => {
      expect(parseUrlVariable(null)).toBeUndefined();
      expect(parseUrlVariable('not-an-object')).toBeUndefined();
      expect(parseUrlVariable({ name: '', query: 'a,b' })).toBeUndefined();
      expect(parseUrlVariable({ name: 'job' })).toBeUndefined();
      expect(parseUrlVariable({ name: 'job', query: 123 })).toBeUndefined();
      expect(parseUrlVariable({ name: 'job', query: ['a', 'b'] })).toBeUndefined();
      expect(parseUrlVariable({ name: 'job', query: 'a,b', valuesFormat: 'yaml' })).toBeUndefined();
      expect(parseUrlVariable({ name: 'job', query: 'a,b', isMulti: 'true' })).toBeUndefined();
      expect(parseUrlVariable({ name: 'job', query: 'a,b', includeAll: 1 })).toBeUndefined();
      expect(parseUrlVariable({ name: 'job', query: 'a,b', allowCustomValue: 'false' })).toBeUndefined();
      expect(parseUrlVariable({ name: 'job', query: 'a,b', label: 42 })).toBeUndefined();
      expect(parseUrlVariable({ name: 'job', query: 'a,b', value: { nested: true } })).toBeUndefined();
      expect(parseUrlVariable({ name: 'job', query: 'a,b', value: ['ok', 99] })).toBeUndefined();
      expect(parseUrlVariable({ name: 'job', query: 'a,b', text: 5 })).toBeUndefined();
    });

    it('rejects reserved global names, invalid characters, overlong names/queries, and caps variable count', () => {
      expect(parseUrlVariable({ name: '__from', query: '1,2' })).toBeUndefined();
      expect(parseUrlVariable({ name: '__interval', query: '1m,5m' })).toBeUndefined();
      expect(parseUrlVariable({ name: 'bad-name', query: 'a,b' })).toBeUndefined();
      expect(parseUrlVariable({ name: 'has space', query: 'a,b' })).toBeUndefined();
      expect(parseUrlVariable({ name: 'a'.repeat(51), query: 'a,b' })).toBeUndefined();
      expect(
        parseUrlVariable({ name: 'huge', query: 'x'.repeat(MAX_EXPLORE_URL_VARIABLE_QUERY_LENGTH + 1) })
      ).toBeUndefined();

      expect(
        parseUrlVariable({ name: 'a'.repeat(50), query: 'x'.repeat(MAX_EXPLORE_URL_VARIABLE_QUERY_LENGTH) })
      ).toBeDefined();

      const tooMany = Array.from({ length: MAX_EXPLORE_URL_VARIABLES + 5 }, (_, i) => ({
        name: `v${i}`,
        query: 'a,b',
      }));
      const capped = parseUrlVariables(tooMany);
      expect(capped).toHaveLength(MAX_EXPLORE_URL_VARIABLES);
      expect(capped?.[0].name).toBe('v0');
      expect(capped?.[MAX_EXPLORE_URL_VARIABLES - 1].name).toBe(`v${MAX_EXPLORE_URL_VARIABLES - 1}`);
    });

    it('returns undefined when all entries are invalid and deduplicates by name', () => {
      expect(parseUrlVariables([{ name: 'bad', query: 123 }])).toBeUndefined();
      expect(
        parseUrlVariables([
          { name: 'env', query: 'dev,prod', extraUnknown: 'ignored' },
          { name: 'env', query: 'duplicate' },
          { name: 'bad', query: null },
        ])
      ).toEqual([{ name: 'env', query: 'dev,prod' }]);
    });

    it('round-trips CSV and JSON-backed variables including allowCustomValue: false', () => {
      const csvVar = new CustomVariable({
        name: 'env',
        label: 'Environment',
        description: 'Target env',
        query: 'dev,staging,prod',
        isMulti: true,
        includeAll: true,
        allValue: '.*',
        allowCustomValue: false,
        value: ['dev', 'staging'],
        text: ['dev', 'staging'],
      });
      const jsonQuery =
        '[{"text":"Primary","value":"p1","region":"eu"},{"text":"Secondary","value":"s1","region":"us"}]';
      const jsonVar = new CustomVariable({
        name: 'cluster',
        valuesFormat: 'json',
        query: jsonQuery,
        allowCustomValue: false,
        value: 'p1',
        text: 'Primary',
      });

      const serialized = serializeVariableSet(createExploreVariableSet([csvVar, jsonVar]));
      expect(serialized).toEqual([
        {
          name: 'env',
          label: 'Environment',
          description: 'Target env',
          query: 'dev,staging,prod',
          isMulti: true,
          includeAll: true,
          allValue: '.*',
          allowCustomValue: false,
          value: ['dev', 'staging'],
          text: ['dev', 'staging'],
        },
        {
          name: 'cluster',
          valuesFormat: 'json',
          query: jsonQuery,
          allowCustomValue: false,
          value: 'p1',
          text: 'Primary',
        },
      ]);

      const restored = deserializeVariables(serialized!);
      expect(restored).toHaveLength(2);

      const restoredJson = restored[1] as CustomVariable;
      expect(restoredJson.state.valuesFormat).toBe('json');
      expect(restoredJson.state.allowCustomValue).toBe(false);
      expect(restoredJson.state.options).toHaveLength(2);
      expect(restoredJson.getValue('region')).toBe('eu');
      expect(serializeVariableSet(createExploreVariableSet(restored))).toEqual(serialized);
    });

    it('does not throw when deserializing a malformed query or broken JSON payload', () => {
      const restored = deserializeVariables([
        // Runtime-malformed query cast to bypass TS
        { name: 'bad', query: 42 as unknown as string },
        { name: 'brokenJson', valuesFormat: 'json', query: '{not-valid-json' },
        { name: 'valid', query: 'a,b', value: 'b', text: 'b' },
      ]);

      expect(restored).toHaveLength(2);
      const broken = restored[0] as CustomVariable;
      expect(broken.state.name).toBe('brokenJson');
      expect(broken.state.options).toEqual([]);
      expect(broken.state.error).toBeDefined();
      expect((restored[1] as CustomVariable).state.name).toBe('valid');
    });

    it('skips non-CustomVariable instances during serialization', () => {
      const customVar = new CustomVariable({ name: 'env', query: 'dev,prod', value: 'dev', text: 'dev' });

      expect(
        serializeVariableSet(createExploreVariableSet([new TextBoxVariable({ name: 'txt', value: 'hello' })]))
      ).toBeUndefined();
      expect(
        serializeVariableSet(
          createExploreVariableSet([new TextBoxVariable({ name: 'txt', value: 'hello' }), customVar])
        )
      ).toEqual([{ name: 'env', query: 'dev,prod', value: 'dev', text: 'dev' }]);
    });

    it('detects persisted variable definition changes while ignoring transient state changes', () => {
      expect(hasPersistedVariableStateChanged({ name: 'a', loading: false }, { name: 'a', loading: true })).toBe(false);
      expect(hasPersistedVariableStateChanged({ name: 'a', label: '' }, { name: 'a', label: 'Env' })).toBe(true);
      expect(hasPersistedVariableStateChanged({ name: 'a' }, { name: 'b' })).toBe(true);
      expect(hasPersistedVariableStateChanged({ valuesFormat: 'csv' }, { valuesFormat: 'json' })).toBe(true);
    });
  });
});
