import { isEqual } from 'lodash';

import { type FieldConfigSource, objRemoveUndefined, type PanelPluginVisualizationSuggestion } from '@grafana/data';
import { t } from '@grafana/i18n';
import { type VizPanel } from '@grafana/scenes';

import { edit } from '../actions/utils/edit';
import { type DashboardEditActionEventPayload } from '../sidebar/events';

// Apart from the panel options editor, which pulls in serialization, so quick edits can apply presets without it.
export function createPresetApplyHandler(panel: VizPanel) {
  return function onApplyPreset(preset: PanelPluginVisualizationSuggestion, prevFieldConfig: FieldConfigSource) {
    const action = createPresetAction(panel, preset, prevFieldConfig);
    if (action) {
      edit(action);
    }
  };
}

export function createPresetAction(
  panel: VizPanel,
  preset: PanelPluginVisualizationSuggestion,
  prevFieldConfig: FieldConfigSource
): DashboardEditActionEventPayload | undefined {
  const { options, fieldConfig } = panel.state;
  const presetDefaults = preset.fieldConfig?.defaults;
  const nextOptions = { ...options, ...preset.options };
  const nextFieldConfig = presetDefaults
    ? {
        ...fieldConfig,
        defaults: {
          ...fieldConfig.defaults,
          ...presetDefaults,
          ...(presetDefaults.custom && { custom: { ...fieldConfig.defaults.custom, ...presetDefaults.custom } }),
        },
      }
    : fieldConfig;

  // Panels normalize the base threshold to -Infinity, while presets can supply its JSON value of null.
  const thresholds = presetDefaults?.thresholds;
  if (thresholds?.steps?.length) {
    nextFieldConfig.defaults.thresholds = {
      ...thresholds,
      steps: [{ ...thresholds.steps[0], value: -Infinity }, ...thresholds.steps.slice(1)],
    };
  }

  const changeOptions = !isEqual(objRemoveUndefined(options), objRemoveUndefined(nextOptions));
  const changeFieldConfig = !isEqual(fieldConfig, nextFieldConfig);
  if (!changeOptions && !changeFieldConfig) {
    return;
  }

  return {
    meta: { actionId: 'panel.applyPreset' },
    description: t('dashboard.edit-actions.panel-preset', 'Apply panel preset'),
    source: panel,
    perform: () => {
      if (changeFieldConfig) {
        panel.onFieldConfigChange(nextFieldConfig, true);
      }
      if (changeOptions) {
        panel.onOptionsChange(nextOptions, true);
      }
    },
    undo: () => {
      if (changeFieldConfig) {
        panel.onFieldConfigChange(prevFieldConfig, true);
      }
      if (changeOptions) {
        panel.onOptionsChange(options, true);
      }
    },
  };
}
