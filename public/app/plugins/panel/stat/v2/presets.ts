import { omit } from 'lodash';

import {
  FieldColorModeId,
  type FieldConfigSource,
  FieldType,
  type VisualizationPresetsSupplier,
  type VisualizationSuggestion,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { BigValueGraphMode, type GraphFieldConfig, PercentChangeColorMode } from '@grafana/schema';

import { defaultOptions } from '../panelcfg.gen';
import { MAX_STAT_PREVIEW_SERIES, STAT_CARD_OPTIONS } from '../suggestions';

import { type StatV2Options } from './types';

type StatV2Preset = VisualizationSuggestion<StatV2Options, GraphFieldConfig>;

const PRESET_CARD_OPTIONS: StatV2Preset['cardOptions'] = {
  ...STAT_CARD_OPTIONS,
  previewModifier: (s) => {
    if (s.options?.reduceOptions?.values) {
      s.options.reduceOptions.limit = MAX_STAT_PREVIEW_SERIES;
    }
  },
};

const makePreset = (preset: Omit<StatV2Preset, 'cardOptions'>): StatV2Preset => ({
  ...preset,
  cardOptions: PRESET_CARD_OPTIONS,
});

// textMode and showPercentChange are v1 options that v2 replaces with showLabel and comparison. Leaving them
// out keeps the values saved on the panel, so turning the v2 flag off does not change how v1 renders it.
const BASE_OPTIONS: Partial<StatV2Options> = {
  ...omit(defaultOptions, ['textMode', 'showPercentChange']),
  graphMode: BigValueGraphMode.Area,
  percentChangeColorMode: PercentChangeColorMode.Standard,
  colorStyle: 'default',
  showLabel: true,
  labelText: '',
  showValue: true,
  size: 'medium',
  layout: 'wide',
  comparison: 'short',
  comparisonValue: 'percent',
};

const FIXED_BLUE_FIELD_CONFIG: FieldConfigSource<Partial<GraphFieldConfig>> = {
  defaults: { color: { mode: FieldColorModeId.Fixed, fixedColor: 'blue' } },
  overrides: [],
};

const THRESHOLDS_FIELD_CONFIG: FieldConfigSource<Partial<GraphFieldConfig>> = {
  defaults: { color: { mode: FieldColorModeId.Thresholds } },
  overrides: [],
};

const smallPreset = () =>
  makePreset({
    name: t('stat.presets.small', 'Small'),
    description: t('stat.presets.small-desc', 'Compact card with the chart behind the stat'),
    options: { ...BASE_OPTIONS, size: 'small', comparison: 'short' },
    fieldConfig: FIXED_BLUE_FIELD_CONFIG,
  });

const mediumPreset = () =>
  makePreset({
    name: t('stat.presets.medium', 'Medium'),
    description: t('stat.presets.medium-desc', 'Stat with a comparison badge and the chart behind it'),
    options: { ...BASE_OPTIONS, comparison: 'full' },
    fieldConfig: FIXED_BLUE_FIELD_CONFIG,
  });

const mediumTallPreset = () =>
  makePreset({
    name: t('stat.presets.medium-tall', 'Medium tall'),
    description: t('stat.presets.medium-tall-desc', 'Stat and comparison with the chart below'),
    options: { ...BASE_OPTIONS, layout: 'tall', comparison: 'full' },
    fieldConfig: FIXED_BLUE_FIELD_CONFIG,
  });

const largePreset = () =>
  makePreset({
    name: t('stat.presets.large', 'Large'),
    description: t('stat.presets.large-desc', 'Large stat with a chart that has its own grid and time labels'),
    options: { ...BASE_OPTIONS, size: 'large', comparison: 'full' },
    fieldConfig: FIXED_BLUE_FIELD_CONFIG,
  });

const columnsPreset = () =>
  makePreset({
    name: t('stat.presets.columns', 'Columns'),
    description: t('stat.presets.columns-desc', 'One column per series, each with its own chart'),
    options: { ...BASE_OPTIONS, comparison: 'short' },
    fieldConfig: FIXED_BLUE_FIELD_CONFIG,
  });

const bandsPreset = () =>
  makePreset({
    name: t('stat.presets.bands', 'Bands'),
    description: t('stat.presets.bands-desc', 'Series stacked as bands, with the chart beside each stat'),
    options: { ...BASE_OPTIONS, layout: 'tall', comparison: 'short' },
    fieldConfig: FIXED_BLUE_FIELD_CONFIG,
  });

// The wash style colors the stat text, the chart and a faint wash of the panel from the thresholds. The
// presets keep the neutral ones' sizes and layouts, so each can be picked with or without color.
const washedPreset = (name: string, description: string, from: StatV2Preset): StatV2Preset =>
  makePreset({
    name,
    description,
    options: { ...from.options, colorStyle: 'wash' },
    fieldConfig: THRESHOLDS_FIELD_CONFIG,
  });

const mediumWashPreset = () =>
  washedPreset(
    t('stat.presets.medium-wash', 'Medium wash'),
    t('stat.presets.medium-wash-desc', 'Medium stat colored by thresholds, with a faint wash of the color'),
    mediumPreset()
  );

const smallWashPreset = () =>
  washedPreset(
    t('stat.presets.small-wash', 'Small wash'),
    t('stat.presets.small-wash-desc', 'Compact card colored by thresholds, with a faint wash of the color'),
    smallPreset()
  );

const largeWashPreset = () =>
  washedPreset(
    t('stat.presets.large-wash', 'Large wash'),
    t('stat.presets.large-wash-desc', 'Large stat colored by thresholds, with a faint wash of the color'),
    largePreset()
  );

const columnsWashPreset = () =>
  washedPreset(
    t('stat.presets.columns-wash', 'Columns wash'),
    t('stat.presets.columns-wash-desc', 'One column per series, each colored by its thresholds'),
    columnsPreset()
  );

const bandsWashPreset = () =>
  washedPreset(
    t('stat.presets.bands-wash', 'Bands wash'),
    t('stat.presets.bands-wash-desc', 'Series stacked as bands, each colored by its thresholds'),
    bandsPreset()
  );

const FEW_SERIES_THRESHOLD = 5;

export const statV2PresetsSupplier: VisualizationPresetsSupplier<StatV2Options, GraphFieldConfig> = ({
  dataSummary,
}) => {
  if (!dataSummary?.hasData || !dataSummary.hasFieldType(FieldType.number)) {
    return [];
  }

  const seriesCount = dataSummary.fieldCountByType(FieldType.number);

  if (seriesCount === 1) {
    return [
      mediumWashPreset(),
      smallWashPreset(),
      largeWashPreset(),
      mediumPreset(),
      smallPreset(),
      largePreset(),
      mediumTallPreset(),
    ];
  }

  if (seriesCount < FEW_SERIES_THRESHOLD) {
    return [columnsWashPreset(), bandsWashPreset(), columnsPreset(), bandsPreset()];
  }

  return [bandsWashPreset(), columnsWashPreset(), bandsPreset(), columnsPreset()];
};
