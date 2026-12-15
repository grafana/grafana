import { type PanelModel } from '@grafana/data';

import {
  needsComparisonMigration,
  needsSizeMigration,
  shouldMigrateStatV2,
  statV2MigrationHandler,
} from './migrations';
import { type StatV2Options } from './types';

function panel(options: Partial<StatV2Options>, pluginVersion = '12.0.0'): PanelModel<StatV2Options> {
  return {
    options,
    pluginVersion,
    fieldConfig: { defaults: {}, overrides: [] },
  } as unknown as PanelModel<StatV2Options>;
}

describe('Stat v2 migrations', () => {
  describe('size', () => {
    it('migrates a saved panel without a size to small', () => {
      const result = statV2MigrationHandler(panel({ colorMode: 'value' as never }));

      expect(result.size).toBe('small');
    });

    it('runs for saved panels even when the plugin version is unchanged', () => {
      expect(shouldMigrateStatV2(panel({ colorMode: 'value' as never }, '99.0.0'))).toBe(true);
    });

    it('leaves a new panel without options to get the default size', () => {
      const result = statV2MigrationHandler(panel({}));

      expect(result.size).toBeUndefined();
      expect(needsSizeMigration({})).toBe(false);
      expect(needsSizeMigration(undefined)).toBe(false);
    });

    it('keeps a size that is already saved', () => {
      expect(statV2MigrationHandler(panel({ colorMode: 'value' as never, size: 'large' })).size).toBe('large');
    });

    it('does not touch the layout of a saved panel', () => {
      expect(statV2MigrationHandler(panel({ colorMode: 'value' as never })).layout).toBeUndefined();
    });
  });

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
    expect(shouldMigrateStatV2(panel({ showPercentChange: true, size: 'medium' }))).toBe(true);
    expect(shouldMigrateStatV2(panel({ showPercentChange: false, size: 'medium' }))).toBe(false);
    expect(shouldMigrateStatV2(panel({ showPercentChange: true, comparison: 'off', size: 'medium' }))).toBe(false);
  });

  it('handles panels with no options', () => {
    expect(needsComparisonMigration(undefined)).toBe(false);
  });
});
