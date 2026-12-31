import { isEmpty, isEqual, isNil, omitBy, pick } from 'lodash';

import { type FieldConfigSource, type PanelTypeChangedHandler } from '@grafana/data';
import { LegendDisplayMode, SortOrder, StackingMode, TooltipDisplayMode } from '@grafana/schema';

import { defaultHistogramConfig } from './config';
import { type FieldConfig as HistogramFieldConfig, type Options } from './panelcfg.gen';

/*
 * This is called when the panel changes from another panel
 */
export const changeToHistogramPanelMigrationHandler: PanelTypeChangedHandler = (
  panel,
  prevPluginId,
  prevOptions,
  prevFieldConfig
) => {
  if (prevPluginId === 'graph') {
    const graphOptions: GraphOptions = prevOptions.angular;

    if (graphOptions.xaxis?.mode === 'histogram') {
      const { fieldConfig, options } = graphToHistogramOptions({
        ...prevOptions.angular,
        fieldConfig: prevFieldConfig,
      });

      panel.fieldConfig = fieldConfig; // Mutates the incoming panel

      return options;
    }
    return {};
  }

  const options = omitBy(pick(prevOptions, optionKeys), isNil);

  // Panel state always holds the previous plugin's defaults under the shared names (legend, fillOpacity),
  // so only a panel that was showing a histogram has settings worth keeping.
  if (prevOptions?.seriesType !== 'histogram' && !histogramKeys.some((key) => key in options)) {
    return {};
  }

  // The caller clears custom field config before this runs, so matching settings have to be put back here.
  const custom = omitBy(pick(prevFieldConfig?.defaults?.custom, customKeys), isNil);
  const customOverrides = (prevFieldConfig?.overrides ?? [])
    .map((rule) => ({
      ...rule,
      properties: rule.properties.filter((p) => customKeys.some((key) => p.id === `custom.${key}`)),
    }))
    .filter((rule) => rule.properties.length > 0);

  if (!isEmpty(custom) || customOverrides.length > 0) {
    // The current list holds the rules the caller kept or restored from this edit session. An imported property
    // replaces the same property under the same matcher, so a round trip applies it once and never grows the list.
    const overrides = (panel.fieldConfig?.overrides ?? []).map((rule) => ({ ...rule }));
    // Reusing a rule before the last import can reverse precedence for overlapping matchers.
    let lastImport = 0;
    for (const imported of customOverrides) {
      const ids = imported.properties.map((p) => p.id);
      let targetIndex = -1;
      for (const [index, rule] of overrides.entries()) {
        if (!isEqual(rule.matcher, imported.matcher)) {
          continue;
        }
        rule.properties = rule.properties.filter((p) => !ids.includes(p.id));
        if (index >= lastImport && targetIndex === -1) {
          targetIndex = index;
        }
      }
      if (targetIndex === -1) {
        targetIndex = overrides.length;
        overrides.push({ ...imported, properties: [] });
      }
      lastImport = targetIndex;
      const target = overrides[targetIndex];
      target.properties = [...target.properties, ...imported.properties];
    }

    panel.fieldConfig = {
      ...panel.fieldConfig,
      defaults: { ...panel.fieldConfig?.defaults, custom: { ...panel.fieldConfig?.defaults?.custom, ...custom } },
      overrides: overrides.filter((rule) => rule.properties.length > 0),
    };
  }

  return { ...panel.options, ...options };
};

const histogramKeys = ['bucketCount', 'bucketSize', 'bucketOffset', 'combine'];
const optionKeys = [...histogramKeys, 'legend', 'tooltip'];
const customKeys = ['stacking', 'lineWidth', 'fillOpacity', 'gradientMode'];

function graphToHistogramOptions(graphOptions: GraphOptions): {
  fieldConfig: FieldConfigSource;
  options: Options;
} {
  let histogramFieldConfig: HistogramFieldConfig = {};
  const options: Options = {
    legend: {
      displayMode: LegendDisplayMode.List,
      showLegend: true,
      placement: 'bottom',
      calcs: [],
    },
    tooltip: {
      mode: TooltipDisplayMode.Single,
      sort: SortOrder.None,
    },
    combine: false,
  };

  if (graphOptions.stack) {
    histogramFieldConfig.stacking = {
      mode: graphOptions.percentage ? StackingMode.Percent : StackingMode.Normal,
      group: defaultHistogramConfig.stacking!.group,
    };

    options.combine = false;
  }

  return {
    fieldConfig: {
      defaults: omitBy(
        {
          custom: histogramFieldConfig,
        },
        isNil
      ),
      overrides: [],
    },
    options,
  };
}

interface GraphOptions {
  stack?: boolean;
  percentage?: boolean;
  xaxis: {
    mode: 'series' | 'time' | 'histogram';
    values?: string[];
  };
}
