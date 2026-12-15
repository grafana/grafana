import { isEqual, mergeWith } from 'lodash';

import { type FieldConfigSource, type PanelPluginVisualizationSuggestion } from '@grafana/data';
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
  // A preset can change one nested option, but arrays like legend calculations replace the entire list.
  const nextOptions = preset.options
    ? mergeWith({}, options, preset.options, (_, value) => (Array.isArray(value) ? value : undefined))
    : options;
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

  const changeOptions = !isEqual(options, nextOptions);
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
