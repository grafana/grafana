import { t } from '@grafana/i18n';
import { AnnoKeyUseCrossDashboardVariables } from 'app/features/apiserver/types';

import { type DashboardScene } from '../scene/DashboardScene';

import {
  parseUseCrossDashboardVariables,
  type ScopeSelection,
  type UseCrossDashboardVariables,
} from './crossDashboardVariablesSelection';

/** Current selection annotation value on the live dashboard (meta.k8s is source of truth in the editor). */
export function getPredefinedVariablesAnnotation(dashboard: DashboardScene): string | undefined {
  const fromMeta = dashboard.state.meta.k8s?.annotations?.[AnnoKeyUseCrossDashboardVariables];
  if (typeof fromMeta === 'string') {
    return fromMeta;
  }
  const fromSerializer = dashboard.serializer.getK8SMetadata()?.annotations?.[AnnoKeyUseCrossDashboardVariables];
  return typeof fromSerializer === 'string' ? fromSerializer : undefined;
}

/** Whether the selection annotation differs from the edit-session baseline. */
export function hasPredefinedVariablesAnnotationChanges(dashboard: DashboardScene): boolean {
  const initial = dashboard.getInitialState()?.meta.k8s?.annotations?.[AnnoKeyUseCrossDashboardVariables];
  const current = getPredefinedVariablesAnnotation(dashboard);
  return (initial ?? undefined) !== (current ?? undefined);
}

/** Human-readable label for save-diff UI (metadata is not part of Spec JSON). */
export function formatPredefinedVariablesAnnotationLabel(annotation: string | undefined): string {
  if (annotation === undefined) {
    return t('dashboard-scene.cross-dashboard-variables.label-none', 'None');
  }
  const selection = parseUseCrossDashboardVariables({ [AnnoKeyUseCrossDashboardVariables]: annotation });
  if (selection === undefined) {
    return t('dashboard-scene.cross-dashboard-variables.label-none', 'None');
  }
  const scopes = `${describeScopeSelection(selection.global)} / ${describeScopeSelection(selection.folder)}`;
  const savedValues = describeSavedValues(selection.values);
  return savedValues ? `${scopes} · ${savedValues}` : scopes;
}

/** `name = text` per saved value, so the diff shows which value changed, not just how many there are. */
function describeSavedValues(values: UseCrossDashboardVariables['values']): string | undefined {
  const entries = Object.entries(values ?? {});
  if (entries.length === 0) {
    return undefined;
  }
  const collator = new Intl.Collator();
  return entries
    .sort(([a], [b]) => collator.compare(a, b))
    .map(([name, { text }]) => `${name} = ${Array.isArray(text) ? text.join(', ') : text}`)
    .join('; ');
}

function describeScopeSelection(scope: ScopeSelection): string {
  if (scope === 'all') {
    return t('dashboard-scene.cross-dashboard-variables.label-all', 'All');
  }
  if (scope === 'none') {
    return t('dashboard-scene.cross-dashboard-variables.label-none', 'None');
  }
  return [...scope].sort().join(', ');
}
