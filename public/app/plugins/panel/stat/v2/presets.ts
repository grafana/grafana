import { type VisualizationPresetsSupplier } from '@grafana/data';
import { type GraphFieldConfig } from '@grafana/schema';

import { statPresetsSupplier } from '../presets';

import { mapLegacyTextMode } from './label';
import { type StatV2Options } from './types';

/**
 * The v1 presets, with their text mode turned into the label options. A preset's options replace the panel's,
 * so a preset that left `showLabel` or `labelText` out would keep whatever the panel had saved, and
 * showLabel takes precedence over the text mode.
 */
export const statV2PresetsSupplier: VisualizationPresetsSupplier<StatV2Options, GraphFieldConfig> = (context) =>
  (statPresetsSupplier(context) ?? []).map((preset) => {
    const { textMode, ...options } = preset.options ?? {};
    return { ...preset, options: { ...options, showLabel: mapLegacyTextMode(textMode), labelText: '' } };
  });
