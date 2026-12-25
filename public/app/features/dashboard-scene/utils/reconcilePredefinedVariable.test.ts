import { waitFor } from '@testing-library/react';

import {
  type AdHocFiltersVariable,
  type AdHocFilterWithLabels,
  ConstantVariable,
  type CustomVariable,
  type IntervalVariable,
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
  defaultSwitchVariableSpec,
  defaultTextVariableSpec,
  type VariableKind,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';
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
      ['text', () => text('a')],
      ['interval', () => interval('1m,5m', '1m')],
      ['switch', () => toggle('false')],
      ['constant', () => constant('a')],
    ])('keeps the %s variable', (_, definition) => {
      const previous = build(definition());

      expect(reconcile(previous, build(definition()))).toBe('kept');
    });

    it('keeps the filters while the dashboard is open', () => {
      const definition = () => filters([{ key: 'env', operator: '=', value: 'prod', origin: 'dashboard' }]);
      const previous = build(definition());
      const close = open(previous);

      expect(reconcile(previous, build(definition()))).toBe('kept');
      close();
    });

    it('keeps the added filters, and brings back the default group by that leaving the dashboard cleared', () => {
      const definition = () => filters([{ key: 'job', operator: 'groupBy', value: '' }]);
      const previous = build(definition()) as AdHocFiltersVariable;
      previous.updateFilters([...previous.state.filters, { key: 'env', operator: '=', value: 'prod' }]);
      previous.restoreOriginalGroupBy();
      expect(previous.state.filters.map((f) => f.key)).toEqual(['env']);

      const next = reconcilePredefinedVariable(previous, build(definition())) as AdHocFiltersVariable;

      expect(next.state.filters.map((f) => f.key)).toEqual(['env', 'job']);
      expect(next.state.filterExpression).toBe('env="prod"');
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
  ])('replaces a variable that %s, so that it is loaded again', (_, state) => {
    const previous = build(custom('a,b', 'a')) as CustomVariable;
    previous.changeValueTo('b', 'b');
    previous.setState(state);
    const next = build(custom('a,b', 'a'));

    expect(reconcile(previous, next)).toBe('replaced');
    expect(next.getValue()).toBe('b');
  });

  describe('when the definition changed', () => {
    it('keeps the picked dropdown option', () => {
      const previous = build(custom('a,b', 'a')) as CustomVariable;
      previous.changeValueTo('b', 'b');
      const next = build(custom('a,b,c', 'a'));

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next.state).toMatchObject({ query: 'a,b,c', value: 'b', text: 'b' });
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

    it('takes the new value of a constant', () => {
      const next = build(constant('b'));

      expect(reconcile(build(constant('a')), next)).toBe('replaced');
      expect(next).toBeInstanceOf(ConstantVariable);
      expect(next.getValue()).toBe('b');
    });

    it('starts from the new default when the variable type changed', () => {
      const previous = build(text('a')) as TextBoxVariable;
      previous.setValue('typed');
      const next = build(custom('x,y', 'x'));

      expect(reconcile(previous, next)).toBe('replaced');
      expect(next.state).toMatchObject({ value: 'x' });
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
    ])('uses the new default for a %s variable nobody changed', (_, before, after, expected) => {
      const next = build(after);

      expect(reconcile(build(before), next)).toBe('replaced');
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

  describe.each(['open', 'closed'])('when default filters without an origin changed (%s dashboard)', (dashboard) => {
    const prod = { key: 'env', operator: '=', value: 'prod' };
    const staging = { ...prod, value: 'staging' };
    const dev = { ...prod, value: 'dev' };
    const notProd = { ...prod, operator: '!=' };
    const oneOf = (...values: string[]) => ({ key: 'env', operator: '=|', value: values[0], values });
    const eu = { key: 'region', operator: '=', value: 'eu' };
    const job = { key: 'job', operator: '=', value: 'api' };
    const groupByJob = { key: 'job', operator: 'groupBy', value: '' };
    const groupByHost = { ...groupByJob, key: 'host' };

    type Change = (variable: AdHocFiltersVariable) => void;
    const nothing: Change = () => {};
    const reload: Change = ({ urlSync }) => urlSync?.updateFromUrl(urlSync.getUrlState());
    const add: Change = (variable) => variable.updateFilters([...variable.state.filters, job]);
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
      ['leaves out defaults that have an origin', [prod], [prod, { ...eu, origin: 'dashboard' }], add, [prod, job]],
      ['tells a group by from a filter on the same key', [groupByJob], [groupByHost], add, [groupByHost, job]],
    ])('%s', (_, before, after, change, expected) => {
      const previous = build(filters(before)) as AdHocFiltersVariable;
      const close = dashboard === 'open' ? open(previous) : undefined;
      change(previous);

      const result = reconcilePredefinedVariable(previous, build(filters(after, 'New label'))) as AdHocFiltersVariable;

      expect(result.state.label).toBe('New label');
      expect(result.state.filters).toMatchObject(expected);
      close?.();
    });
  });
});
