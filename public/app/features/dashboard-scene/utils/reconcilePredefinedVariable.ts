import { castArray, cloneDeep, differenceWith, isEqual, omit, reject, xorWith } from 'lodash';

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

export function reconcilePredefinedVariable(previous: SceneVariable | undefined, next: SceneVariable): SceneVariable {
  if (!previous) {
    return next;
  }

  const set = previous.parent;
  const isOnScreen = set instanceof SceneVariableSet && set.isActive && set.state.variables.includes(previous);
  const areFilters = previous instanceof AdHocFiltersVariable && next instanceof AdHocFiltersVariable;

  const { loading, error } = previous.state;
  const hasLoaded = previous instanceof MultiValueVariable ? loading === false : !loading;
  const canStay = hasLoaded && !error && (!areFilters || set?.isActive !== false);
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
  const { originFilters: oldDefaults = [] } = from.state;
  const { originFilters: newDefaults = [] } = to.state;
  const edited = oldDefaults.filter((filter) => filter.restorable && !isFromScope(filter));
  const originFilters = newDefaults.map((filter) => {
    const index = edited.findIndex((other) => isSameKey(filter, other));
    return index === -1 ? filter : edited.splice(index, 1)[0];
  });
  const addedFilters = edited
    .filter((filter) => !isGroupByFilter(filter) && !filter.matchAllFilter)
    .map((filter) => omit(filter, ['origin', 'restorable']));
  return { originFilters, filters: followDefaults([...addedFilters, ...getFilters(from)], from, to) };
}

function getFilters(variable: AdHocFiltersVariable): AdHocFilterWithLabels[] {
  const { filters } = variable.state;
  const areGroupBysCleared = variable.parent?.isActive === false && !filters.some(isGroupByFilter);
  return areGroupBysCleared ? [...filters, ...getDefaultFilters(variable).filter(isGroupByFilter)] : filters;
}

function followDefaults(filters: AdHocFilterWithLabels[], from: AdHocFiltersVariable, to: AdHocFiltersVariable) {
  const newDefaults = getDefaultFilters(to);
  const changed = xorWith(filters, getDefaultFilters(from), isSameFilter);
  if (!changed.length) {
    return newDefaults;
  }
  const isKeyChanged = (filter: AdHocFilterWithLabels) => changed.some((other) => isSameKey(filter, other));
  return [
    ...differenceWith(reject(newDefaults, isKeyChanged), filters, isSameFilter),
    ...filters.filter((filter) => isKeyChanged(filter) || newDefaults.some((other) => isSameFilter(filter, other))),
  ];
}

function getDefaultFilters(variable: AdHocFiltersVariable): AdHocFilterWithLabels[] {
  const spec = getDefinition(variable)?.spec;
  return spec && 'filters' in spec ? cloneDeep(reject(spec.filters, 'origin')) : [];
}

function isFromScope({ origin }: AdHocFilterWithLabels): boolean {
  return origin === 'scope';
}

function isSameKey(a: AdHocFilterWithLabels, b: AdHocFilterWithLabels): boolean {
  return a.key === b.key && isGroupByFilter(a) === isGroupByFilter(b);
}

function isSameFilter(a: AdHocFilterWithLabels, b: AdHocFilterWithLabels): boolean {
  const getValues = ({ value, values }: AdHocFilterWithLabels) => (values?.length ? values : [value]);
  return a.key === b.key && a.operator === b.operator && isEqual(getValues(a), getValues(b));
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
