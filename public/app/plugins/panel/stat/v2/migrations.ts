import { type PanelModel } from '@grafana/data';
import { sharedSingleStatMigrationHandler } from '@grafana/ui';

import { type StatV2Options } from './types';

// Panels saved with the v1 percent change switch on become a comparison showing the percent change.
// Only panels with the switch on are touched; everything else keeps its saved options as they are.
export function needsComparisonMigration(options: Partial<StatV2Options> | undefined): boolean {
  return options?.showPercentChange === true && options.comparison === undefined;
}

export function statV2MigrationHandler(panel: PanelModel<StatV2Options>): StatV2Options {
  const options: StatV2Options = { ...panel.options, ...sharedSingleStatMigrationHandler(panel) };

  if (!needsComparisonMigration(options)) {
    return options;
  }

  return { ...options, comparison: 'full', comparisonValue: 'percent' };
}

export function shouldMigrateStatV2(panel: PanelModel<StatV2Options>): boolean {
  return needsComparisonMigration(panel.options);
}
