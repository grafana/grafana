import { waitFor } from '@testing-library/react';
import { lastValueFrom } from 'rxjs';

import {
  type AdHocFiltersVariable,
  type AdHocFilterWithLabels,
  ConstantVariable,
  type CustomVariable,
  type IntervalVariable,
  type QueryVariable,
  type SceneVariable,
  SceneVariableSet,
  SceneVariableValueChangedEvent,
  type SwitchVariable,
  type TextBoxVariable,
} from '@grafana/scenes';
import {
  type AdhocVariableSpec,
  defaultAdhocVariableKind,
  defaultConstantVariableSpec,
  defaultCustomVariableSpec,
  defaultGroupByVariableKind,
  defaultIntervalVariableSpec,
  defaultQueryVariableKind,
  defaultSwitchVariableSpec,
  defaultTextVariableSpec,
  type VariableKind,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { AnnoKeyUseCrossDashboardVariables } from 'app/features/apiserver/types';

import { createSceneVariablesFromVariableKinds } from '../serialization/transformSaveModelSchemaV2ToScene';

import {
  resolvePredefinedVariablesForDashboard,
  type UseCrossDashboardVariables,
} from './crossDashboardVariablesSelection';
import { toControlSourceRef } from './predefinedVariables';
import { reconcilePredefinedVariable } from './reconcilePredefinedVariable';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstanceSettings: jest.fn(async ({ type }: { type: string }) => ({
    meta: { multiValueFilterOperators: type === 'prometheus' },
  })),
}));

const origin = toControlSourceRef({ type: 'global' });

function custom(query: string, current: string, label?: string): VariableKind {
  return {
    kind: 'CustomVariable',
    spec: {
      ...defaultCustomVariableSpec(),
      name: 'v',
      query,
      current: { text: current, value: current },
      label,
      origin,
    },
  };
}

function text(value: string, label?: string): VariableKind {
  return {
    kind: 'TextVariable',
    spec: { ...defaultTextVariableSpec(), name: 'v', query: value, current: { text: value, value }, label, origin },
  };
}

function interval(query: string, value: string, label?: string): VariableKind {
  return {
    kind: 'IntervalVariable',
    spec: { ...defaultIntervalVariableSpec(), name: 'v', query, current: { text: value, value }, label, origin },
  };
}

function toggle(current: string, enabledValue = 'true', disabledValue = 'false'): VariableKind {
  return {
    kind: 'SwitchVariable',
    spec: { ...defaultSwitchVariableSpec(), name: 'v', current, enabledValue, disabledValue, origin },
  };
}

function constant(query: string): VariableKind {
  return { kind: 'ConstantVariable', spec: { ...defaultConstantVariableSpec(), name: 'v', query, origin } };
}

function filters(defaults: AdhocVariableSpec['filters'], label?: string): VariableKind {
  const kind = defaultAdhocVariableKind();
  return {
    ...kind,
    group: 'prometheus',
    datasource: { name: 'prom' },
    spec: { ...kind.spec, name: 'v', filters: defaults, label, origin },
  };
}

function query(): VariableKind {
  const kind = defaultQueryVariableKind();
  return { ...kind, spec: { ...kind.spec, name: 'v', query: { ...kind.spec.query, spec: { expr: 'up' } }, origin } };
}

function groupBy(defaultKey: string): VariableKind {
  const kind = defaultGroupByVariableKind();
  return {
    ...kind,
    group: 'prometheus',
    datasource: { name: 'prom' },
    spec: { ...kind.spec, name: 'g', defaultValue: { text: [defaultKey], value: [defaultKey] }, origin },
  };
}

function build(definitions: VariableKind | VariableKind[], values?: UseCrossDashboardVariables['values']) {
  const selection: UseCrossDashboardVariables = { global: 'all', folder: 'none', values };
  const kinds = resolvePredefinedVariablesForDashboard([definitions].flat(), {
    annotations: { [AnnoKeyUseCrossDashboardVariables]: JSON.stringify(selection) },
  });
  return createSceneVariablesFromVariableKinds(kinds, { migrateUrlState: false })[0];
}

function open(variable: SceneVariable) {
  return new SceneVariableSet({ variables: [variable] }).activate();
}

function reconcile(previous: SceneVariable | undefined, next: SceneVariable) {
  return reconcilePredefinedVariable(previous, next) === next ? 'replaced' : 'kept';
}

describe('reconcilePredefinedVariable', () => {
  it('uses the new variable when there was none', () => {
    expect(reconcile(undefined, build(text('a')))).toBe('replaced');
  });

  describe('when the definition is unchanged', () => {
    it.each<[string, () => VariableKind]>([
      ['custom', () => custom('a,b', 'a')],
      ['custom without options', () => custom('', 'a')],
      ['text', () => text('a')],
      ['interval', () => interval('1m,5m', '1m')],
      ['switch', () => toggle('false')],
      ['constant', () => constant('a')],
    ])('keeps the %s variable', (_, definition) => {
      const previous = build(definition());
      open(previous)();

      expect(reconcile(previous, build(definition()))).toBe('kept');
    });

    it('keeps the added filters, and brings back the default group by that leaving the dashboard cleared', () => {
      const definition = () => filters([{ key: 'job', operator: 'groupBy', value: '' }]);
      const previous = build(definition()) as AdHocFiltersVariable;
      const leave = open(previous);
      previous.updateFilters([...previous.state.filters, { key: 'env', operator: '=', value: 'prod' }]);
      leave();
      previous.restoreOriginalGroupBy();
      expect(previous.state.filters.map((f) => f.key)).toEqual(['env']);

      const next = reconcilePredefinedVariable(previous, build(definition())) as AdHocFiltersVariable;

      expect(next.state.filters.map((f) => f.key)).toEqual(['env', 'job']);
      expect(next.state.filterExpression).toBe('env="prod"');
    });

    it('keeps added and edited filters that leaving the dashboard did not clear, as in the controls menu', () => {
      const definition = () =>
        filters([
          { key: 'job', operator: 'groupBy', value: '' },
          { key: 'env', operator: '=', value: 'prod', origin: 'dashboard' },
        ]);
      const previous = build(definition()) as AdHocFiltersVariable;
      const leave = open(previous);
      previous.updateFilters([...previous.state.filters, { key: 'host', operator: 'groupBy', value: '' }]);
      previous._updateFilter(previous.state.originFilters![0], { value: 'dev', valueLabels: ['dev'] });
      leave();

      const next = reconcilePredefinedVariable(previous, build(definition())) as AdHocFiltersVariable;

      expect(next.state.filters.map((f) => f.key)).toEqual(['job', 'host']);
      expect(next.state.filterExpression).toBe('env="dev"');
    });

    it.each<[string, (definition: VariableKind) => SceneVariable]>([
      ['was just loaded', (definition) => build(definition)],
      [
        'was opened again',
        (definition) => {
          const previous = build(definition);
          open(previous)();
          return reconcilePredefinedVariable(previous, build(definition));
        },
      ],
      [
        'got new defaults',
        (definition) => {
          const previous = build(filters([]));
          open(previous);
          return reconcilePredefinedVariable(previous, build(definition));
        },
      ],
    ])('leaves open filters alone when scenes marks a default in a dashboard that %s', (_, load) => {
      const definition = () =>
        filters([
          { key: 'env', operator: '=', value: 'prod' },
          { key: 'job', operator: 'groupBy', value: '' },
        ]);
      const saved = definition();
      const previous = load(saved) as AdHocFiltersVariable;
      const close = previous.parent?.isActive ? undefined : open(previous);
      previous.state.filters.forEach((filter) => Object.assign(filter, { nonApplicable: true }));
      const { state } = previous;

      reconcile(previous, build(saved));
      reconcile(previous, build(definition()));

      expect(previous.state === state).toBe(true);
      close?.();
    });

    it('keeps a query variable after its data source changed the query it was given', () => {
      const definition = query();
      const previous = build(definition) as QueryVariable;
      previous.setState({ loading: false });
      Object.assign(previous.state.query, { refId: 'A' });

      expect(reconcile(previous, build(definition))).toBe('kept');
      expect(reconcile(previous, build(query()))).toBe('kept');
    });

    it('keeps a copy of the variable, as discarding changes leaves behind', () => {
      const previous = build(text('a')).clone();

      expect(reconcile(previous, build(text('a')))).toBe('kept');
    });

    it('keeps the variable when only the value this dashboard saved for it changed', () => {
      const previous = build(text('a'));
      const next = build(text('a'), { v: { origin: 'global', text: 'b', value: 'b' } });

      expect(next.getValue()).toBe('b');
      expect(reconcile(previous, next)).toBe('kept');
    });
  });

  it.each([
    ['failed to load', { error: 'Bad gateway' }],
    ['never finished loading', { loading: true }],
    ['never started loading', { loading: undefined }],
  ])('replaces a variable that %s, so that it is loaded again', (_, state) => {
    const previous = build(custom('a,b', 'a')) as CustomVariable;
    previous.changeValueTo('b', 'b');
    previous.setState(state);
    const next = build(custom('a,b', 'a'));

    expect(reconcile(previous, next)).toBe('replaced');
    expect(next.getValue()).toBe('b');
  });

  describe('when the definition changed', () => {
    afterEach(() => setTestFlags({}));

    it('keeps the picked dropdown option', () => {
      const previous = build(custom('a,b', 'a')) as CustomVariable;
      previous.changeValueTo('b', 'b');
      const next = build(custom('a,b,c', 'a'));

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next.state).toMatchObject({ query: 'a,b,c', value: 'b', text: 'b' });
    });

    it.each<[string, boolean, string[], string | string[]]>([
      ['multi-value is turned off', false, ['b'], 'b'],
      ['multi-value is turned off with several options picked', false, ['b', 'c'], 'b'],
      ['multi-value stays on', true, ['b', 'c'], ['b', 'c']],
    ])('keeps the picked options when %s', async (_, multi, picked, expected) => {
      const definition = (isMulti: boolean, label: string) => {
        const kind = custom('a,b,c', 'a', label);
        return { ...kind, spec: { ...kind.spec, multi: isMulti } } as VariableKind;
      };
      const previous = build(definition(true, 'Old label')) as CustomVariable;
      previous.changeValueTo(picked, picked);
      const next = build(definition(multi, 'New label')) as CustomVariable;

      expect(reconcile(previous, next)).toBe('replaced');
      await lastValueFrom(next.validateAndUpdate());

      expect(next.state).toMatchObject({ value: expected, text: expected });
    });

    it('keeps the typed text', () => {
      const previous = build(text('a')) as TextBoxVariable;
      previous.setValue('typed');
      const next = build(text('a', 'New label'));

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next.state).toMatchObject({ label: 'New label', value: 'typed' });
    });

    it('keeps the picked interval', () => {
      const previous = build(interval('1m,5m', '1m')) as IntervalVariable;
      previous.setState({ value: '5m' });
      const next = build(interval('1m,5m,10m', '1m'));

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next.state).toMatchObject({ intervals: ['1m', '5m', '10m'], value: '5m' });
    });

    it('keeps a switch on when the value it stands for changes', () => {
      const previous = build(toggle('false')) as SwitchVariable;
      previous.setValue('true');
      const next = build(toggle('0', '1', '0'));

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next.state).toMatchObject({ value: '1' });
    });

    it('updates open filters in place, keeping added and edited ones and telling the panels once', () => {
      const previous = build(
        filters([
          { key: 'env', operator: '=', value: 'prod', origin: 'dashboard' },
          { key: 'region', operator: '=', value: 'eu', origin: 'dashboard' },
        ])
      ) as AdHocFiltersVariable;
      const close = open(previous);
      previous._updateFilter(previous.state.originFilters![0], { value: 'dev' });
      previous.updateFilters([{ key: 'job', operator: '=', value: 'api' }]);
      const changed = jest.fn();
      previous.subscribeToEvent(SceneVariableValueChangedEvent, changed);
      const next = build(
        filters([
          { key: 'env', operator: '=', value: 'staging', origin: 'dashboard' },
          { key: 'region', operator: '=', value: 'us', origin: 'dashboard' },
        ])
      );

      expect(reconcile(previous, next)).toBe('kept');
      expect(previous.state.filterExpression).toBe('env="dev",region="us",job="api"');
      expect(previous.getOriginalValue(previous.state.originFilters![0])).toMatchObject({ value: ['staging'] });
      expect(changed).toHaveBeenCalledTimes(1);
      close();
    });

    it('keeps the filters that come from the selected scopes, and what they are restored to', () => {
      const previous = build(
        filters([{ key: 'env', operator: '=', value: 'prod', origin: 'dashboard' }])
      ) as AdHocFiltersVariable;
      const close = open(previous);
      const scopeFilters: AdHocFilterWithLabels[] = [
        { key: 'namespace', operator: '=', value: 'loki', origin: 'scope' },
        { key: 'team', operator: '=', value: 'a', origin: 'scope' },
      ];
      previous.setOriginalFilters([...scopeFilters, ...previous.getOriginalFilters()]);
      previous.setState({ originFilters: [...scopeFilters, ...previous.state.originFilters!] });
      previous._updateFilter(previous.state.originFilters![1], { value: 'b' });
      const next = build(filters([{ key: 'env', operator: '=', value: 'staging', origin: 'dashboard' }]));

      expect(reconcile(previous, next)).toBe('kept');
      expect(previous.state.filterExpression).toBe('namespace="loki",team="b",env="staging"');
      previous.restoreOriginalFilter(previous.state.originFilters![1]);
      expect(previous.state.filterExpression).toBe('namespace="loki",team="a",env="staging"');
      close();
    });

    it('updates open filters without telling the panels when the filters stay the same', () => {
      const definition = filters([]);
      const previous = build({
        ...definition,
        spec: { ...definition.spec, defaultKeys: [{ text: 'env' }] },
      } as VariableKind) as AdHocFiltersVariable;
      const close = open(previous);
      previous.updateFilters([{ key: 'job', operator: '=', value: 'api' }]);
      previous.setState({ supportsMultiValueOperators: true, error: 'Bad gateway' });
      const { key, $behaviors } = previous.state;
      const changed = jest.fn();
      previous.subscribeToEvent(SceneVariableValueChangedEvent, changed);

      const next = build(filters([], 'New label'));

      expect(reconcile(previous, next)).toBe('kept');
      expect(previous.state).toMatchObject({
        key,
        origin: next.state.origin,
        label: 'New label',
        error: undefined,
        defaultKeys: undefined,
        filterExpression: 'job="api"',
        supportsMultiValueOperators: true,
      });
      expect(previous.state.$behaviors === $behaviors).toBe(true);
      expect(changed).not.toHaveBeenCalled();
      close();
    });

    it('keeps added filters after leaving the dashboard, and takes the new default filters', () => {
      const previous = build(
        filters([{ key: 'env', operator: '=', value: 'prod', origin: 'dashboard' }])
      ) as AdHocFiltersVariable;
      previous.updateFilters([{ key: 'job', operator: '=', value: 'api' }]);
      const next = build(
        filters([{ key: 'env', operator: '=', value: 'staging', origin: 'dashboard' }])
      ) as AdHocFiltersVariable;

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next.state.filterExpression).toBe('env="staging",job="api"');
    });

    it('starts from the new default when only the variable type changed', () => {
      const previous = build(text('a')) as TextBoxVariable;
      previous.setValue('typed');
      const next = build({ ...text('a'), kind: 'ConstantVariable' } as VariableKind);

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next).toBeInstanceOf(ConstantVariable);
      expect(next.getValue()).toBe('a');
    });

    it('updates the data source of open filters, and the operators it supports', async () => {
      const previous = build(filters([])) as AdHocFiltersVariable;
      const close = open(previous);
      previous.setState({ supportsMultiValueOperators: true });
      const next = build({ ...filters([]), group: 'loki', datasource: { name: 'logs' } } as VariableKind);

      expect(reconcile(previous, next)).toBe('kept');
      expect(previous.state.datasource).toEqual({ type: 'loki', uid: 'logs' });
      await waitFor(() => expect(previous.state.supportsMultiValueOperators).toBe(false));
      close();
    });

    it.each<[string, AdhocVariableSpec['filters']]>([
      ['stay the same', [{ key: 'env', operator: '=', value: 'prod', origin: 'dashboard' }]],
      ['change too', [{ key: 'env', operator: '=', value: 'dev', origin: 'dashboard' }]],
    ])('tells the panels once when open filters move to another data source and %s', (_, after) => {
      const previous = build(filters([{ key: 'env', operator: '=', value: 'prod', origin: 'dashboard' }]));
      const close = open(previous);
      const changed = jest.fn();
      previous.subscribeToEvent(SceneVariableValueChangedEvent, changed);

      reconcile(previous, build({ ...filters(after), datasource: { name: 'other' } } as VariableKind));

      expect(changed).toHaveBeenCalledTimes(1);
      close();
    });

    it('checks again which open filters apply', async () => {
      setTestFlags({ perPanelNonApplicableDrilldowns: true });
      const previous = build(filters([{ key: 'env', operator: '=', value: 'prod' }])) as AdHocFiltersVariable;
      const close = open(previous);
      jest
        .spyOn(previous, 'getFiltersApplicabilityForQueries')
        .mockResolvedValue([{ key: 'cluster', applicable: false }]);

      reconcile(previous, build(filters([{ key: 'cluster', operator: '=', value: 'a' }])));

      await waitFor(() => expect(previous.state.filterExpression).toBe(''));
      close();
    });

    it.each([
      ['open', 'prom', ' (missing)'],
      ['closed', 'prom', ' (missing)'],
      ['open', 'other', ''],
      ['closed', 'other', ''],
    ])('remembers which filters do not apply (%s dashboard, data source %s)', async (dashboard, name, mark) => {
      setTestFlags({ perPanelNonApplicableDrilldowns: true });
      const env = { key: 'env', operator: '=', value: 'prod', origin: 'dashboard' as const };
      const zone = { ...env, key: 'zone' };
      const region = { ...env, key: 'region' };
      const defaults = [env, zone, { ...zone, operator: '!=' }, { ...env, operator: '!=', origin: undefined }];
      const previous = build(filters([...defaults, region])) as AdHocFiltersVariable;
      const close = open(previous);
      previous.updateToMatchAll(previous.state.originFilters![1]);
      previous._updateFilter(previous.state.originFilters![3], { value: 'eu' });
      previous.updateFilters([...previous.state.filters, { key: 'job', operator: '=', value: 'api' }]);
      const missing = { applicable: false, reason: 'missing' };
      const applicability = jest
        .spyOn(previous, 'getFiltersApplicabilityForQueries')
        .mockResolvedValue([
          { key: 'env', applicable: true },
          { key: 'job', ...missing },
          ...['env', 'zone', 'region'].map((key) => ({ key, origin: 'dashboard', ...missing })),
        ]);
      await previous._verifyApplicability();
      applicability.mockResolvedValue(undefined);
      if (dashboard === 'closed') {
        close();
      }
      const changed = jest.fn();
      previous.subscribeToEvent(SceneVariableValueChangedEvent, changed);

      const next = build({ ...filters(defaults, 'New label'), datasource: { name } } as VariableKind);
      const result = reconcilePredefinedVariable(previous, next) as AdHocFiltersVariable;

      const shown = [...(result.state.originFilters ?? []), ...result.state.filters];
      expect(shown.map((f) => `${f.key} ${f.operator}${f.nonApplicable ? ` (${f.nonApplicableReason})` : ''}`)).toEqual(
        [`env =${mark}`, 'zone =~', `zone !=${mark}`, `region =${mark}`, 'env !=', `job =${mark}`]
      );
      expect(changed).toHaveBeenCalledTimes(dashboard === 'open' && name === 'other' ? 1 : 0);
      if (dashboard === 'open') {
        close();
      }
    });

    it('notices a change in the group by variable merged into the filters', () => {
      const previous = build([filters([]), groupBy('job')]);
      const next = build([filters([]), groupBy('instance')]) as AdHocFiltersVariable;

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next.state.originFilters).toEqual([expect.objectContaining({ key: 'instance', operator: 'groupBy' })]);
    });
  });

  describe('when the default value changed', () => {
    it.each<[string, VariableKind, VariableKind, string]>([
      ['custom', custom('a,b', 'a'), custom('a,b', 'b'), 'b'],
      ['text', text('a'), text('b'), 'b'],
      ['interval', interval('1m,5m', '1m'), interval('1m,5m', '5m'), '5m'],
      ['switch', toggle('false'), toggle('true'), 'true'],
      ['constant', constant('a'), constant('b'), 'b'],
    ])('uses the new default for a %s variable nobody changed', (_, before, after, expected) => {
      const previous = build(before);
      open(previous)();
      const next = build(after);

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next.state).toMatchObject({ value: expected });
    });

    it('uses the new default for a variable that still has All selected', () => {
      const definition = (query: string, value: string) => {
        const kind = custom(query, value);
        return { ...kind, spec: { ...kind.spec, multi: true, includeAll: true } } as VariableKind;
      };
      const previous = build(definition('a,b', '$__all')) as CustomVariable;
      previous.changeValueTo(['$__all'], ['All']);
      expect(previous.state.value).toEqual(['$__all']);
      const next = build(definition('a,b', 'b'));

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next.state).toMatchObject({ value: 'b' });
    });

    it('keeps the value on screen while the dashboard is open', () => {
      const previous = build(text('a'));
      const close = open(previous);
      const next = build(text('b'));

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next.getValue()).toBe('a');
      close();
    });

    it('keeps the old default when it was picked over the value this dashboard saved', () => {
      const saved = { v: { origin: 'global' as const, text: 'saved', value: 'saved' } };
      const previous = build(text('a'), saved) as TextBoxVariable;
      previous.setValue('a');
      const next = build(text('b'), saved);

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next.getValue()).toBe('a');
    });
  });

  describe('when a variable of the dashboard hides it', () => {
    function hide(variable: SceneVariable) {
      const set = new SceneVariableSet({ variables: [variable] });
      const close = set.activate();
      set.setState({ variables: [] });
      const onChange = jest.fn();
      set.subscribeToEvent(SceneVariableValueChangedEvent, onChange);
      return { close, onChange };
    }

    it.each<[string, string | undefined, string]>([
      ['uses the new default when nobody changed it', undefined, 'b'],
      ['keeps the typed text', 'typed', 'typed'],
    ])('%s', (_, typed, expected) => {
      const previous = build(text('a')) as TextBoxVariable;
      if (typed) {
        previous.setValue(typed);
      }
      const { close } = hide(previous);
      const next = build(text('b'));

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next.getValue()).toBe(expected);
      close();
    });

    it('keeps added and edited filters next to the new defaults, without telling the panels', () => {
      const env = { key: 'env', operator: '=', value: 'prod', origin: 'dashboard' as const };
      const region = { ...env, key: 'region', value: 'eu' };
      const previous = build(filters([env, region])) as AdHocFiltersVariable;
      const [envFilter] = previous.state.originFilters ?? [];
      previous._updateFilter(envFilter, { value: 'dev', valueLabels: ['dev'] });
      previous.updateFilters([
        { key: 'job', operator: '=', value: 'api' },
        { key: 'host', operator: 'groupBy', value: '' },
      ]);
      const { close, onChange } = hide(previous);

      const hidden = [region, { ...region, value: 'us' }, { ...region, value: 'asia' }].reduce(
        (variable, newDefault) => reconcilePredefinedVariable(variable, build(filters([env, newDefault]))),
        previous as SceneVariable
      ) as AdHocFiltersVariable;

      expect(hidden.state.filterExpression).toBe('env="dev",region="asia",job="api"');
      expect(hidden.state.filters.map(({ key }) => key)).toEqual(['job', 'host']);
      expect(onChange).not.toHaveBeenCalled();
      close();
    });

    it('does not bring back a default group by that was removed', () => {
      const definition = (label: string) => build(filters([{ key: 'job', operator: 'groupBy', value: '' }], label));
      const previous = definition('Old label') as AdHocFiltersVariable;
      previous._removeFilter(previous.state.filters[0]);
      const { close } = hide(previous);

      const first = reconcilePredefinedVariable(previous, definition('New label'));
      const second = reconcilePredefinedVariable(first, definition('Newer label'));

      expect(second.state).toMatchObject({ label: 'Newer label', filters: [] });
      expect(reconcile(second, definition('Newer label'))).toBe('kept');
      close();
    });
  });

  describe('when default filters changed on an open dashboard', () => {
    type Filters = AdhocVariableSpec['filters'];
    const env = { key: 'env', operator: '=', value: 'prod', origin: 'dashboard' as const };
    const region = { ...env, key: 'region', value: 'eu' };
    const notEnv = { ...env, operator: '!=' };
    const min = { ...env, key: 'latency', operator: '>', value: '1' };
    const max = { ...min, operator: '<', value: '10' };
    const plainDev = { ...env, value: 'dev', origin: undefined };
    const byPod = { ...env, key: 'pod', operator: 'groupBy', value: '' };
    const byNode = { ...byPod, key: 'node' };
    const plainByPod = { ...byPod, origin: undefined };
    const added: AdHocFilterWithLabels = { key: 'job', operator: '=', value: 'api', meta: { from: 'data source' } };

    type Change = (variable: AdHocFiltersVariable) => void;
    const edit: Change = (variable) => variable._updateFilter(variable.state.originFilters![0], { value: 'dev' });
    const editSecond: Change = (variable) => variable._updateFilter(variable.state.originFilters![1], { value: '90' });
    const clear: Change = (variable) => variable.updateToMatchAll(variable.state.originFilters![0]);
    const add: Change = (variable) => variable.updateFilters([...variable.state.filters, added]);
    const remove: Change = (variable) => variable._removeFilter(variable.state.filters[0]);
    const addGroupBy: Change = (variable) => variable._addGroupByFilter({ value: 'job' });

    it.each<[string, Filters, Filters, Change, string[]]>([
      ['keeps an edited default', [env, region], [{ ...env, value: 'a' }, region], edit, ['env = dev', 'region = eu']],
      ['keeps an edited default that is gone', [env], [region], edit, ['region = eu', 'env = dev']],
      ['drops a cleared default that is gone', [env], [region], clear, ['region = eu']],
      ['keeps a default cleared', [env], [{ ...env, value: 'a' }, region], clear, ['region = eu']],
      [
        'keeps the other default on an edited key',
        [notEnv, { ...notEnv, value: 'b' }],
        [notEnv, { ...notEnv, value: 'c' }],
        edit,
        ['env != dev', 'env != c'],
      ],
      [
        'keeps an edit on the second default of a key',
        [min, max],
        [min, max, region],
        editSecond,
        ['latency > 1', 'latency < 90', 'region = eu'],
      ],
      ['keeps that edit when the first default is gone', [min, max], [max], editSecond, ['latency < 90']],
      [
        'keeps that edit when the first default changed',
        [min, max],
        [{ ...min, value: '2' }, max],
        editSecond,
        ['latency > 2', 'latency < 90'],
      ],
      [
        'keeps that edit when both defaults changed and moved',
        [min, max],
        [
          { ...max, value: '20' },
          { ...min, value: '2' },
        ],
        editSecond,
        ['latency < 90', 'latency > 2'],
      ],
      [
        'keeps another operator on the second default when the first one is gone',
        [min, max],
        [max],
        (variable) => variable._updateFilter(variable.state.originFilters![1], { operator: '!=', value: '5' }),
        ['latency != 5'],
      ],
      [
        'keeps an edit when its default has another operator',
        [env, region],
        [notEnv, region],
        edit,
        ['env = dev', 'region = eu'],
      ],
      [
        'keeps an edit next to unfinished defaults',
        [{ ...max, value: '' }, { ...max, operator: '' }, min, max],
        [min, max, region],
        editSecond,
        ['latency > 1', 'latency < 90', 'region = eu'],
      ],
      [
        'keeps an edit that matches the other default on the key',
        [
          { ...notEnv, value: 'a' },
          { ...notEnv, value: 'dev' },
        ],
        [{ ...notEnv, value: 'a' }, { ...notEnv, value: 'dev' }, region],
        edit,
        ['env != dev', 'env != dev', 'region = eu'],
      ],
      [
        'keeps a default that a link changed',
        [env, region],
        [env, { ...region, value: 'us' }],
        ({ urlSync }) => urlSync?.updateFromUrl({ 'var-v': ['env|=|dev#dashboard'] }),
        ['env = dev', 'region = us'],
      ],
      [
        'keeps the other default when the edited one is gone',
        [notEnv, { ...notEnv, value: 'b' }],
        [{ ...notEnv, value: 'b' }],
        edit,
        ['env != b', 'env != dev'],
      ],
      [
        'keeps an edit that looks like a default you removed',
        [env, plainDev],
        [region],
        (variable) => [edit, remove].forEach((change) => change(variable)),
        ['region = eu', 'env = dev'],
      ],
      [
        'takes a new group by next to an added one',
        [byPod],
        [byPod, byNode],
        addGroupBy,
        ['pod groupBy', 'node groupBy', 'job groupBy'],
      ],
      ['replaces a group by next to an added one', [byPod], [byNode], addGroupBy, ['node groupBy', 'job groupBy']],
      ['takes a new group by next to a cleared one', [byPod], [byPod, byNode], clear, ['node groupBy']],
      ['drops a cleared group by that is gone', [byPod], [byNode], clear, ['node groupBy']],
      ['does not bring back a removed group by', [plainByPod], [plainByPod, region], remove, ['region = eu']],
    ])('%s', (_, before, after, change, expected) => {
      const definition = (defaults: Filters) => {
        const kind = filters(defaults);
        return { ...kind, spec: { ...kind.spec, enableGroupBy: true } } as VariableKind;
      };
      const previous = build(definition(before)) as AdHocFiltersVariable;
      const close = open(previous);
      change(previous);

      expect(reconcile(previous, build(definition(after)))).toBe('kept');

      const { originFilters = [], filters: ownFilters } = previous.state;
      const active = [...originFilters, ...ownFilters].filter((f) => !f.dismissedGroupBy && !f.matchAllFilter);
      expect(active.map((f) => `${f.key} ${f.operator} ${f.value}`.trim())).toEqual(expected);
      expect(ownFilters.filter((f) => f.origin || f.matchAllFilter || f.dismissedGroupBy)).toEqual([]);
      close();
    });

    it('puts back the right default when leaving the dashboard drops an edit', () => {
      const previous = build(filters([min, max])) as AdHocFiltersVariable;
      const close = open(previous);
      previous._updateFilter(previous.state.originFilters![0], { value: '5' });
      close();
      previous.restoreOriginalFilter(previous.state.originFilters![0]);

      const result = reconcilePredefinedVariable(previous, build(filters([min, max]))) as AdHocFiltersVariable;

      expect(result.state.filterExpression).toBe('latency>"1",latency<"10"');
    });

    it('does not touch the filters you added', () => {
      const previous = build(filters([env])) as AdHocFiltersVariable;
      const close = open(previous);
      add(previous);

      reconcile(previous, build(filters([region])));

      expect(previous.state.filters).toHaveLength(1);
      expect(previous.state.filters[0] === added).toBe(true);
      close();
    });
  });

  describe.each(['open', 'closed'])('when default filters without an origin changed (%s dashboard)', (dashboard) => {
    const prod = { key: 'env', operator: '=', value: 'prod' };
    const staging = { ...prod, value: 'staging' };
    const dev = { ...prod, value: 'dev' };
    const notProd = { ...prod, operator: '!=' };
    const notDev = { ...dev, operator: '!=' };
    const fixed = { ...prod, origin: 'dashboard' as const };
    const oneOf = (...values: string[]) => ({ key: 'env', operator: '=|', value: values[0], values });
    const eu = { key: 'region', operator: '=', value: 'eu' };
    const named = { ...eu, keyLabel: 'Region', valueLabels: ['Europe'] };
    const job = { key: 'job', operator: '=', value: 'api' };
    const groupByJob = { key: 'job', operator: 'groupBy', value: '' };
    const groupByHost = { ...groupByJob, key: 'host' };

    type Change = (variable: AdHocFiltersVariable) => void;
    const nothing: Change = () => {};
    const reload: Change = ({ urlSync }) => urlSync?.updateFromUrl(urlSync.getUrlState());
    const add: Change = (variable) => variable.updateFilters([...variable.state.filters, job]);
    const addCopy: Change = (variable) => variable.updateFilters([...variable.state.filters, prod]);
    const remove: Change = (variable) => variable._removeFilter(variable.state.filters[0]);
    const edit = (to: AdHocFilterWithLabels): Change => {
      return (variable) => variable._updateFilter(variable.state.filters[0], to);
    };

    type Filters = AdhocVariableSpec['filters'];
    it.each<[string, Filters, Filters, Change, Filters]>([
      ['takes the new defaults when nobody changed them', [prod, eu], [eu, staging], nothing, [eu, staging]],
      ['takes the new default when the old one was read from the URL', [prod], [staging], reload, [staging]],
      ['keeps an added filter next to the new default', [prod], [staging], add, [staging, job]],
      ['keeps an added filter when the defaults are the same', [prod, eu], [prod, eu], add, [prod, eu, job]],
      ['keeps an edited default in its place', [prod, eu], [staging, eu], edit(dev), [dev, eu]],
      ['keeps a default with another operator', [prod], [staging], edit(notProd), [notProd]],
      [
        'keeps a default with another second value',
        [oneOf('a', 'b')],
        [prod],
        edit(oneOf('a', 'c')),
        [oneOf('a', 'c')],
      ],
      ['does not bring back a removed default', [prod, eu], [staging, eu], remove, [eu]],
      ['drops a default that is gone', [prod], [], add, [job]],
      ['leaves out defaults that have an origin', [eu], [eu, fixed], add, [eu, job]],
      ['tells a group by from a filter on the same key', [groupByJob], [groupByHost], add, [groupByHost, job]],
      ['takes a new label next to an added filter', [prod, eu], [prod, named], add, [prod, named, job]],
      ['keeps a second copy of a default', [prod, eu], [staging, eu], addCopy, [prod, eu, prod]],
      ['follows a default next to one that has an origin', [fixed, notProd], [fixed, notDev], nothing, [notDev]],
    ])('%s', (_, before, after, change, expected) => {
      const previous = build(filters(before)) as AdHocFiltersVariable;
      const close = open(previous);
      change(previous);
      if (dashboard === 'closed') {
        close();
      }

      const result = reconcilePredefinedVariable(previous, build(filters(after, 'New label'))) as AdHocFiltersVariable;

      expect(result.state.label).toBe('New label');
      expect(result.state.filters).toMatchObject(expected);
      if (dashboard === 'open') {
        close();
      }
    });
  });
});
