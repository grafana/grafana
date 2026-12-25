import { castArray, cloneDeep, differenceWith, isEqual, omit, partition, reject } from 'lodash';

import {
  AdHocFiltersVariable,
  type AdHocFilterWithLabels,
  IntervalVariable,
  isGroupByFilter,
  MultiValueVariable,
  type SceneVariable,
  SceneVariableSet,
  SceneVariableValueChangedEvent,
  SwitchVariable,
  TextBoxVariable,
} from '@grafana/scenes';

import { getPredefinedOrigin } from './predefinedVariables';
import { resolveMultiValueOperatorsOnActivate } from './resolveMultiValueOperatorsOnActivate';

interface CurrentDefault {
  original: AdHocFilterWithLabels;
  current: AdHocFilterWithLabels;
  isEdited: boolean;
}

export function reconcilePredefinedVariable(previous: SceneVariable | undefined, next: SceneVariable): SceneVariable {
  if (!previous) {
    return next;
  }

  const set = previous.parent;
  const isOnScreen = set instanceof SceneVariableSet && set.isActive && set.state.variables.includes(previous);
  const areFilters = previous instanceof AdHocFiltersVariable && next instanceof AdHocFiltersVariable;

  const { loading, error } = previous.state;
  const hasLoaded = previous instanceof MultiValueVariable ? loading === false : !loading;
  const canStay = hasLoaded && !error && !(areFilters && isDashboardClosed(previous));
  if (canStay && isEqual(getDefinition(previous), getDefinition(next))) {
    return previous;
  }

  if (areFilters && isOnScreen) {
    updateFiltersInPlace(previous, next);
    return previous;
  }
  if (areFilters) {
    next.setState(mergeFilters(previous, next));
  } else if (isOnScreen || !hasDefaultValue(previous) || !hasDefaultValue(next)) {
    carryValueOver(previous, next);
  }
  return next;
}

function isDashboardClosed({ parent }: SceneVariable): boolean {
  return parent?.isActive === false;
}

function getDefinition(variable: SceneVariable) {
  const { definition, defaultCurrent } = getPredefinedOrigin(variable.state.origin) ?? {};
  return (
    definition && { ...definition, spec: { ...definition.spec, ...(defaultCurrent && { current: defaultCurrent }) } }
  );
}

function hasDefaultValue(variable: SceneVariable): boolean {
  const spec = getDefinition(variable)?.spec;
  if (!spec || !('current' in spec) || !('value' in variable.state)) {
    return false;
  }
  const defaultValue = typeof spec.current === 'string' ? spec.current : spec.current?.value;
  return isEqual(castArray(variable.state.value), castArray(defaultValue));
}

function mergeFilters(from: AdHocFiltersVariable, to: AdHocFiltersVariable) {
  const { originFilters, editsWithoutDefault } = mergeDefaults(from, to);
  const filters = followDefaults(editsWithoutDefault, from, to);
  const isSameSource = isEqual(from.state.datasource, to.state.datasource);
  const shown = [...from.state.filters, ...(from.state.originFilters ?? []), ...editsWithoutDefault];
  const notApplicable = isSameSource ? shown.filter((filter) => filter.nonApplicable) : [];
  return {
    originFilters: keepApplicability(originFilters, notApplicable),
    filters: keepApplicability(filters, notApplicable),
  };
}

function mergeDefaults(from: AdHocFiltersVariable, to: AdHocFiltersVariable) {
  const { originFilters: newDefaults = [] } = to.state;
  const unmatched = getCurrentDefaults(from);
  const matches = new Map<AdHocFilterWithLabels, CurrentDefault>();
  for (const isMatch of [isSameFilter, isSameOperator, isSameKey]) {
    for (const filter of newDefaults) {
      const match = !matches.has(filter) && take(unmatched, ({ original }) => isMatch(filter, original));
      if (match) {
        matches.set(filter, match);
      }
    }
  }
  const originFilters = newDefaults.map((filter) => {
    const match = matches.get(filter);
    return match?.isEdited ? match.current : filter;
  });
  const editsWithoutDefault = unmatched
    .filter(({ current, isEdited }) => isEdited && !isGroupByFilter(current) && !current.matchAllFilter)
    .map(({ current }) => omit(current, ['origin', 'restorable']));
  return { originFilters, editsWithoutDefault };
}

function getCurrentDefaults(variable: AdHocFiltersVariable): CurrentDefault[] {
  const [defaults] = getDefaultFilters(variable);
  const unused = defaults.filter(({ operator, value }) => operator && value);
  return reject(variable.state.originFilters, isFromScope).map((current) => {
    const original = take(unused, (filter) => isSameKey(filter, current)) ?? current;
    const possibleOriginals = isDashboardClosed(variable) ? defaults : [original];
    const isEdited = Boolean(current.restorable) || !possibleOriginals.some((filter) => isSameFilter(filter, current));
    return { original, current, isEdited };
  });
}

function followDefaults(edits: AdHocFilterWithLabels[], from: AdHocFiltersVariable, to: AdHocFiltersVariable) {
  const filters = getFilters(from);
  const [, oldDefaults] = getDefaultFilters(from);
  const [, newDefaults] = getDefaultFilters(to);
  const changed = [...edits, ...subtract(filters, oldDefaults), ...subtract(oldDefaults, filters)];
  if (!changed.length) {
    return newDefaults;
  }
  const isKeyChanged = (filter: AdHocFilterWithLabels) => changed.some((other) => isSameKey(filter, other));
  return [
    ...differenceWith(reject(newDefaults, isKeyChanged), filters, isSameFilter),
    ...edits,
    ...filters.flatMap((filter) =>
      isKeyChanged(filter) ? filter : (newDefaults.find((other) => isSameFilter(filter, other)) ?? [])
    ),
  ];
}

function keepApplicability(filters: AdHocFilterWithLabels[], notApplicable: AdHocFilterWithLabels[]) {
  return filters.map((filter) => {
    const source = notApplicable.find((other) => isSameKey(filter, other) && filter.origin === other.origin);
    if (filter.matchAllFilter || Boolean(source) === Boolean(filter.nonApplicable)) {
      return filter;
    }
    return { ...filter, nonApplicable: source?.nonApplicable, nonApplicableReason: source?.nonApplicableReason };
  });
}

function getFilters(variable: AdHocFiltersVariable): AdHocFilterWithLabels[] {
  const { filters } = variable.state;
  const areGroupBysCleared = isDashboardClosed(variable) && !filters.some(isGroupByFilter);
  return areGroupBysCleared ? [...filters, ...getDefaultFilters(variable)[1].filter(isGroupByFilter)] : filters;
}

function getDefaultFilters(variable: AdHocFiltersVariable): [AdHocFilterWithLabels[], AdHocFilterWithLabels[]] {
  const spec = getDefinition(variable)?.spec;
  return partition(spec && 'filters' in spec ? cloneDeep(spec.filters) : [], 'origin');
}

function subtract(filters: AdHocFilterWithLabels[], others: AdHocFilterWithLabels[]): AdHocFilterWithLabels[] {
  const rest = [...filters];
  others.forEach((other) => take(rest, (filter) => isSameFilter(filter, other)));
  return rest;
}

function take<T>(list: T[], isMatch: (item: T) => boolean): T | undefined {
  const index = list.findIndex(isMatch);
  return index === -1 ? undefined : list.splice(index, 1)[0];
}

function isFromScope({ origin }: AdHocFilterWithLabels): boolean {
  return origin === 'scope';
}

function isSameKey(a: AdHocFilterWithLabels, b: AdHocFilterWithLabels): boolean {
  return a.key === b.key && isGroupByFilter(a) === isGroupByFilter(b);
}

function isSameOperator(a: AdHocFilterWithLabels, b: AdHocFilterWithLabels): boolean {
  return a.key === b.key && a.operator === b.operator;
}

function isSameFilter(a: AdHocFilterWithLabels, b: AdHocFilterWithLabels): boolean {
  const getValues = ({ value, values }: AdHocFilterWithLabels) => (values?.length ? values : [value]);
  return isSameOperator(a, b) && isEqual(getValues(a), getValues(b));
}

function updateFiltersInPlace(open: AdHocFiltersVariable, next: AdHocFiltersVariable): void {
  const { datasource, filterExpression, originFilters = [] } = open.state;
  const merged = mergeFilters(open, next);

  open.setOriginalFilters([...open.getOriginalFilters().filter(isFromScope), ...next.getOriginalFilters()]);
  open.setState({
    error: undefined,
    defaultKeys: undefined,
    ...omit(next.state, ['key', '$behaviors', 'filterExpression', 'supportsMultiValueOperators']),
    filters: merged.filters,
    originFilters: [...originFilters.filter(isFromScope), ...merged.originFilters],
  });
  if (!isEqual(datasource, open.state.datasource) && filterExpression === open.state.filterExpression) {
    open.publishEvent(new SceneVariableValueChangedEvent(open), true);
  }
  resolveMultiValueOperatorsOnActivate(open);
  open._verifyApplicability();
}

function carryValueOver(from: SceneVariable, to: SceneVariable): void {
  if (from instanceof MultiValueVariable && to instanceof MultiValueVariable) {
    const { value, text } = from.state;
    const [firstValue = ''] = castArray(value);
    const [firstText = ''] = castArray(text);
    to.setState(to.state.isMulti ? { value, text } : { value: firstValue, text: firstText });
  } else if (from instanceof TextBoxVariable && to instanceof TextBoxVariable) {
    to.setState({ value: from.state.value });
  } else if (from instanceof IntervalVariable && to instanceof IntervalVariable) {
    to.setState({ value: from.state.value });
  } else if (from instanceof SwitchVariable && to instanceof SwitchVariable) {
    to.setState({ value: from.isEnabled() ? to.state.enabledValue : to.state.disabledValue });
  }
}
