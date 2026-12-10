import { type VariableKind } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { AnnoKeyUseCrossDashboardVariables } from 'app/features/apiserver/types';

import {
  getIntervalVariableIntervals,
  getIntervalVariableStartingValue,
  getTextVariableStartingValue,
} from '../serialization/v2VariableStartingValue';
import { getVariableName } from '../variables/utils';

import { getPredefinedOrigin, type PredefinedVariableCurrent, toControlSourceRef } from './predefinedVariables';

export type PredefinedVariableResolutionInput = {
  annotations?: Record<string, string | undefined> | null;
  /** Names of the dashboard's own variables, which shadow predefined ones with the same name. */
  localVariableNames?: Iterable<string>;
};

export type ScopeSelection = 'all' | 'none' | string[];

/**
 * A value this dashboard saved for one predefined variable. It records which variable it was
 * saved for, so a folder variable that later shadows a global of the same name — or the same
 * name in another folder after a move — does not pick up a selection made for a different one.
 */
export type PredefinedVariableValue = PredefinedVariableCurrent &
  ({ origin: 'global' } | { origin: 'folder'; folderUid: string });

export type UseCrossDashboardVariables = {
  global: ScopeSelection;
  folder: ScopeSelection;
  /** Per-dashboard overrides of the definition's `current`, keyed by variable name. */
  values?: Record<string, PredefinedVariableValue>;
};

/** Coarse injection mode for load analytics and save-diff labels. */
export type GlobalVariablesMode = 'none' | 'all' | 'global' | 'folder';

export type PredefinedVariableScope = 'global' | 'folder';

/**
 * Map a persisted selection to a coarse mode.
 *
 * - Missing annotation (`undefined`) → `none` (not opted in)
 * - Both scopes `"none"` → `none`
 * - Both scopes `"all"` → `all`
 * - Global `"all"` + folder `"none"` → `global`
 * - Global `"none"` + folder `"all"` → `folder`
 * - Name lists or mixed combinations → `undefined` (not a coarse All/None/scope label)
 */
export function getGlobalVariablesMode(
  selection: UseCrossDashboardVariables | undefined
): GlobalVariablesMode | undefined {
  if (selection === undefined) {
    return 'none';
  }

  const global = normalizeScopeSelection(selection.global);
  const folder = normalizeScopeSelection(selection.folder);

  if (global === 'none' && folder === 'none') {
    return 'none';
  }
  if (global === 'all' && folder === 'all') {
    return 'all';
  }
  if (global === 'all' && folder === 'none') {
    return 'global';
  }
  if (global === 'none' && folder === 'all') {
    return 'folder';
  }
  return undefined;
}

/** Count injected variables by predefined origin for load analytics. */
export function countPredefinedVariableOrigins(variables: VariableKind[]): {
  global_count: number;
  folder_count: number;
  total_count: number;
} {
  let global_count = 0;
  let folder_count = 0;
  for (const variable of variables) {
    const origin = getPredefinedOrigin(variable.spec.origin);
    if (origin?.type === 'global') {
      global_count += 1;
    } else if (origin?.type === 'folder') {
      folder_count += 1;
    }
  }
  return { global_count, folder_count, total_count: global_count + folder_count };
}

/**
 * Parse `grafana.app/useCrossDashboardVariables`.
 *
 * - Missing / empty annotation → `undefined` (not opted in; inject none)
 * - Present but invalid JSON / non-object / invalid field → `undefined`
 * - Missing scope field → `"none"` for that scope
 * - Empty name array → `"none"`
 */
export function parseUseCrossDashboardVariables(
  annotations?: Record<string, string | undefined> | null
): UseCrossDashboardVariables | undefined {
  const raw = annotations?.[AnnoKeyUseCrossDashboardVariables];
  if (raw === undefined || raw === null || raw === '') {
    return undefined;
  }

  try {
    const parsed: unknown = JSON.parse(raw);
    if (!isJsonObject(parsed)) {
      return undefined;
    }

    const global = parseScopeSelection(parsed.global);
    const folder = parseScopeSelection(parsed.folder);
    if (global === undefined || folder === undefined) {
      return undefined;
    }

    const values = parsePredefinedVariableValues(parsed.values);
    return values ? { global, folder, values } : { global, folder };
  } catch {
    return undefined;
  }
}

/**
 * Serialize a selection. Both scopes `"none"` (including empty arrays) omit the annotation.
 */
export function serializeUseCrossDashboardVariables(selection: UseCrossDashboardVariables): string | undefined {
  const global = normalizeScopeSelection(selection.global);
  const folder = normalizeScopeSelection(selection.folder);
  if (global === 'none' && folder === 'none') {
    return undefined;
  }
  const values = normalizePredefinedVariableValues(selection);
  return JSON.stringify(values ? { global, folder, values } : { global, folder });
}

/** Write or delete the annotation on a mutable annotation map. */
export function writeUseCrossDashboardVariables(
  annotations: Record<string, string>,
  selection: UseCrossDashboardVariables
): void {
  // Stop re-persisting the unread denylist this annotation replaced.
  delete annotations['grafana.app/ignorePredefinedVariables'];

  const serialized = serializeUseCrossDashboardVariables(selection);
  if (serialized === undefined) {
    delete annotations[AnnoKeyUseCrossDashboardVariables];
  } else {
    annotations[AnnoKeyUseCrossDashboardVariables] = serialized;
  }
}

export function isScopeNameSelected(scope: ScopeSelection, name: string): boolean {
  if (scope === 'all') {
    return true;
  }
  if (scope === 'none') {
    return false;
  }
  return scope.includes(name);
}

/**
 * Toggle one name in a scope. Checking stays a name array — `"all"` is only written by
 * the All checkbox (`setScopeAll`). Unchecking from `"all"` writes the remaining names.
 */
export function toggleScopeName(
  scope: ScopeSelection,
  name: string,
  checked: boolean,
  allNamesInScope: string[]
): ScopeSelection {
  if (checked) {
    if (scope === 'all') {
      return 'all';
    }
    const names = scope === 'none' ? [] : [...scope];
    if (!names.includes(name)) {
      names.push(name);
    }
    return names.length === 0 ? 'none' : names;
  }

  const names = scope === 'all' ? [...allNamesInScope] : scope === 'none' ? [] : [...scope];
  const next = names.filter((n) => n !== name);
  return next.length === 0 ? 'none' : next;
}

/** Write `"all"` or `"none"` for a scope (All checkbox). */
export function setScopeAll(checked: boolean): ScopeSelection {
  return checked ? 'all' : 'none';
}

/**
 * Opt the names shown in a partial picker in or out without rewriting the rest of the scope.
 *
 * A stored `"all"` stays `"all"` when the picker hides some names, so those variables —
 * including ones added later — keep arriving. Unchecking still removes the shown names
 * from an explicit list, and from the other scope's explicit list, so a same-named
 * filter does not stay selected after All is cleared.
 */
export function setShownScopeNames(
  selection: UseCrossDashboardVariables,
  scope: PredefinedVariableScope,
  shownNames: string[],
  allNamesInScope: string[],
  checked: boolean
): UseCrossDashboardVariables {
  if (checked) {
    const current = selection[scope];
    if (current === 'all') {
      return selection;
    }
    const names = current === 'none' ? [] : [...current];
    for (const name of shownNames) {
      if (!names.includes(name)) {
        names.push(name);
      }
    }
    const coversScope = allNamesInScope.length > 0 && allNamesInScope.every((name) => names.includes(name));
    return {
      ...selection,
      [scope]: coversScope ? 'all' : names.length === 0 ? 'none' : names,
    };
  }

  const current = selection[scope];
  const hiddenNamesRemain = current === 'all' && allNamesInScope.some((name) => !shownNames.includes(name));
  if (hiddenNamesRemain) {
    return selection;
  }

  const nextScope = removeShownNames(current, shownNames);
  return withValues(
    {
      global: scope === 'global' ? nextScope : dropShownNames(selection.global, shownNames),
      folder: scope === 'folder' ? nextScope : dropShownNames(selection.folder, shownNames),
    },
    selection.values
  );
}

/**
 * Apply a per-name checkbox to the full selection.
 *
 * Unchecking drops the name from both scopes so a folder variable that shadowed a
 * selected global does not stay opted in via the leftover global name.
 */
export function toggleSelectionName(
  selection: UseCrossDashboardVariables,
  scope: PredefinedVariableScope,
  name: string,
  checked: boolean,
  allNamesInScope: string[]
): UseCrossDashboardVariables {
  if (checked) {
    return {
      ...selection,
      [scope]: toggleScopeName(selection[scope], name, true, allNamesInScope),
    };
  }

  return withValues(
    {
      global:
        scope === 'global'
          ? toggleScopeName(selection.global, name, false, allNamesInScope)
          : dropListedName(selection.global, name),
      folder:
        scope === 'folder'
          ? toggleScopeName(selection.folder, name, false, allNamesInScope)
          : dropListedName(selection.folder, name),
    },
    selection.values
  );
}

/**
 * Whether a variable listed under `scope` is opted in.
 *
 * A name-array selection in the other scope still counts, so a folder variable
 * that shadowed a selected global keeps the explicit opt-in.
 */
export function isPredefinedNameSelected(
  selection: UseCrossDashboardVariables | undefined,
  scope: PredefinedVariableScope,
  name: string
): boolean {
  if (!selection) {
    return false;
  }
  if (isScopeNameSelected(selection[scope], name)) {
    return true;
  }
  const other = scope === 'global' ? selection.folder : selection.global;
  return Array.isArray(other) && other.includes(name);
}

export function applyUseCrossDashboardVariables(
  variables: VariableKind[],
  selection: UseCrossDashboardVariables
): VariableKind[] {
  return variables.filter((variable) => {
    const origin = getPredefinedOrigin(variable.spec.origin);
    if (!origin) {
      return true;
    }
    if (origin.type === 'global' || origin.type === 'folder') {
      return isPredefinedNameSelected(selection, origin.type, variable.spec.name);
    }
    return true;
  });
}

/** Carry saved values onto a rebuilt selection, keeping only the names that are still opted in. */
function withValues(
  selection: UseCrossDashboardVariables,
  values: UseCrossDashboardVariables['values']
): UseCrossDashboardVariables {
  const kept = selectedValues(selection, values);
  return kept ? { ...selection, values: kept } : selection;
}

function selectedValues(
  selection: UseCrossDashboardVariables,
  values: UseCrossDashboardVariables['values']
): Record<string, PredefinedVariableValue> | undefined {
  if (!values) {
    return undefined;
  }
  const kept = Object.entries(values).filter(([name, value]) =>
    isPredefinedNameSelected(selection, value.origin, name)
  );
  return kept.length > 0 ? Object.fromEntries(kept) : undefined;
}

/**
 * Selected entries only, sorted by name with a fixed field order, so two equal selections
 * serialize to the same string (the save diff compares annotation strings).
 */
function normalizePredefinedVariableValues(
  selection: UseCrossDashboardVariables
): Record<string, PredefinedVariableValue> | undefined {
  const values = selectedValues(selection, selection.values);
  if (!values) {
    return undefined;
  }
  const collator = new Intl.Collator();
  const normalized: Record<string, PredefinedVariableValue> = {};
  for (const name of Object.keys(values).sort(collator.compare)) {
    const value = values[name];
    normalized[name] =
      value.origin === 'folder'
        ? { origin: 'folder', folderUid: value.folderUid, text: value.text, value: value.value }
        : { origin: 'global', text: value.text, value: value.value };
  }
  return normalized;
}

/** Whether a saved value was saved for this injected variable (same scope, and same folder). */
export function predefinedValueMatchesOrigin(value: PredefinedVariableValue, origin: unknown): boolean {
  const predefined = getPredefinedOrigin(origin);
  if (!predefined || predefined.type !== value.origin) {
    return false;
  }
  return predefined.type === 'global' || (value.origin === 'folder' && predefined.folderUid === value.folderUid);
}

/**
 * The `{text, value}` a definition loads with, for kinds a dashboard can save a value for, or
 * `undefined` for kinds it can't (ad hoc filters, group by, constant, switch). Text and Interval
 * follow the scene's own fallbacks, so an untouched variable matches its default.
 */
function getSupportedCurrent(variable: VariableKind): PredefinedVariableCurrent | undefined | null {
  switch (variable.kind) {
    case 'QueryVariable':
    case 'CustomVariable':
    case 'DatasourceVariable':
      return variable.spec.current ? { text: variable.spec.current.text, value: variable.spec.current.value } : null;
    case 'IntervalVariable': {
      const value = getIntervalVariableStartingValue(variable, getIntervalVariableIntervals(variable));
      return value ? { text: value, value } : null;
    }
    case 'TextVariable': {
      const value = getTextVariableStartingValue(variable);
      return { text: value, value };
    }
    default:
      return undefined;
  }
}

/**
 * Apply this dashboard's saved values and record each definition's own `current` on the
 * runtime origin, so the save path can tell an override from the default without a refetch.
 * A saved value for a different origin (shadowed or moved) is ignored.
 */
function applyPredefinedValueOverrides(
  variables: VariableKind[],
  values: UseCrossDashboardVariables['values']
): VariableKind[] {
  return variables.map((variable) => {
    const origin = getPredefinedOrigin(variable.spec.origin);
    const defaultCurrent = getSupportedCurrent(variable);
    if (!origin || defaultCurrent === undefined) {
      return variable;
    }
    const saved = values?.[variable.spec.name];
    const override = saved && predefinedValueMatchesOrigin(saved, origin) ? saved : undefined;

    // Spreading collapses the kind/spec correlation of the union, so the copy needs a cast.
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    return {
      ...variable,
      spec: {
        ...variable.spec,
        ...(override ? { current: { text: override.text, value: override.value } } : {}),
        origin: toControlSourceRef({ ...origin, defaultCurrent: defaultCurrent ?? undefined }),
      },
    } as VariableKind;
  });
}

function removeShownNames(scope: ScopeSelection, shownNames: string[]): ScopeSelection {
  if (scope === 'all' || scope === 'none') {
    return 'none';
  }
  const remaining = scope.filter((name) => !shownNames.includes(name));
  return remaining.length === 0 ? 'none' : remaining;
}

function dropShownNames(scope: ScopeSelection, shownNames: string[]): ScopeSelection {
  return shownNames.reduce((current, name) => dropListedName(current, name), scope);
}

function dropListedName(scope: ScopeSelection, name: string): ScopeSelection {
  if (scope === 'all' || scope === 'none') {
    return scope;
  }
  const next = scope.filter((n) => n !== name);
  return next.length === 0 ? 'none' : next;
}

/**
 * Resolve which predefined variables to inject for a dashboard.
 *
 * Absent / invalid annotation → inject none (not opted in).
 */
export function resolvePredefinedVariablesForDashboard(
  variables: VariableKind[],
  input: PredefinedVariableResolutionInput
): VariableKind[] {
  const selection = parseUseCrossDashboardVariables(input.annotations);
  if (selection === undefined) {
    return [];
  }
  return resolveInjectedVariablesWithValues(withoutShadowed(variables, input.localVariableNames), selection);
}

/**
 * Selected variables plus the ones they name as their datasource (`${ds}`), so opting into
 * a predefined query variable doesn't leave its datasource unresolved. `available` only holds
 * global and the dashboard's own folder variables, so other folders are never pulled in.
 */
function resolveInjectedVariables(available: VariableKind[], selection: UseCrossDashboardVariables): VariableKind[] {
  const selected = applyUseCrossDashboardVariables(available, selection);
  const included = new Set([...selected, ...collectRequiredVariables(selected, available)]);

  // Keep the fetched order (globals then folder, by name) rather than appending dependencies.
  return available.filter((variable) => included.has(variable));
}

/** {@link resolveInjectedVariables} with this dashboard's saved values applied. */
function resolveInjectedVariablesWithValues(
  available: VariableKind[],
  selection: UseCrossDashboardVariables
): VariableKind[] {
  return applyPredefinedValueOverrides(resolveInjectedVariables(available, selection), selection.values);
}

/** Dashboard variables win over predefined ones with the same name, so those never resolve. */
function withoutShadowed(variables: VariableKind[], localVariableNames: Iterable<string> | undefined): VariableKind[] {
  const shadowed = new Set(localVariableNames);
  return shadowed.size === 0 ? variables : variables.filter((variable) => !shadowed.has(variable.spec.name));
}

/**
 * Injected variables that another injected variable uses as its datasource, each mapped to the
 * names of the variables that use it. Removing one of these would break those variables, and
 * the next refresh would inject it again anyway.
 */
export function getPredefinedVariableDependents(
  variables: VariableKind[],
  selection: UseCrossDashboardVariables | undefined,
  localVariableNames?: Iterable<string>
): Map<VariableKind, string[]> {
  const dependents = new Map<VariableKind, string[]>();
  if (selection === undefined) {
    return dependents;
  }

  const injected = resolveInjectedVariables(withoutShadowed(variables, localVariableNames), selection);
  const byName = new Map(injected.map((variable) => [variable.spec.name, variable]));
  for (const variable of injected) {
    const name = getDatasourceVariableName(variable);
    const dependency = name ? byName.get(name) : undefined;
    if (dependency && dependency !== variable) {
      dependents.set(dependency, [...(dependents.get(dependency) ?? []), variable.spec.name]);
    }
  }
  for (const names of dependents.values()) {
    names.sort();
  }
  return dependents;
}

/**
 * Adds the datasource variables the selection depends on to the selection itself. Otherwise they
 * only exist while something needs them, and a panel that started using `${ds}` directly breaks
 * when the variable that pulled it in is unchecked.
 */
export function withDependenciesSelected(
  selection: UseCrossDashboardVariables,
  variables: VariableKind[],
  localVariableNames?: Iterable<string>
): UseCrossDashboardVariables {
  const available = withoutShadowed(variables, localVariableNames);
  let next = selection;
  for (const dependency of collectRequiredVariables(applyUseCrossDashboardVariables(available, selection), available)) {
    const scope = getPredefinedOrigin(dependency.spec.origin)?.type;
    if (scope) {
      next = { ...next, [scope]: toggleScopeName(next[scope], dependency.spec.name, true, []) };
    }
  }
  return next;
}

/** Variables that `selected` reach through datasource references, excluding `selected` itself. */
function collectRequiredVariables(selected: VariableKind[], available: VariableKind[]): Set<VariableKind> {
  const byName = new Map(available.map((variable) => [variable.spec.name, variable]));
  const visited = new Set(selected);
  const pending = [...selected];
  const required = new Set<VariableKind>();

  while (pending.length > 0) {
    const variable = pending.pop()!;
    const name = getDatasourceVariableName(variable);
    const dependency = name ? byName.get(name) : undefined;
    if (!dependency || visited.has(dependency)) {
      continue;
    }
    visited.add(dependency);
    required.add(dependency);
    pending.push(dependency);
  }
  return required;
}

function getDatasourceVariableName(variable: VariableKind): string | undefined {
  switch (variable.kind) {
    case 'QueryVariable':
      return getVariableNameFromRef(variable.spec.query.datasource?.name);
    case 'AdhocVariable':
    case 'GroupByVariable':
      return getVariableNameFromRef(variable.datasource?.name);
    default:
      return undefined;
  }
}

function getVariableNameFromRef(ref: string | undefined): string | undefined {
  return ref ? getVariableName(ref) : undefined;
}

/**
 * Whether any predefined origin could be injected under the current policy.
 * Used to skip the Variable list fetch when nothing would be kept.
 */
export function mayInjectAnyPredefinedVariables(input: PredefinedVariableResolutionInput): boolean {
  const selection = parseUseCrossDashboardVariables(input.annotations);
  if (selection === undefined) {
    return false;
  }
  return mayInjectScope(selection.global) || mayInjectScope(selection.folder);
}

function mayInjectScope(scope: ScopeSelection): boolean {
  if (scope === 'all') {
    return true;
  }
  if (scope === 'none') {
    return false;
  }
  return scope.length > 0;
}

function parseScopeSelection(value: unknown): ScopeSelection | undefined {
  if (value === undefined) {
    return 'none';
  }
  if (value === 'all' || value === 'none') {
    return value;
  }
  if (!Array.isArray(value)) {
    return undefined;
  }
  const names: string[] = [];
  for (const entry of value) {
    if (typeof entry !== 'string') {
      return undefined;
    }
    names.push(entry);
  }
  return names.length === 0 ? 'none' : names;
}

function parsePredefinedVariableValues(value: unknown): Record<string, PredefinedVariableValue> | undefined {
  if (!isJsonObject(value)) {
    return undefined;
  }
  const values: Record<string, PredefinedVariableValue> = {};
  for (const [name, entry] of Object.entries(value)) {
    const parsed = parsePredefinedVariableValue(entry);
    if (parsed) {
      values[name] = parsed;
    }
  }
  return Object.keys(values).length > 0 ? values : undefined;
}

/** One malformed entry is dropped on its own rather than invalidating the whole opt-in. */
function parsePredefinedVariableValue(entry: unknown): PredefinedVariableValue | undefined {
  if (!isJsonObject(entry) || !isStringOrStrings(entry.text) || !isStringOrStrings(entry.value)) {
    return undefined;
  }
  if (entry.origin === 'global') {
    return { origin: 'global', text: entry.text, value: entry.value };
  }
  if (entry.origin === 'folder' && typeof entry.folderUid === 'string' && entry.folderUid !== '') {
    return { origin: 'folder', folderUid: entry.folderUid, text: entry.text, value: entry.value };
  }
  return undefined;
}

function isStringOrStrings(value: unknown): value is string | string[] {
  return typeof value === 'string' || (Array.isArray(value) && value.every((v) => typeof v === 'string'));
}

function normalizeScopeSelection(scope: ScopeSelection): ScopeSelection {
  if (scope === 'all' || scope === 'none') {
    return scope;
  }
  return scope.length === 0 ? 'none' : [...scope].sort();
}

function isJsonObject(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}
