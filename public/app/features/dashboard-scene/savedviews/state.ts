import {
  type AdHocFilterWithLabels,
  AdHocFiltersVariable,
  IntervalVariable,
  isGroupByFilter,
  MultiValueVariable,
  SceneTimeRange,
  type SceneVariable,
  type SceneVariables,
  SceneVariableValueChangedEvent,
  SwitchVariable,
  TextBoxVariable,
  type VariableValue,
} from '@grafana/scenes';

import { resolveLayoutPath } from '../mutation-api/commands/layoutPathResolver';
import { type DashboardScene } from '../scene/DashboardScene';
import { type RowItem } from '../scene/layout-rows/RowItem';
import { RowsLayoutManager } from '../scene/layout-rows/RowsLayoutManager';
import { type TabItem } from '../scene/layout-tabs/TabItem';
import { TabsLayoutManager } from '../scene/layout-tabs/TabsLayoutManager';
import { type DashboardLayoutManager } from '../scene/types/DashboardLayoutManager';

import {
  type SavedDashboardViewSpec,
  type SavedViewSectionFilter,
  type SavedViewOriginFilter,
  type SavedViewTimeRange,
  type SavedViewVariable,
} from './types';

/**
 * Captures the time range and variables, including tab/row-scoped ad hoc filters when enabled.
 * `name` is left for the caller to set.
 */
export function captureSavedViewState(dashboard: DashboardScene): SavedDashboardViewSpec {
  const sectionFilters = captureSectionFilters(dashboard);
  return {
    dashboardUID: dashboard.state.uid ?? '',
    name: '',
    timeRange: captureTimeRange(dashboard),
    variables: captureVariables(dashboard.state.$variables?.state.variables ?? []),
    ...(sectionFilters ? { sectionFilters } : {}),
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

function captureVariables(variables: SceneVariable[]): SavedViewVariable[] {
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

interface SectionVariableScope {
  sectionKind: 'tab' | 'row';
  sectionKey: string;
  sectionTitle: string | undefined;
  variables: SceneVariable[];
}

/**
 * Collects each tab/row's own ad hoc variable set, keyed by layout path (e.g. "/rows/0/tabs/2"),
 * the same paths layoutPathResolver.ts resolves on apply.
 */
function collectSectionVariableScopes(layout: DashboardLayoutManager, pathSoFar: string): SectionVariableScope[] {
  const scopes: SectionVariableScope[] = [];

  if (layout instanceof RowsLayoutManager) {
    layout.state.rows.forEach((row, i) => {
      const path = pathSoFar === '/' ? `/rows/${i}` : `${pathSoFar}/rows/${i}`;
      const variables = row.state.$variables?.state.variables;
      if (variables && variables.length > 0) {
        scopes.push({ sectionKind: 'row', sectionKey: path, sectionTitle: row.state.title, variables });
      }
      scopes.push(...collectSectionVariableScopes(row.state.layout, path));
    });
  } else if (layout instanceof TabsLayoutManager) {
    layout.state.tabs.forEach((tab, i) => {
      const path = pathSoFar === '/' ? `/tabs/${i}` : `${pathSoFar}/tabs/${i}`;
      const variables = tab.state.$variables?.state.variables;
      if (variables && variables.length > 0) {
        scopes.push({ sectionKind: 'tab', sectionKey: path, sectionTitle: tab.state.title, variables });
      }
      scopes.push(...collectSectionVariableScopes(tab.state.layout, path));
    });
  }

  return scopes;
}

/**
 * Tab/row-scoped ad hoc filters. No toggle check needed: sections only get their own `$variables`
 * through toggle-gated UI.
 */
function captureSectionFilters(dashboard: DashboardScene): SavedViewSectionFilter[] | undefined {
  const sectionFilters = collectSectionVariableScopes(dashboard.state.body, '/')
    .map(({ sectionKind, sectionKey, sectionTitle, variables }) => ({
      sectionKind,
      sectionKey,
      ...(sectionTitle !== undefined ? { sectionTitle } : {}),
      variables: captureVariables(variables),
    }))
    .filter((section) => section.variables.length > 0);

  return sectionFilters.length > 0 ? sectionFilters : undefined;
}

/**
 * Applies a stored spec to the scene. Variables and section filters it omits reset to `baseline`
 * when given.
 */
export function applySavedViewState(
  dashboard: DashboardScene,
  spec: SavedDashboardViewSpec,
  baseline?: SavedDashboardViewSpec
): void {
  applyTimeRange(dashboard, spec.timeRange);
  if (dashboard.state.$variables) {
    applyVariablesToSet(dashboard.state.$variables, mergeVariablesWithBaseline(spec.variables, baseline?.variables));
  }
  applySectionFilters(dashboard, mergeSectionFiltersWithBaseline(spec.sectionFilters, baseline?.sectionFilters));
}

function mergeVariablesWithBaseline(
  spec: SavedViewVariable[],
  baseline: SavedViewVariable[] | undefined
): SavedViewVariable[] {
  if (!baseline) {
    return spec;
  }
  const byName = new Map(baseline.map((v) => [v.name, v]));
  for (const variable of spec) {
    byName.set(variable.name, variable);
  }
  return Array.from(byName.values());
}

function mergeSectionFiltersWithBaseline(
  spec: SavedViewSectionFilter[] | undefined,
  baseline: SavedViewSectionFilter[] | undefined
): SavedViewSectionFilter[] | undefined {
  if (!baseline) {
    return spec;
  }
  const bySectionKey = new Map(baseline.map((s) => [s.sectionKey, s]));
  for (const section of spec ?? []) {
    const existing = bySectionKey.get(section.sectionKey);
    bySectionKey.set(section.sectionKey, {
      ...section,
      variables: mergeVariablesWithBaseline(section.variables, existing?.variables),
    });
  }
  const merged = Array.from(bySectionKey.values());
  return merged.length > 0 ? merged : undefined;
}

/**
 * applySavedViewState for the URL path, where explicit var- or from/to params in the same URL
 * change win. Fields that changed between `before` and now were set by those params and are kept.
 */
export function applySavedViewStateAsDefault(
  dashboard: DashboardScene,
  spec: SavedDashboardViewSpec,
  before: SavedDashboardViewSpec,
  baseline?: SavedDashboardViewSpec
): void {
  const after = captureSavedViewState(dashboard);
  const variables = mergeVariablesWithBaseline(spec.variables, baseline?.variables);

  applyTimeRange(dashboard, mergeTimeRangeAsDefault(spec.timeRange, before.timeRange, after.timeRange));
  if (dashboard.state.$variables) {
    applyVariablesToSet(
      dashboard.state.$variables,
      mergeVariablesAsDefault(variables, before.variables, after.variables)
    );
  }
  applySectionFilters(
    dashboard,
    mergeSectionFiltersAsDefault(
      mergeSectionFiltersWithBaseline(spec.sectionFilters, baseline?.sectionFilters),
      before.sectionFilters,
      after.sectionFilters
    )
  );
}

function mergeTimeRangeAsDefault(
  spec: SavedViewTimeRange,
  before: SavedViewTimeRange,
  after: SavedViewTimeRange
): SavedViewTimeRange {
  // from/to/timezone are separate URL keys, so merge them independently.
  const timezone = (before.timezone ?? '') === (after.timezone ?? '') ? spec.timezone : after.timezone;
  return {
    from: before.from === after.from ? spec.from : after.from,
    to: before.to === after.to ? spec.to : after.to,
    ...(timezone ? { timezone } : {}),
  };
}

function mergeVariablesAsDefault(
  spec: SavedViewVariable[],
  before: SavedViewVariable[],
  after: SavedViewVariable[]
): SavedViewVariable[] {
  const beforeByName = new Map(before.map((v) => [v.name, v]));
  const afterByName = new Map(after.map((v) => [v.name, v]));
  // Variables missing from the live dashboard pass through; applyVariablesToSet skips them.
  return spec.filter((saved) => variableEqual(beforeByName.get(saved.name), afterByName.get(saved.name)));
}

function mergeSectionFiltersAsDefault(
  spec: SavedViewSectionFilter[] | undefined,
  before: SavedViewSectionFilter[] | undefined,
  after: SavedViewSectionFilter[] | undefined
): SavedViewSectionFilter[] | undefined {
  if (!spec) {
    return undefined;
  }
  const beforeByKey = new Map((before ?? []).map((s) => [s.sectionKey, s]));
  const afterByKey = new Map((after ?? []).map((s) => [s.sectionKey, s]));

  // Sections absent from spec are left alone, matching applySectionFilters.
  const merged = spec
    .map((section) => {
      const variables = mergeVariablesAsDefault(
        section.variables,
        beforeByKey.get(section.sectionKey)?.variables ?? [],
        afterByKey.get(section.sectionKey)?.variables ?? []
      );
      return variables.length > 0 ? { ...section, variables } : undefined;
    })
    .filter((s): s is SavedViewSectionFilter => s !== undefined);

  return merged.length > 0 ? merged : undefined;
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

function applyVariablesToSet(variableSet: SceneVariables, variables: SavedViewVariable[]): void {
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

/**
 * Applies saved section filters by layout path. Sections that no longer resolve, or whose title no
 * longer matches after layout edits, are skipped. Views without a sectionTitle skip that check.
 */
function applySectionFilters(dashboard: DashboardScene, sectionFilters: SavedViewSectionFilter[] | undefined): void {
  if (!sectionFilters) {
    return;
  }

  for (const section of sectionFilters) {
    let item: RowItem | TabItem | undefined;
    try {
      item = resolveLayoutPath(dashboard.state.body, section.sectionKey).item;
    } catch {
      continue;
    }
    if (section.sectionTitle !== undefined && item?.state.title !== section.sectionTitle) {
      continue;
    }
    if (item?.state.$variables) {
      applyVariablesToSet(item.state.$variables, section.variables);
    }
  }
}

/**
 * Whether applying `stored` would change the dashboard, using applySavedViewState's rules:
 * omitted variables and section filters reset to `baseline`, a missing timezone is left alone.
 */
export function getSavedViewDiff(
  current: SavedDashboardViewSpec,
  stored: SavedDashboardViewSpec,
  baseline?: SavedDashboardViewSpec
): boolean {
  if (timeRangeDiffers(current.timeRange, stored.timeRange)) {
    return true;
  }
  if (variablesDiffer(current.variables, mergeVariablesWithBaseline(stored.variables, baseline?.variables))) {
    return true;
  }
  return sectionFiltersDiffer(
    current.sectionFilters,
    mergeSectionFiltersWithBaseline(stored.sectionFilters, baseline?.sectionFilters)
  );
}

function timeRangeDiffers(current: SavedViewTimeRange, stored: SavedViewTimeRange): boolean {
  if (current.from !== stored.from || current.to !== stored.to) {
    return true;
  }
  return stored.timezone !== undefined && (current.timezone ?? '') !== stored.timezone;
}

function variablesDiffer(current: SavedViewVariable[], expected: SavedViewVariable[]): boolean {
  const currentByName = new Map(current.map((v) => [v.name, v]));
  return expected.some((variable) => {
    const live = currentByName.get(variable.name);
    return live !== undefined && !variableEqual(live, variable);
  });
}

function sectionFiltersDiffer(
  current: SavedViewSectionFilter[] | undefined,
  expected: SavedViewSectionFilter[] | undefined
): boolean {
  const currentByKey = new Map((current ?? []).map((s) => [s.sectionKey, s]));
  return (expected ?? []).some((section) => {
    const live = currentByKey.get(section.sectionKey);
    if (!live || (section.sectionTitle !== undefined && live.sectionTitle !== section.sectionTitle)) {
      // Apply skips this section too, so it can't make the view dirty.
      return false;
    }
    return variablesDiffer(live.variables, section.variables);
  });
}

// Compares selections, not objects: server copies can differ in key order and "a" vs ["a"].
function variableEqual(a: SavedViewVariable | undefined, b: SavedViewVariable | undefined): boolean {
  if (!a || !b) {
    return a === b;
  }
  if (a.filters || b.filters || a.originFilters || b.originFilters) {
    return (
      JSON.stringify(normalizeFilters(a.filters)) === JSON.stringify(normalizeFilters(b.filters)) &&
      JSON.stringify(normalizeOriginFilters(a.originFilters)) ===
        JSON.stringify(normalizeOriginFilters(b.originFilters))
    );
  }
  return JSON.stringify(normalizeValue(a.value)) === JSON.stringify(normalizeValue(b.value));
}

function normalizeFilters(filters: SavedViewVariable['filters']) {
  return (filters ?? []).map(({ key, operator, value, values }) => ({ key, operator, value, values: values ?? [] }));
}

function normalizeOriginFilters(filters: SavedViewVariable['originFilters']) {
  return (filters ?? [])
    .map(({ key, operator, value, values, dismissed }) => ({
      key,
      operator,
      value,
      values: values ?? [],
      dismissed: Boolean(dismissed),
    }))
    .sort((a, b) => compareStrings(`${a.key}|${a.operator}`, `${b.key}|${b.operator}`));
}

function compareStrings(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

function normalizeValue(value: SavedViewVariable['value']): unknown[] {
  if (value === undefined) {
    return [];
  }
  return Array.isArray(value) ? value : [value];
}
