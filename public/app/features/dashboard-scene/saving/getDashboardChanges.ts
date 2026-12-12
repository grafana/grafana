import type { AdHocVariableModel, TextBoxVariableModel, TypedVariableModel } from '@grafana/data';
import { type Dashboard, type VariableOption } from '@grafana/schema';
import {
  type AdHocFilterWithLabels,
  type CustomVariableKind,
  type Spec as DashboardV2Spec,
  type VariableKind,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { ResponseTransformers } from 'app/features/dashboard/api/ResponseTransformers';
import { isDashboardV2Spec } from 'app/features/dashboard/api/utils';
import { ALL_VARIABLE_VALUE } from 'app/features/variables/constants';
import { type DashboardDataDTO, type DashboardDTO } from 'app/types/dashboard';

import { validateFiltersOrigin } from '../serialization/sceneVariablesSetToVariables';
import { jsonDiff, omitRenderedPluginVersionDiffs } from '../settings/version-history/utils';

function deepEqual(a: string | string[], b: string | string[]) {
  return (
    typeof a === typeof b &&
    ((typeof a === 'string' && a === b) ||
      (Array.isArray(a) && a.length === b.length && a.every((val, i) => val === b[i])))
  );
}

function isEqual(a: VariableOption | undefined, b: VariableOption | undefined) {
  return a === b || (a && b && a.selected === b.selected && deepEqual(a.text, b.text) && deepEqual(a.value, b.value));
}

export function getRawDashboardV2Changes(
  initial: DashboardV2Spec | Dashboard,
  changed: DashboardV2Spec,
  saveTimeRange?: boolean,
  saveVariables?: boolean,
  saveRefresh?: boolean,
  collapseRows?: boolean
) {
  // Transform initial dashboard values to v2 spec format to ensure consistent comparison of time settings,
  // variables and refresh values. This handles cases where the initial dashboard is in v1 format
  // but was converted to v2 during runtime due to dynamic dashboard features being used.
  const initialSaveModel = convertToV2SpecIfNeeded(initial);
  const changedSaveModel = changed;
  const hasTimeChanged = getHasTimeChanged(changedSaveModel.timeSettings, initialSaveModel.timeSettings);
  const hasTopLevelVariableChanges = applyVariableChangesV2(changedSaveModel, initialSaveModel, saveVariables);
  const hasSectionVariableChanges = applySectionVariableChangesV2(
    changedSaveModel.layout,
    initialSaveModel.layout,
    saveVariables
  );
  const hasVariableValueChanges = hasTopLevelVariableChanges || hasSectionVariableChanges;
  const hasRefreshChanged = changedSaveModel.timeSettings.autoRefresh !== initialSaveModel.timeSettings.autoRefresh;

  if (!saveTimeRange) {
    changedSaveModel.timeSettings.from = initialSaveModel.timeSettings.from;
    changedSaveModel.timeSettings.to = initialSaveModel.timeSettings.to;
  }

  if (!saveRefresh) {
    changedSaveModel.timeSettings.autoRefresh = initialSaveModel.timeSettings.autoRefresh;
  }

  const hasExpandedRows = applyRowCollapseV2(changedSaveModel.layout, collapseRows);

  // Calculate differences using the non-transformed to v2 spec values to be able to compare the initial and changed dashboard values
  const diff = omitRenderedPluginVersionDiffs(jsonDiff(initial, changedSaveModel));
  const diffCount = Object.values(diff).reduce((acc, cur) => acc + cur.length, 0);

  return {
    changedSaveModel,
    initialSaveModel,
    diffs: diff,
    diffCount,
    hasChanges: diffCount > 0,
    hasTimeChanges: hasTimeChanged,
    hasVariableValueChanges,
    hasRefreshChange: hasRefreshChanged,
    hasExpandedRows,
    hasMigratedToV2: !isDashboardV2Spec(initial),
  };
}

/** Reports whether any row is expanded, and collapses them when collapseRows is set */
export function applyRowCollapseV2(layout: DashboardV2Spec['layout'], collapseRows?: boolean): boolean {
  let hasExpandedRows = false;

  if (layout.kind === 'RowsLayout') {
    for (const row of layout.spec.rows) {
      // The UI never collapses a row without a header
      if (!row.spec.hideHeader && !row.spec.collapse) {
        hasExpandedRows = true;
        if (collapseRows) {
          row.spec.collapse = true;
        }
      }
      hasExpandedRows = applyRowCollapseV2(row.spec.layout, collapseRows) || hasExpandedRows;
    }
  }

  if (layout.kind === 'TabsLayout') {
    for (const tab of layout.spec.tabs) {
      hasExpandedRows = applyRowCollapseV2(tab.spec.layout, collapseRows) || hasExpandedRows;
    }
  }

  return hasExpandedRows;
}

function convertToV2SpecIfNeeded(initial: DashboardV2Spec | Dashboard): DashboardV2Spec {
  if (isDashboardV2Spec(initial)) {
    return initial;
  }

  const dto: DashboardDTO = {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    dashboard: initial as DashboardDataDTO,
    meta: {},
  };
  return ResponseTransformers.ensureV2Response(dto).spec;
}

export function getRawDashboardChanges(
  initial: Dashboard,
  changed: Dashboard,
  saveTimeRange?: boolean,
  saveVariables?: boolean,
  saveRefresh?: boolean
) {
  const initialSaveModel = initial;
  const changedSaveModel = changed;
  const hasTimeChanged = getHasTimeChanged(changedSaveModel.time, initialSaveModel.time);
  const hasVariableValueChanges = applyVariableChanges(changedSaveModel, initialSaveModel, saveVariables);
  const hasRefreshChanged = changedSaveModel.refresh !== initialSaveModel.refresh;

  if (!saveTimeRange) {
    changedSaveModel.time = initialSaveModel.time;
  }

  if (!saveRefresh) {
    changedSaveModel.refresh = initialSaveModel.refresh;
  }

  const diff = omitRenderedPluginVersionDiffs(jsonDiff(initialSaveModel, changedSaveModel));
  const diffCount = Object.values(diff).reduce((acc, cur) => acc + cur.length, 0);

  return {
    changedSaveModel,
    initialSaveModel,
    diffs: diff,
    diffCount,
    hasChanges: diffCount > 0,
    hasTimeChanges: hasTimeChanged,
    hasVariableValueChanges,
    hasRefreshChange: hasRefreshChanged,
  };
}

interface DefaultPersistedTimeValue {
  from?: string;
  to?: string;
}
function getHasTimeChanged(newRange: DefaultPersistedTimeValue = {}, previousRange: DefaultPersistedTimeValue = {}) {
  return newRange.from !== previousRange.from || newRange.to !== previousRange.to;
}

export function adHocVariableFiltersEqual(filtersA?: AdHocFilterWithLabels[], filtersB?: AdHocFilterWithLabels[]) {
  const a = filtersA ?? [];
  const b = filtersB ?? [];

  if (a.length !== b.length) {
    return false;
  }

  for (let i = 0; i < a.length; i++) {
    const aFilter = a[i];
    const bFilter = b[i];
    if (aFilter?.key !== bFilter?.key || aFilter?.operator !== bFilter?.operator || aFilter?.value !== bFilter?.value) {
      return false;
    }
  }
  return true;
}

function escapeCsvValue(value: string) {
  return value.replace(/\\/g, '\\\\').replace(/,/g, '\\,');
}

function isObjectRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

function formatCsvOptionEntry(text: string, value: string) {
  // Runtime CustomVariable CSV parsing requires spaces around `:` for label/value pairs.
  if (text !== value) {
    return `${escapeCsvValue(text)} : ${escapeCsvValue(value)}`;
  }
  return escapeCsvValue(value);
}

function customVariableQueryWithCurrent(variable: CustomVariableKind): string | undefined {
  const current = variable.spec.current;
  if (!current) {
    return undefined;
  }

  const currentValues = (Array.isArray(current.value) ? current.value : [current.value]).map((v) => String(v));
  const currentTexts = (Array.isArray(current.text) ? current.text : [current.text]).map((t) => String(t));

  // Skip the synthetic All token — it is injected at runtime when includeAll is enabled,
  // and must not be persisted as a literal option in the query string.
  const currentOptions = currentValues
    .map((value, i) => ({
      value,
      text: currentTexts[i] ?? value,
    }))
    .filter((option) => option.value !== ALL_VARIABLE_VALUE);

  if (currentOptions.length === 0) {
    return variable.spec.query;
  }

  if (variable.spec.valuesFormat === 'json') {
    let existingOptions: Array<{ value: string; text: string }> = [];
    if (variable.spec.query) {
      try {
        const parsed = JSON.parse(variable.spec.query);
        if (Array.isArray(parsed)) {
          existingOptions = parsed.filter(isObjectRecord).map((o) => ({
            value: String(o.value ?? ''),
            text: String(o.text ?? o.value ?? ''),
          }));
        }
      } catch {
        // Preserve broken-but-recoverable JSON rather than overwriting with just the current selection.
        return variable.spec.query;
      }
    }

    const existingValues = new Set(existingOptions.map((o) => o.value));
    const appendedOptions = currentOptions.filter((option) => !existingValues.has(option.value));

    // Match CSV: when the selection is already represented in query, keep the original
    // string so property order, spacing, and fields dropped during parse/map are preserved.
    if (!appendedOptions.length) {
      return variable.spec.query;
    }

    return JSON.stringify([...existingOptions, ...appendedOptions]);
  }

  const existingValues = new Set(
    (variable.spec.query.match(/(?:\\,|[^,])+/g) ?? []).map((entry) => {
      const unescaped = entry.replace(/\\,/g, ',');
      // Same greedy regex as CustomVariable runtime parsing: for `a : b : c` the first
      // capture takes `a : b` and the value is `c`. Keep this in sync with scenes/legacy.
      const keyValueMatch = /^\s*(.+)\s:\s(.+)$/.exec(unescaped);
      return keyValueMatch ? keyValueMatch[2].trim() : unescaped.trim();
    })
  );

  const appendedValues = currentOptions
    .filter((option) => !existingValues.has(option.value))
    .map((option) => formatCsvOptionEntry(option.text, option.value))
    .join(',');
  if (!variable.spec.query) {
    return appendedValues;
  }
  if (!appendedValues) {
    return variable.spec.query;
  }
  return `${variable.spec.query},${appendedValues}`;
}

function applyVariableChangesV2(
  saveModel: DashboardV2Spec,
  originalSaveModel: DashboardV2Spec,
  saveVariables?: boolean
) {
  return applyVariableKindListChanges(saveModel.variables, originalSaveModel.variables, saveVariables);
}

function hasCurrentValueToSave(v: VariableKind) {
  return (
    v.kind === 'QueryVariable' ||
    v.kind === 'CustomVariable' ||
    v.kind === 'DatasourceVariable' ||
    v.kind === 'ConstantVariable' ||
    v.kind === 'IntervalVariable' ||
    v.kind === 'TextVariable' ||
    v.kind === 'GroupByVariable'
  );
}

function hasOptionsToSave(v: VariableKind) {
  return (
    v.kind === 'QueryVariable' ||
    v.kind === 'CustomVariable' ||
    v.kind === 'DatasourceVariable' ||
    v.kind === 'IntervalVariable' ||
    v.kind === 'GroupByVariable'
  );
}

/**
 * Shared merge/detect logic for a VariableKind[] pair.
 * Returns true when at least one variable value differs from the original.
 * When saveVariables is falsy, mutates `variablesToSave` to restore original defaults.
 */
function applyVariableKindListChanges(
  variablesToSave: VariableKind[] = [],
  originalVariables: VariableKind[] = [],
  saveVariables?: boolean
): boolean {
  let hasChanges = false;

  for (const variable of variablesToSave) {
    const original = originalVariables.find(
      ({ spec, kind }) => spec.name === variable.spec.name && kind === variable.kind
    );

    if (!original) {
      continue;
    }

    if (
      hasCurrentValueToSave(variable) &&
      hasCurrentValueToSave(original) &&
      !isEqual(variable.spec.current, original.spec.current)
    ) {
      hasChanges = true;
    } else if (
      variable.kind === 'AdhocVariable' &&
      original.kind === 'AdhocVariable' &&
      !adHocVariableFiltersEqual(
        variable.spec.filters.filter((f) => !f.origin),
        original.spec.filters.filter((f) => !f.origin)
      )
    ) {
      hasChanges = true;
    }

    if (saveVariables && variable.kind === 'CustomVariable' && original.kind === 'CustomVariable') {
      // CustomVariable runtime options are derived from query, so include the saved selection in query.
      const currentAsQuery = customVariableQueryWithCurrent(variable);
      if (currentAsQuery !== undefined) {
        variable.spec.query = currentAsQuery;
      }
    }

    if (!saveVariables) {
      if (variable.kind === 'AdhocVariable' && original.kind === 'AdhocVariable') {
        const originFilters = (variable.spec.filters ?? []).filter((f) => f.origin);
        const originalRuntimeFilters = (original.spec.filters ?? []).filter((f) => !f.origin);
        variable.spec.filters = [...originFilters, ...originalRuntimeFilters];
      } else if (variable.kind === 'TextVariable' && original.kind === 'TextVariable') {
        variable.spec.query = original.spec.query;
      }

      if (variable.kind !== 'AdhocVariable') {
        if (hasCurrentValueToSave(variable) && hasCurrentValueToSave(original)) {
          variable.spec.current = original.spec.current;
        }
        if (hasOptionsToSave(variable) && hasOptionsToSave(original)) {
          variable.spec.options = original.spec.options;
        }
      }
    }
  }

  return hasChanges;
}

/**
 * Recursively walk RowsLayout / TabsLayout and apply variable merge/detection
 * for section variables embedded under row.spec.variables / tab.spec.variables.
 */
function applySectionVariableChangesV2(
  changedLayout: DashboardV2Spec['layout'] | undefined,
  originalLayout: DashboardV2Spec['layout'] | undefined,
  saveVariables?: boolean
): boolean {
  if (!changedLayout || !originalLayout || changedLayout.kind !== originalLayout.kind) {
    return false;
  }

  let hasChanges = false;

  if (changedLayout.kind === 'RowsLayout' && originalLayout.kind === 'RowsLayout') {
    changedLayout.spec.rows.forEach((row, index) => {
      const originalRow = originalLayout.spec.rows[index];
      if (!originalRow) {
        return;
      }
      hasChanges =
        applyVariableKindListChanges(row.spec.variables, originalRow.spec.variables, saveVariables) || hasChanges;
      hasChanges = applySectionVariableChangesV2(row.spec.layout, originalRow.spec.layout, saveVariables) || hasChanges;
    });
  }

  if (changedLayout.kind === 'TabsLayout' && originalLayout.kind === 'TabsLayout') {
    changedLayout.spec.tabs.forEach((tab, index) => {
      const originalTab = originalLayout.spec.tabs[index];
      if (!originalTab) {
        return;
      }
      hasChanges =
        applyVariableKindListChanges(tab.spec.variables, originalTab.spec.variables, saveVariables) || hasChanges;
      hasChanges = applySectionVariableChangesV2(tab.spec.layout, originalTab.spec.layout, saveVariables) || hasChanges;
    });
  }

  return hasChanges;
}

function applyVariableChanges(saveModel: Dashboard, originalSaveModel: Dashboard, saveVariables?: boolean) {
  const originalVariables = originalSaveModel.templating?.list ?? [];
  const variablesToSave = saveModel.templating?.list ?? [];
  let hasVariableValueChanges = false;

  for (const variable of variablesToSave) {
    const original = originalVariables.find(({ name, type }) => name === variable.name && type === variable.type);

    if (!original) {
      continue;
    }

    // Old schema property that never should be in persisted model
    if (original.current) {
      delete original.current.selected;
    }

    if (!isEqual(variable.current, original.current)) {
      hasVariableValueChanges = true;
    } else if (variable.type === 'adhoc') {
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      const variableFilters = validateFiltersOrigin((variable as AdHocVariableModel).filters);
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      const originalFilters = validateFiltersOrigin((original as AdHocVariableModel).filters);

      if (
        !adHocVariableFiltersEqual(
          variableFilters?.filter((f) => !f.origin),
          originalFilters?.filter((f) => !f.origin)
        )
      ) {
        hasVariableValueChanges = true;
      }
    }

    if (!saveVariables) {
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      const typed = variable as TypedVariableModel;

      if (typed.type === 'adhoc') {
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        const changedFilters = (typed as AdHocVariableModel).filters ?? [];
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        const originalFilters = (original as AdHocVariableModel).filters ?? [];
        const originFilters = changedFilters.filter((f) => f.origin);
        const originalRuntimeFilters = originalFilters.filter((f) => !f.origin);
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        (typed as AdHocVariableModel).filters = [...originFilters, ...originalRuntimeFilters];
      } else if (typed.type === 'textbox') {
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        typed.query = (original as TextBoxVariableModel).query;
      }

      if (typed.type !== 'adhoc') {
        variable.current = original.current;
        variable.options = original.options;
      }
    }
  }

  return hasVariableValueChanges;
}
