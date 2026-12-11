import { type PanelModel } from '@grafana/data';

import { needsComparisonMigration, shouldMigrateStatV2, statV2MigrationHandler } from './migrations';
import { type StatV2Options } from './types';

function panel(options: Partial<StatV2Options>, pluginVersion = '12.0.0'): PanelModel<StatV2Options> {
  return {
    options,
    pluginVersion,
    fieldConfig: { defaults: {}, overrides: [] },
  } as unknown as PanelModel<StatV2Options>;
}

describe('Stat v2 migrations', () => {
  it('maps a panel with percent change on to a comparison showing the percent', () => {
    const result = statV2MigrationHandler(panel({ showPercentChange: true }));

    expect(result.comparison).toBe('full');
    expect(result.comparisonValue).toBe('percent');
  });

  it('keeps the v1 options so the panel still works with the flag off', () => {
    const result = statV2MigrationHandler(
      panel({ showPercentChange: true, percentChangeColorMode: 'inverted' as never })
    );

    expect(result.showPercentChange).toBe(true);
    expect(result.percentChangeColorMode).toBe('inverted');
  });

  it('does not add a comparison to panels with percent change off', () => {
    const result = statV2MigrationHandler(panel({ showPercentChange: false }));

    expect(result.comparison).toBeUndefined();
    expect(result.comparisonValue).toBeUndefined();
  });

  it('does not add a comparison to panels without the option', () => {
    expect(statV2MigrationHandler(panel({})).comparison).toBeUndefined();
  });

  it('does not overwrite a comparison that is already set', () => {
    const result = statV2MigrationHandler(
      panel({ showPercentChange: true, comparison: 'short', comparisonValue: 'absolute' })
    );

    expect(result.comparison).toBe('short');
    expect(result.comparisonValue).toBe('absolute');
  });

  it('runs on already saved panels regardless of the saved plugin version', () => {
    expect(shouldMigrateStatV2(panel({ showPercentChange: true }, '99.0.0'))).toBe(true);
    expect(shouldMigrateStatV2(panel({ showPercentChange: false }))).toBe(false);
    expect(shouldMigrateStatV2(panel({ showPercentChange: true, comparison: 'off' }))).toBe(false);
  });

  it('handles panels with no options', () => {
    expect(needsComparisonMigration(undefined)).toBe(false);
  });
});
