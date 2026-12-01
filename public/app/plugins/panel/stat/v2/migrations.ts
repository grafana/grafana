import { type PanelModel } from '@grafana/data';
import { sharedSingleStatMigrationHandler } from '@grafana/ui';

import { mapLegacyColorMode } from './color/colorStyle';
import { mapLegacyTextMode } from './label';
import { LEGACY_SIZE } from './layout/typeSpec';
import { type StatV2Options } from './types';

// Panels saved with the v1 percent change switch on become a comparison showing the percent change.
// Only panels with the switch on are touched; everything else keeps its saved options as they are.
export function needsComparisonMigration(options: Partial<StatV2Options> | undefined): boolean {
  return options?.showPercentChange === true && options.comparison === undefined;
}

// A panel that already has options but no size was saved before the size option existed. New panels have no
// options yet, so they get the default size (medium) instead.
export function needsSizeMigration(options: Partial<StatV2Options> | undefined): boolean {
  return options !== undefined && Object.keys(options).length > 0 && options.size === undefined;
}

// A saved panel's v1 color mode becomes the matching v2 style, so the options show what the panel looks like.
function needsColorMigration(options: Partial<StatV2Options> | undefined): boolean {
  return options !== undefined && Object.keys(options).length > 0 && options.colorStyle === undefined;
}

function needsLabelMigration(options: Partial<StatV2Options> | undefined): boolean {
  return options !== undefined && Object.keys(options).length > 0 && options.showLabel === undefined;
}

export function statV2MigrationHandler(panel: PanelModel<StatV2Options>): StatV2Options {
  let options: StatV2Options = { ...panel.options, ...sharedSingleStatMigrationHandler(panel) };

  if (needsSizeMigration(panel.options)) {
    options = { ...options, size: LEGACY_SIZE };
  }

  if (needsColorMigration(panel.options)) {
    options = { ...options, colorStyle: mapLegacyColorMode(options.colorMode) };
  }

  if (needsLabelMigration(panel.options)) {
    options = { ...options, showLabel: mapLegacyTextMode(options.textMode) };
  }

  if (needsComparisonMigration(options)) {
    options = { ...options, comparison: 'full', comparisonValue: 'percent' };
  }

  return options;
}

export function shouldMigrateStatV2(panel: PanelModel<StatV2Options>): boolean {
  return (
    needsSizeMigration(panel.options) ||
    needsColorMigration(panel.options) ||
    needsLabelMigration(panel.options) ||
    needsComparisonMigration(panel.options)
  );
}
