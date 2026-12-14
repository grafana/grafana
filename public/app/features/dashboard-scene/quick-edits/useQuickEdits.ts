import { isEqual } from 'lodash';
import { useMemo } from 'react';

import {
  type FieldConfigSource,
  type PanelPlugin,
  type PanelPluginVisualizationSuggestion,
  type PanelQuickEditSummary,
} from '@grafana/data';
import { sceneGraph, type VizPanel } from '@grafana/scenes';
import { OptionsPaneCategoryDescriptor } from 'app/features/dashboard/components/PanelEditor/OptionsPaneCategoryDescriptor';
import { OptionsPaneItemDescriptor } from 'app/features/dashboard/components/PanelEditor/OptionsPaneItemDescriptor';
import { getVisualizationOptions2 } from 'app/features/dashboard/components/PanelEditor/getVisualizationOptions';

import { changeViewPanelFieldConfig, changeViewPanelOptions } from '../actions/panel/changeViewPanelOptions';
import { createPresetApplyHandler } from '../panel-edit/createPresetApplyHandler';
import {
  canManuallyEditDashboard,
  dashboardModesEnabled,
  type DashboardMode,
  getDashboardMode,
} from '../scene/dashboardModes';
import { isDashboardScene } from '../scene/types/dashboard';

export interface ResolvedQuickEdit {
  quickEdit: ReturnType<PanelPlugin['getQuickEdits']>[number];
  summary?: PanelQuickEditSummary;
  /** The full editor's items for the options the quick edit names that this panel offers, in its order. */
  items: OptionsPaneItemDescriptor[];
}

export interface QuickEdits {
  edits: ResolvedQuickEdit[];
  applyPreset: (preset: PanelPluginVisualizationSuggestion, prevFieldConfig: FieldConfigSource) => void;
}

/**
 * The quick edits the panel's plugin declares, built from the same option items as the full editor, so each control
 * is the real editor and each change is an ordinary undoable edit, made in edit mode. A quick edit is left out when the panel offers
 * none of its options. Building them means building the full editor's options, so nothing is built while `enabled`
 * is false.
 */
export function useQuickEdits(panel: VizPanel, enabled = true): QuickEdits {
  const { options, fieldConfig, _pluginInstanceState } = panel.useState();
  const { data } = sceneGraph.getData(panel).useState();
  const plugin = panel.getPlugin();

  const edits = useMemo(() => {
    const declared = enabled && plugin ? plugin.getQuickEdits() : [];
    if (!plugin || !declared.length) {
      return [];
    }
    const categories = getVisualizationOptions2({
      panel,
      data,
      plugin,
      eventBus: panel.getPanelContext().eventBus,
      instanceState: _pluginInstanceState,
      currentOptions: options,
      currentFieldConfig: fieldConfig,
      reportInteractionUI: 'quick-edits',
      // Some editors emit their current value, such as a threshold input on blur, which mustn't enter edit mode.
      onOptionsChange: (next, name, category) =>
        !isEqual(next, panel.state.options) &&
        inEditMode(panel, () => changeViewPanelOptions(panel, next, name, category)),
      onFieldConfigChange: (next, name, category) =>
        !isEqual(next, panel.state.fieldConfig) &&
        inEditMode(panel, () => changeViewPanelFieldConfig(panel, next, name, category)),
    });
    const byId = new Map<string, OptionsPaneItemDescriptor>();
    const collect = (category: OptionsPaneCategoryDescriptor) => {
      category.items.forEach((item) => byId.set(item.props.id, item));
      category.categories.forEach(collect);
    };
    categories.forEach(collect);

    return declared.flatMap((quickEdit) => {
      const items = quickEdit.optionIds.flatMap((id) => {
        const item = byId.get(id);
        return item ? [toCardItem(item, quickEdit.title, quickEdit.labels?.[id])] : [];
      });
      const offered = quickEdit.presets ? plugin.hasPresetsSupplier() : items.length > 0;
      if (!offered) {
        return [];
      }
      return [{ quickEdit, items, summary: quickEdit.summary?.({ options, fieldConfig }) }];
    });
  }, [enabled, panel, plugin, data, options, fieldConfig, _pluginInstanceState]);

  const applyPreset = useMemo(() => {
    const recordPreset = createPresetApplyHandler(panel);
    return (preset: PanelPluginVisualizationSuggestion, prevFieldConfig: FieldConfigSource) =>
      inEditMode(panel, () => recordPreset(preset, prevFieldConfig));
  }, [panel]);

  return { edits, applyPreset };
}

/**
 * Makes a quick edit in edit mode, switching the dashboard to it first when it is in view mode, so the change can be
 * undone and saved. Nothing changes when edit mode can't be entered, such as on small screens.
 */
function inEditMode(panel: VizPanel, write: () => void) {
  const root = panel.getRoot();
  if (isDashboardScene(root)) {
    if (!(root.state.isEditing && canManuallyEditDashboard(root.state))) {
      const entered = dashboardModesEnabled()
        ? root.setDashboardMode('edit', 'manual_change')
        : root.onEnterEditMode('user', 'manual_change');
      if (!entered) {
        return;
      }
    }
    // The sidebar performs edits, and it isn't rendered everywhere quick edits are, such as in full kiosk mode.
    root.activateSidebar();
  }
  write();
}

/** The mode of the panel's dashboard, which quick edits report as they are used. */
export function getQuickEditsMode(panel: VizPanel): DashboardMode {
  const root = panel.getRoot();
  return isDashboardScene(root) ? getDashboardMode(root.state) : 'view';
}

/**
 * The option item as the card shows it, optionally under another name for options whose own name relies on their
 * category. The editor leaves out an option's name when it is its category's, as the category's heading shows it.
 * The card shows its own heading instead, so the item goes under a copy of its category named like the card.
 */
function toCardItem(item: OptionsPaneItemDescriptor, cardTitle: string, title = item.props.title) {
  const cardItem = new OptionsPaneItemDescriptor({ ...item.props, title });
  cardItem.parent = new OptionsPaneCategoryDescriptor({ ...item.parent.props, title: cardTitle });
  cardItem.parent.parent = item.parent.parent;
  return cardItem;
}
