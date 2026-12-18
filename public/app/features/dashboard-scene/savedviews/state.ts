import {
  type AdHocFilterWithLabels,
  AdHocFiltersVariable,
  IntervalVariable,
  isGroupByFilter,
  MultiValueVariable,
  SceneTimeRange,
  type SceneVariable,
  SceneVariableValueChangedEvent,
  SwitchVariable,
  TextBoxVariable,
  type VariableValue,
} from '@grafana/scenes';

import { type DashboardScene } from '../scene/DashboardScene';

import {
  type SavedDashboardViewSpec,
  type SavedViewOriginFilter,
  type SavedViewTimeRange,
  type SavedViewVariable,
} from './types';

/** Captures the time range and dashboard-level variables. `name` is left for the caller to set. */
export function captureSavedViewState(dashboard: DashboardScene): SavedDashboardViewSpec {
  return {
    dashboardUID: dashboard.state.uid ?? '',
    name: '',
    timeRange: captureTimeRange(dashboard),
    variables: captureVariables(dashboard),
  };
}

function captureTimeRange(dashboard: DashboardScene): SavedViewTimeRange {
  const $timeRange = dashboard.state.$timeRange;
  const timezone = $timeRange?.state.timeZone;

  return {
    from: $timeRange?.state.from ?? 'now-6h',
    to: $timeRange?.state.to ?? 'now',
    ...(timezone ? { timezone } : {}),
  };
}

function captureVariables(dashboard: DashboardScene): SavedViewVariable[] {
  const variables = dashboard.state.$variables?.state.variables ?? [];
  return variables.map(captureVariable).filter((v): v is SavedViewVariable => v !== undefined);
}

function captureVariable(variable: SceneVariable): SavedViewVariable | undefined {
  if (variable instanceof AdHocFiltersVariable) {
    return {
      name: variable.state.name,
      type: variable.state.type,
      filters: variable.state.filters.map(({ key, operator, value, values, keyLabel, valueLabels }) => ({
        key,
        operator,
        value,
        ...(values ? { values } : {}),
        ...(keyLabel !== undefined ? { keyLabel } : {}),
        ...(valueLabels ? { valueLabels } : {}),
      })),
      ...captureOriginFilters(variable),
    };
  }
  if (variable instanceof MultiValueVariable) {
    const value = toStoredValue(variable.state.value);
    return value === undefined ? undefined : { name: variable.state.name, type: variable.state.type, value };
  }
  if (
    variable instanceof IntervalVariable ||
    variable instanceof TextBoxVariable ||
    variable instanceof SwitchVariable
  ) {
    return { name: variable.state.name, type: variable.state.type, value: variable.state.value };
  }
  // Constants can't be changed from the dashboard, so they aren't captured.
  return undefined;
}

// Edits to a dashboard's default filters and group-bys live in originFilters, not filters.
function captureOriginFilters(variable: AdHocFiltersVariable): { originFilters?: SavedViewOriginFilter[] } {
  const edited = (variable.state.originFilters ?? []).filter(isEditedDashboardDefault);
  if (edited.length === 0) {
    return {};
  }
  return {
    originFilters: edited.map(({ key, operator, value, values, dismissedGroupBy }) => ({
      key,
      operator,
      value,
      ...(values ? { values } : {}),
      ...(dismissedGroupBy ? { dismissed: true } : {}),
    })),
  };
}

// Scope-origin filters follow the selected scopes, not the view.
function isEditedDashboardDefault(filter: AdHocFilterWithLabels): boolean {
  if (filter.origin !== 'dashboard') {
    return false;
  }
  return isGroupByFilter(filter) ? Boolean(filter.dismissedGroupBy) : Boolean(filter.restorable);
}

// The schema stores strings only; a custom formatter value has no string form to restore from.
function toStoredValue(value: VariableValue): string | string[] | undefined {
  const values = Array.isArray(value) ? value : [value];
  const stored = values.filter(isScalar).map(String);
  if (stored.length !== values.length) {
    return undefined;
  }
  return Array.isArray(value) ? stored : stored[0];
}

function isScalar(value: unknown): value is string | number | boolean {
  return typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean';
}

/** The inverse of captureSavedViewState — pushes a stored view's spec onto a live scene. */
export function applySavedViewState(dashboard: DashboardScene, spec: SavedDashboardViewSpec): void {
  applyTimeRange(dashboard, spec.timeRange);
  applyVariables(dashboard, spec.variables);
}

function applyTimeRange(dashboard: DashboardScene, timeRange: SavedViewTimeRange): void {
  const $timeRange = dashboard.state.$timeRange;
  if (!($timeRange instanceof SceneTimeRange)) {
    return;
  }

  // Only changed keys go in: onTimeZoneChange always sets state, which re-runs every query, and
  // updateFromUrl sets range and timezone in one update, validates them, and adds no history entry.
  const changed: Record<string, string> = {};
  if (timeRange.from !== $timeRange.state.from) {
    changed.from = timeRange.from;
  }
  if (timeRange.to !== $timeRange.state.to) {
    changed.to = timeRange.to;
  }
  if (timeRange.timezone && timeRange.timezone !== $timeRange.state.timeZone) {
    changed.timezone = timeRange.timezone;
  }
  if (Object.keys(changed).length > 0) {
    $timeRange.updateFromUrl(changed);
  }
}

function applyVariables(dashboard: DashboardScene, variables: SavedViewVariable[]): void {
  const variableSet = dashboard.state.$variables;
  if (!variableSet) {
    return;
  }

  for (const saved of variables) {
    const target = variableSet.getByName(saved.name);
    if (target) {
      applyVariable(target, saved);
    }
  }
}

function applyVariable(target: SceneVariable, saved: SavedViewVariable): void {
  if (target instanceof AdHocFiltersVariable && saved.type === 'adhoc') {
    applyOriginFilters(target, saved.originFilters ?? []);
    // The server omits an empty filters list, so a missing one means "no filters".
    // updateFilters, not setState, so SceneVariableValueChangedEvent reaches dependent panels.
    target.updateFilters(saved.filters ?? []);
    return;
  }
  if (saved.value === undefined) {
    return;
  }
  if (target instanceof MultiValueVariable) {
    target.changeValueTo(saved.value);
  } else if (target instanceof TextBoxVariable || target instanceof SwitchVariable) {
    target.setValue(String(saved.value));
  } else if (target instanceof IntervalVariable && typeof saved.value === 'string') {
    // Unlike the setters above, interval doesn't skip an unchanged value, and a published change
    // re-runs every dependent panel.
    if (saved.value !== target.state.value) {
      target.setState({ value: saved.value });
      target.publishEvent(new SceneVariableValueChangedEvent(target), true);
    }
  }
}

/**
 * Resets the dashboard's default filters and group-bys, then applies the view's edits to them, so a
 * default the view doesn't mention ends up at the dashboard's own value.
 */
function applyOriginFilters(target: AdHocFiltersVariable, stored: SavedViewOriginFilter[]): void {
  if (!target.state.originFilters?.some((filter) => filter.origin === 'dashboard')) {
    return;
  }

  if (target.isGroupByRestorable()) {
    target.restoreOriginalGroupBy();
  }
  // Each restore replaces the filter object, so look it up again every time.
  const editedKeys = target.state.originFilters
    .filter((filter) => filter.origin === 'dashboard' && filter.restorable && !isGroupByFilter(filter))
    .map((filter) => filter.key);
  for (const key of editedKeys) {
    const current = findDashboardDefault(target, key, false);
    if (current) {
      target.restoreOriginalFilter(current);
    }
  }

  for (const edit of stored) {
    const isGroupBy = edit.operator === 'groupBy';
    const current = findDashboardDefault(target, edit.key, isGroupBy);
    if (!current) {
      continue;
    }
    if (isGroupBy) {
      if (edit.dismissed) {
        dismissDefaultGroupBy(target, current);
      }
    } else {
      // No public setter for editing a default; this is the path the filter UI itself takes.
      target._updateFilter(current, {
        operator: edit.operator,
        value: edit.value,
        values: edit.values,
        valueLabels: edit.values ?? [edit.value],
      });
    }
  }
}

function findDashboardDefault(target: AdHocFiltersVariable, key: string, groupBy: boolean) {
  return target.state.originFilters?.find(
    (filter) => filter.origin === 'dashboard' && filter.key === key && isGroupByFilter(filter) === groupBy
  );
}

// Mirrors what removing a default group-by in the UI does, without its interaction callbacks.
function dismissDefaultGroupBy(target: AdHocFiltersVariable, filter: AdHocFilterWithLabels): void {
  target.setState({
    originFilters: (target.state.originFilters ?? []).map((f) => {
      if (f === filter) {
        return { ...f, dismissedGroupBy: true, restorable: true };
      }
      return isGroupByFilter(f) && f.origin && !f.dismissedGroupBy ? { ...f, restorable: true } : f;
    }),
  });
}

/** True if `current` differs from `stored` in time range or any captured variable. */
export function getSavedViewDiff(current: SavedDashboardViewSpec, stored: SavedDashboardViewSpec): boolean {
  if (timeRangeDiffers(current.timeRange, stored.timeRange)) {
    return true;
  }
  return variablesDiffer(current.variables, stored.variables);
}

function timeRangeDiffers(a: SavedViewTimeRange, b: SavedViewTimeRange): boolean {
  return a.from !== b.from || a.to !== b.to || (a.timezone ?? '') !== (b.timezone ?? '');
}

function variablesDiffer(current: SavedViewVariable[], stored: SavedViewVariable[]): boolean {
  if (current.length !== stored.length) {
    return true;
  }

  const storedByName = new Map(stored.map((v) => [v.name, v]));
  return current.some((variable) => {
    const other = storedByName.get(variable.name);
    return !other || !variableEqual(variable, other);
  });
}

// Safe because both sides come from captureVariable's fixed field order.
function variableEqual(a: SavedViewVariable, b: SavedViewVariable): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}
