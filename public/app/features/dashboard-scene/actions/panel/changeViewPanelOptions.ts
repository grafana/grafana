import { get, isEqual, isPlainObject } from 'lodash';

import { type FieldConfigSource } from '@grafana/data';
import { t } from '@grafana/i18n';
import { type VizPanel } from '@grafana/scenes';

import { getDashboardSceneLike } from '../../scene/types/dashboard';
import { type DashboardEditActionEventPayload } from '../../sidebar/events';
import { edit } from '../utils/edit';

function isRecord(value: unknown): value is Record<string, unknown> {
  return isPlainObject(value);
}

// VizPanel merges object updates but replaces arrays. Only supplied properties can change, and
// clearing a missing property with undefined should leave the dashboard's edit history alone.
function isUnchangedOption(current: unknown, update: unknown): boolean {
  if (isRecord(update) && (current === undefined || isRecord(current))) {
    const keys = Object.keys(update);
    if (keys.length === 0) {
      return current !== undefined;
    }
    return keys.every((key) => isUnchangedOption(current?.[key], update[key]));
  }
  return isEqual(current, update);
}

export function createPanelOptionsAction(
  panel: VizPanel,
  options: Record<string, unknown>,
  name: string,
  category: string,
  path?: string
): DashboardEditActionEventPayload | undefined {
  const oldOptions = panel.state.options;
  if (path ? isUnchangedOption(get(oldOptions, path), get(options, path)) : isEqual(oldOptions, options)) {
    return;
  }

  return {
    source: panel,
    meta: { actionId: 'panel.changeQuickToggle', scope: 'options' },
    description: t('dashboard.edit-actions.view-panel-option', '{{category}}: {{name}}', { category, name }),
    perform: () => panel.onOptionsChange(options),
    undo: () => panel.onOptionsChange(oldOptions, true),
  };
}

export function createPanelFieldConfigAction(
  panel: VizPanel,
  fieldConfig: FieldConfigSource,
  name: string,
  category: string
): DashboardEditActionEventPayload | undefined {
  const oldFieldConfig = panel.state.fieldConfig;
  if (isEqual(oldFieldConfig, fieldConfig)) {
    return;
  }

  return {
    source: panel,
    meta: { actionId: 'panel.changeQuickToggle', scope: 'field-config' },
    description: t('dashboard.edit-actions.view-panel-option', '{{category}}: {{name}}', { category, name }),
    perform: () => panel.onFieldConfigChange(fieldConfig, true),
    undo: () => panel.onFieldConfigChange(oldFieldConfig, true),
  };
}

// The View pane also applies values outside edit mode, where they must not enter edit history.
export function changeViewPanelOptions(
  panel: VizPanel,
  options: Record<string, unknown>,
  name: string,
  category: string
) {
  const action =
    getDashboardSceneLike(panel).state.isEditing && createPanelOptionsAction(panel, options, name, category);
  if (action) {
    edit(action);
  } else {
    panel.onOptionsChange(options);
  }
}

export function changeViewPanelFieldConfig(
  panel: VizPanel,
  fieldConfig: FieldConfigSource,
  name: string,
  category: string
) {
  const action =
    getDashboardSceneLike(panel).state.isEditing && createPanelFieldConfigAction(panel, fieldConfig, name, category);
  if (action) {
    edit(action);
  } else {
    panel.onFieldConfigChange(fieldConfig, true);
  }
}
