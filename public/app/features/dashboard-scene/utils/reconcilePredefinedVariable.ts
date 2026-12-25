import { castArray, differenceWith, isEqual, omit, reject, xorWith } from 'lodash';

import {
  AdHocFiltersVariable,
  type AdHocFilterWithLabels,
  IntervalVariable,
  isGroupByFilter,
  MultiValueVariable,
  type SceneVariable,
  SwitchVariable,
  TextBoxVariable,
} from '@grafana/scenes';

import { getPredefinedOrigin } from './predefinedVariables';
import { resolveMultiValueOperatorsOnActivate } from './resolveMultiValueOperatorsOnActivate';

export function reconcilePredefinedVariable(previous: SceneVariable | undefined, next: SceneVariable): SceneVariable {
  if (!previous) {
    return next;
  }

  const isOnScreen = Boolean(previous.parent?.isActive);
  const areFilters = previous instanceof AdHocFiltersVariable && next instanceof AdHocFiltersVariable;
  if (areFilters && !isOnScreen) {
    carryAddedFiltersOver(previous, next);
    return next;
  }

  const { loading, error } = previous.state;
  if (!loading && !error && isEqual(getDefinition(previous), getDefinition(next))) {
    return previous;
  }

  if (areFilters) {
    updateOpenFilters(previous, next);
    return previous;
  }
  if (isOnScreen || !hasDefaultValue(previous) || !hasDefaultValue(next)) {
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

function carryAddedFiltersOver(from: AdHocFiltersVariable, to: AdHocFiltersVariable): void {
  const defaultGroupBys = getDefaultFilters(from).filter(isGroupByFilter);
  const filters = [...reject(from.state.filters, isGroupByFilter), ...defaultGroupBys];
  to.setState({ filters: mergeFilters(filters, from, to) });
}

function mergeFilters(filters: AdHocFilterWithLabels[], from: AdHocFiltersVariable, to: AdHocFiltersVariable) {
  const newDefaults = getDefaultFilters(to);
  const changed = xorWith(filters, getDefaultFilters(from), isSameFilter);
  if (!changed.length) {
    return newDefaults;
  }
  const isKeyChanged = (filter: AdHocFilterWithLabels) =>
    changed.some((other) => other.key === filter.key && isGroupByFilter(other) === isGroupByFilter(filter));
  return [
    ...differenceWith(reject(newDefaults, isKeyChanged), filters, isSameFilter),
    ...filters.filter((filter) => isKeyChanged(filter) || newDefaults.some((other) => isSameFilter(filter, other))),
  ];
}

function getDefaultFilters(variable: AdHocFiltersVariable): AdHocFilterWithLabels[] {
  const spec = getDefinition(variable)?.spec;
  return spec && 'filters' in spec ? reject(spec.filters, 'origin') : [];
}

function isSameFilter(a: AdHocFilterWithLabels, b: AdHocFilterWithLabels): boolean {
  const getValues = ({ value, values }: AdHocFilterWithLabels) => (values?.length ? values : [value]);
  return a.key === b.key && a.operator === b.operator && isEqual(getValues(a), getValues(b));
}

function updateOpenFilters(open: AdHocFiltersVariable, next: AdHocFiltersVariable): void {
  const isFromScope = ({ origin }: AdHocFilterWithLabels) => origin === 'scope';
  const { originFilters = [] } = open.state;

  next.urlSync?.updateFromUrl(open.urlSync?.getUrlState() ?? {});
  open.setOriginalFilters([...open.getOriginalFilters().filter(isFromScope), ...next.getOriginalFilters()]);
  open.setState({
    error: undefined,
    defaultKeys: undefined,
    ...omit(next.state, ['key', '$behaviors', 'filterExpression', 'supportsMultiValueOperators']),
    filters: mergeFilters(next.state.filters, open, next),
    originFilters: [...originFilters.filter(isFromScope), ...reject(next.state.originFilters, isFromScope)],
  });
  resolveMultiValueOperatorsOnActivate(open);
}

function carryValueOver(from: SceneVariable, to: SceneVariable): void {
  if (from instanceof MultiValueVariable && to instanceof MultiValueVariable) {
    to.setState({ value: from.state.value, text: from.state.text });
  } else if (from instanceof TextBoxVariable && to instanceof TextBoxVariable) {
    to.setState({ value: from.state.value });
  } else if (from instanceof IntervalVariable && to instanceof IntervalVariable) {
    to.setState({ value: from.state.value });
  } else if (from instanceof SwitchVariable && to instanceof SwitchVariable) {
    to.setState({ value: from.isEnabled() ? to.state.enabledValue : to.state.disabledValue });
  }
}
