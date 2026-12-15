import { PanelPlugin } from '@grafana/data';
import { t } from '@grafana/i18n';
import { BigValueColorMode, BigValueGraphMode, BigValueTextMode, PercentChangeColorMode } from '@grafana/schema';
import { commonOptionsBuilder } from '@grafana/ui';

import { statPanelChangedHandler } from '../StatMigrations';
import { addStandardDataReduceOptions, addOrientationOption } from '../common';
import { defaultOptions } from '../panelcfg.gen';
import { statPresetsSupplier } from '../presets';
import { getStatQuickEdits } from '../quickEdits';
import { statSuggestionsSupplier } from '../suggestions';

import { StatPanel } from './StatPanel';
import { DEFAULT_LAYOUT, DEFAULT_SIZE } from './layout/typeSpec';
import { shouldMigrateStatV2, statV2MigrationHandler } from './migrations';
import { type StatV2Options } from './types';

function hasComparison(config: StatV2Options) {
  return (config.comparison ?? (config.showPercentChange ? 'full' : 'off')) !== 'off';
}

export const plugin = new PanelPlugin<StatV2Options>(StatPanel)
  .useFieldConfig()
  .setPanelOptions((builder) => {
    const mainCategory = [t('stat.category-stat-styles', 'Stat styles')];

    addStandardDataReduceOptions(builder);
    addOrientationOption(builder, mainCategory);
    commonOptionsBuilder.addTextSizeOptions(builder, { withTitle: true, withValue: true, withPercentChange: true });

    builder
      .addSelect({
        path: 'textMode',
        name: t('stat.name-text-mode', 'Text mode'),
        description: t('stat.description-text-mode', 'Control if name and value is displayed or just name'),
        category: mainCategory,
        settings: {
          options: [
            { value: BigValueTextMode.Auto, label: t('stat.text-mode-options.label-auto', 'Auto') },
            { value: BigValueTextMode.Value, label: t('stat.text-mode-options.label-value', 'Value') },
            {
              value: BigValueTextMode.ValueAndName,
              label: t('stat.text-mode-options.label-value-and-name', 'Value and name'),
            },
            { value: BigValueTextMode.Name, label: t('stat.text-mode-options.label-name', 'Name') },
            { value: BigValueTextMode.None, label: t('stat.text-mode-options.label-none', 'None') },
          ],
        },
        defaultValue: defaultOptions.textMode,
      })
      .addRadio({
        path: 'size',
        name: t('stat.name-size', 'Size'),
        category: mainCategory,
        settings: {
          options: [
            { value: 'small', label: t('stat.size-options.label-small', 'Small') },
            { value: 'medium', label: t('stat.size-options.label-medium', 'Medium') },
            { value: 'large', label: t('stat.size-options.label-large', 'Large') },
          ],
        },
        defaultValue: DEFAULT_SIZE,
      })
      .addRadio({
        path: 'layout',
        name: t('stat.name-layout', 'Layout'),
        category: mainCategory,
        settings: {
          options: [
            { value: 'wide', label: t('stat.layout-options.label-wide', 'Wide') },
            { value: 'tall', label: t('stat.layout-options.label-tall', 'Tall') },
          ],
        },
        defaultValue: DEFAULT_LAYOUT,
        showIf: (config) => config.size === 'medium' || config.size === 'large',
      });

    builder
      .addSelect({
        path: 'colorMode',
        name: t('stat.name-color-modcolor-mode-options.label', 'Color mode'),
        defaultValue: BigValueColorMode.Value,
        category: mainCategory,
        settings: {
          options: [
            { value: BigValueColorMode.None, label: t('stat.color-mode-options.label-none', 'None') },
            { value: BigValueColorMode.Value, label: t('stat.color-mode-options.label-value', 'Value') },
            {
              value: BigValueColorMode.Background,
              label: t('stat.color-mode-options.label-background-gradient', 'Background Gradient'),
            },
            {
              value: BigValueColorMode.BackgroundSolid,
              label: t('stat.color-mode-options.label-background-solid', 'Background Solid'),
            },
          ],
        },
      })
      .addRadio({
        path: 'graphMode',
        name: t('stat.name-graph-mode', 'Graph mode'),
        description: t('stat.description-graph-mode', 'Stat panel graph / sparkline mode'),
        category: mainCategory,
        defaultValue: defaultOptions.graphMode,
        settings: {
          options: [
            { value: BigValueGraphMode.None, label: t('stat.graph-mode.options.label-none', 'None') },
            { value: BigValueGraphMode.Area, label: t('stat.graph-mode.options.label-area', 'Area') },
          ],
        },
      })
      .addRadio({
        path: 'comparison',
        name: t('stat.name-comparison', 'Comparison'),
        category: mainCategory,
        settings: {
          options: [
            { value: 'off', label: t('stat.comparison-options.label-off', 'Off') },
            { value: 'short', label: t('stat.comparison-options.label-short', 'Short') },
            { value: 'full', label: t('stat.comparison-options.label-full', 'Full') },
          ],
        },
        defaultValue: 'off',
        showIf: (config) => !config.reduceOptions.values,
      })
      .addRadio({
        path: 'comparisonValue',
        name: t('stat.name-comparison-value', 'Comparison value'),
        category: mainCategory,
        settings: {
          options: [
            { value: 'percent', label: t('stat.comparison-value-options.label-percent', 'Percent') },
            { value: 'absolute', label: t('stat.comparison-value-options.label-absolute', 'Absolute') },
            { value: 'both', label: t('stat.comparison-value-options.label-both', 'Both') },
          ],
        },
        defaultValue: 'percent',
        showIf: (config) => !config.reduceOptions.values && hasComparison(config),
      })
      .addSelect({
        path: 'percentChangeColorMode',
        name: t('stat.percent-change-color-mode', 'Percent change color mode'),
        defaultValue: defaultOptions.percentChangeColorMode,
        category: mainCategory,
        settings: {
          options: [
            {
              value: PercentChangeColorMode.Standard,
              label: t('stat.percent-change-color-mode-options.label-standard', 'Standard'),
            },
            {
              value: PercentChangeColorMode.Inverted,
              label: t('stat.percent-change-color-mode-options.label-inverted', 'Inverted'),
            },
            {
              value: PercentChangeColorMode.SameAsValue,
              label: t('stat.percent-change-color-mode-options.label-same-as-value', 'Same as Value'),
            },
          ],
        },
        showIf: (config) => !config.reduceOptions.values && hasComparison(config),
      });
  })
  .setNoPadding()
  .setPanelChangeHandler(statPanelChangedHandler)
  .setSuggestionsSupplier(statSuggestionsSupplier)
  .setPresetsSupplier(statPresetsSupplier)
  .setQuickEdits(getStatQuickEdits)
  .setMigrationHandler(statV2MigrationHandler, shouldMigrateStatV2);
