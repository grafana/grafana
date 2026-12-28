import { isEmpty, isNil, omitBy, pick } from 'lodash';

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
  if (!histogramKeys.some((key) => key in options)) {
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
    panel.fieldConfig = {
      ...panel.fieldConfig,
      defaults: { ...panel.fieldConfig?.defaults, custom: { ...panel.fieldConfig?.defaults?.custom, ...custom } },
      // Appended, because the current list already holds the rules the caller kept or restored.
      overrides: [...(panel.fieldConfig?.overrides ?? []), ...customOverrides],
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
