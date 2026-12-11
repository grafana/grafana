import {
  CustomVariable,
  DataSourceVariable,
  IntervalVariable,
  QueryVariable,
  sceneGraph,
  type SceneObject,
  type SceneVariable,
  TextBoxVariable,
  type VariableValue,
} from '@grafana/scenes';
import { AnnoKeyUseCrossDashboardVariables, type ObjectMeta } from 'app/features/apiserver/types';

import {
  parseUseCrossDashboardVariables,
  predefinedValueMatchesOrigin,
  type PredefinedVariableValue,
  serializeUseCrossDashboardVariables,
  writeUseCrossDashboardVariables,
  type UseCrossDashboardVariables,
} from './crossDashboardVariablesSelection';
import { getPredefinedOrigin, type PredefinedVariableCurrent } from './predefinedVariables';

/**
 * Narrow host so the sidebar pane and Mutation API share one write path without
 * the pane importing DashboardScene (circular dep).
 */
export type CrossDashboardVariablesHost = {
  state: {
    meta: {
      k8s?: Partial<ObjectMeta>;
    };
  };
  serializer: {
    getK8SMetadata: () => Partial<ObjectMeta> | undefined;
    setK8SAnnotations: (annotations: Record<string, string>) => void;
  };
  setState: (state: { meta: { k8s?: Partial<ObjectMeta> } }) => void;
  refreshPredefinedVariables: () => Promise<void>;
};

/** Merge serializer + live meta annotations; meta.k8s wins in the editor. */
export function readUseCrossDashboardVariablesAnnotations(
  dashboard: CrossDashboardVariablesHost
): Record<string, string> {
  const fromMeta = dashboard.state.meta.k8s?.annotations ?? {};
  const fromSerializer = dashboard.serializer.getK8SMetadata()?.annotations ?? {};
  const merged: Record<string, string> = {};
  for (const [key, value] of Object.entries({ ...fromSerializer, ...fromMeta })) {
    if (typeof value === 'string') {
      merged[key] = value;
    }
  }
  return merged;
}

export function parseUseCrossDashboardVariablesFromHost(
  dashboard: CrossDashboardVariablesHost
): UseCrossDashboardVariables | undefined {
  const annotationValue = dashboard.state.meta.k8s?.annotations?.[AnnoKeyUseCrossDashboardVariables];
  if (typeof annotationValue === 'string') {
    return parseUseCrossDashboardVariables({ [AnnoKeyUseCrossDashboardVariables]: annotationValue });
  }
  return parseUseCrossDashboardVariables(readUseCrossDashboardVariablesAnnotations(dashboard));
}

/**
 * Write or delete `grafana.app/useCrossDashboardVariables` on the live dashboard
 * and re-inject predefined variables. Both scopes `"none"` omit the annotation.
 */
export function persistUseCrossDashboardVariables(
  dashboard: CrossDashboardVariablesHost,
  selection: UseCrossDashboardVariables
): Promise<void> {
  const meta = dashboard.state.meta;
  const annotations = readUseCrossDashboardVariablesAnnotations(dashboard);
  writeUseCrossDashboardVariables(annotations, selection);

  const nextMetaK8s: Partial<ObjectMeta> = {
    ...(meta.k8s ?? {}),
    annotations,
  };

  dashboard.serializer.setK8SAnnotations(annotations);

  // Changing meta triggers the change tracker; hasMetadataChanges includes this annotation
  // so Save stays enabled until the dashboard is saved (or discarded).
  dashboard.setState({
    meta: {
      ...meta,
      k8s: nextMetaK8s,
    },
  });

  return dashboard.refreshPredefinedVariables();
}

type PredefinedValuesHost = CrossDashboardVariablesHost & SceneObject;

/**
 * Live values of this dashboard's predefined variables that differ from their definition's
 * `current`. Only overrides are kept, so a later change to the definition's default still
 * reaches dashboards that never picked their own value. A definition with no `current` has no
 * default to compare against (the scene picks one when options load), so it is skipped.
 */
export function getPredefinedVariableValues(dashboard: SceneObject): Record<string, PredefinedVariableValue> {
  const values: Record<string, PredefinedVariableValue> = {};
  for (const variable of sceneGraph.getVariables(dashboard).state.variables) {
    const origin = getPredefinedOrigin(variable.state.origin);
    const current = origin?.defaultCurrent ? getLiveCurrent(variable) : undefined;
    if (!origin?.defaultCurrent || !current || isSameValue(current.value, origin.defaultCurrent.value)) {
      continue;
    }
    values[variable.state.name] =
      origin.type === 'folder'
        ? { origin: 'folder', folderUid: origin.folderUid, ...current }
        : { origin: 'global', ...current };
  }
  return values;
}

/**
 * The selection with `values` rebuilt from the live variables, or `undefined` when not opted in.
 * Saved values are kept for names with no injected variable (the fetch failed, or a local variable
 * shadows it) or whose definition has no default, since no live value replaces them.
 */
function getSelectionWithLiveValues(dashboard: PredefinedValuesHost): UseCrossDashboardVariables | undefined {
  const selection = parseUseCrossDashboardVariablesFromHost(dashboard);
  if (!selection) {
    return undefined;
  }
  const scopes = { global: selection.global, folder: selection.folder };
  const rebuiltNames = new Set(
    sceneGraph
      .getVariables(dashboard)
      .state.variables.filter((variable) => getPredefinedOrigin(variable.state.origin)?.defaultCurrent)
      .map((variable) => variable.state.name)
  );
  const carried = Object.entries(selection.values ?? {}).filter(([name]) => !rebuiltNames.has(name));
  const values = { ...Object.fromEntries(carried), ...getPredefinedVariableValues(dashboard) };
  return Object.keys(values).length > 0 ? { ...scopes, values } : scopes;
}

/** Whether saving with "Update default variable values" would change the saved predefined values. */
export function hasPredefinedVariableValueChanges(dashboard: PredefinedValuesHost): boolean {
  const selection = parseUseCrossDashboardVariablesFromHost(dashboard);
  const next = getSelectionWithLiveValues(dashboard);
  if (!selection || !next) {
    return false;
  }
  return serializeUseCrossDashboardVariables(selection) !== serializeUseCrossDashboardVariables(next);
}

/** Annotations with the selection's `values` rebuilt from the live variables; `undefined` when not opted in. */
export function getAnnotationsWithPredefinedVariableValues(
  dashboard: PredefinedValuesHost
): Record<string, string> | undefined {
  const next = getSelectionWithLiveValues(dashboard);
  if (!next) {
    return undefined;
  }
  const annotations = readUseCrossDashboardVariablesAnnotations(dashboard);
  writeUseCrossDashboardVariables(annotations, next);
  return annotations;
}

/**
 * Store the live predefined variable values in the selection annotation before a save, so the
 * post-save baseline includes them. Does not re-inject: the values are already on screen.
 * Returns a function that puts the previous annotations back if the save fails.
 */
export function writePredefinedVariableValues(dashboard: PredefinedValuesHost): () => void {
  const annotations = getAnnotationsWithPredefinedVariableValues(dashboard);
  if (!annotations) {
    return () => {};
  }
  const previousMeta = dashboard.state.meta;
  const previousSerializerAnnotations: Record<string, string> = {};
  for (const [key, value] of Object.entries(dashboard.serializer.getK8SMetadata()?.annotations ?? {})) {
    if (typeof value === 'string') {
      previousSerializerAnnotations[key] = value;
    }
  }

  dashboard.serializer.setK8SAnnotations(annotations);
  dashboard.setState({
    meta: { ...previousMeta, k8s: { ...(previousMeta.k8s ?? {}), annotations } },
  });

  return () => {
    dashboard.serializer.setK8SAnnotations(previousSerializerAnnotations);
    dashboard.setState({ meta: previousMeta });
  };
}

/**
 * Show the saved values (or each definition's default when none is saved) on the live
 * variables. Used when values are written directly rather than picked in the variable controls,
 * since a refresh keeps the values already on screen.
 */
export function applySavedPredefinedVariableValues(dashboard: PredefinedValuesHost): void {
  const values = parseUseCrossDashboardVariablesFromHost(dashboard)?.values;
  for (const variable of sceneGraph.getVariables(dashboard).state.variables) {
    const origin = getPredefinedOrigin(variable.state.origin);
    if (!origin) {
      continue;
    }
    const saved = values?.[variable.state.name];
    const target = saved && predefinedValueMatchesOrigin(saved, origin) ? saved : origin.defaultCurrent;
    if (!target) {
      continue;
    }
    if (
      variable instanceof QueryVariable ||
      variable instanceof CustomVariable ||
      variable instanceof DataSourceVariable
    ) {
      variable.changeValueTo(target.value, target.text);
    } else if (variable instanceof TextBoxVariable) {
      variable.setValue(firstValue(target.value));
    } else if (variable instanceof IntervalVariable) {
      variable._onChange({ value: firstValue(target.value) });
    }
  }
}

function firstValue(value: string | string[]): string {
  return Array.isArray(value) ? (value[0] ?? '') : value;
}

function getLiveCurrent(variable: SceneVariable): PredefinedVariableCurrent | undefined {
  if (
    variable instanceof QueryVariable ||
    variable instanceof CustomVariable ||
    variable instanceof DataSourceVariable
  ) {
    return { text: toStrings(variable.state.text), value: toStrings(variable.state.value) };
  }
  if (variable instanceof TextBoxVariable || variable instanceof IntervalVariable) {
    const value = String(variable.state.value);
    return { text: value, value };
  }
  return undefined;
}

function toStrings(value: VariableValue): string | string[] {
  return Array.isArray(value) ? value.map(String) : String(value);
}

/** A single-item array and its lone string are the same selection. */
function isSameValue(a: string | string[], b: string | string[]): boolean {
  const left = Array.isArray(a) ? a : [a];
  const right = Array.isArray(b) ? b : [b];
  return left.length === right.length && left.every((value, index) => value === right[index]);
}
