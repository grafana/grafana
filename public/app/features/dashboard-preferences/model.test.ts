import { config } from '@grafana/runtime';
import { defaultTimeSettingsSpec } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { type DashboardPreferences, type DashboardPreferencesSpec } from 'app/api/clients/dashboard/v2beta1';

import {
  buildPreferencesPatch,
  countPatchChanges,
  effectiveIntervals,
  fieldForErrorPath,
  folderTierName,
  getGrafanaDefaults,
  isAllowedRefresh,
  isAllowedRefreshInterval,
  ORG_TIER_NAME,
  rebaseOnSave,
  resetFields,
  toInherited,
  toPreferenceValues,
  userTierName,
} from './model';

const tier = (spec: DashboardPreferencesSpec, resourceVersion = '1'): DashboardPreferences => ({
  metadata: { name: 'namespace', resourceVersion },
  spec,
});

describe('buildPreferencesPatch', () => {
  it('returns undefined when nothing changed', () => {
    expect(buildPreferencesPatch(tier({ dashboard: { preload: true } }), { preload: true })).toBeUndefined();
  });

  it('returns undefined when an unchanged time range and intervals are new objects', () => {
    const stored = tier({
      dashboard: { timeRange: { from: 'now-1h', to: 'now' }, autoRefreshIntervals: ['1m', '5m'] },
    });
    expect(
      buildPreferencesPatch(stored, { timeRange: { from: 'now-1h', to: 'now' }, autoRefreshIntervals: ['1m', '5m'] })
    ).toBeUndefined();
  });

  it('sends only changed fields, with null for a reverted field', () => {
    expect(
      buildPreferencesPatch(tier({ dashboard: { preload: true, cursorSync: 'Crosshair' } }), { cursorSync: 'Tooltip' })
    ).toEqual({ spec: { dashboard: { preload: null, cursorSync: 'Tooltip' } } });
  });

  it('creates from no tier', () => {
    expect(buildPreferencesPatch(undefined, { timeRange: { from: 'now-24h', to: 'now' } })).toEqual({
      spec: { dashboard: { timeRange: { from: 'now-24h', to: 'now' } } },
    });
  });

  it('turns empty intervals into null', () => {
    expect(
      buildPreferencesPatch(tier({ dashboard: { autoRefreshIntervals: ['1m'] } }), { autoRefreshIntervals: [] })
    ).toEqual({ spec: { dashboard: { autoRefreshIntervals: null } } });
  });

  it('sends nothing for empty intervals on a tier that had none', () => {
    expect(buildPreferencesPatch(tier({}), { autoRefreshIntervals: [] })).toBeUndefined();
  });

  it('rewrites reset with resourceVersion when setting a reset field', () => {
    const stored = tier({ reset: ['dashboard.autoRefresh', 'dashboard.cursorSync'] }, '42');
    expect(buildPreferencesPatch(stored, { autoRefresh: '1m' })).toEqual({
      metadata: { resourceVersion: '42' },
      spec: { dashboard: { autoRefresh: '1m' }, reset: ['dashboard.cursorSync'] },
    });
  });

  it('clears reset with resourceVersion when its last field is set', () => {
    expect(buildPreferencesPatch(tier({ reset: ['dashboard.preload'] }, '7'), { preload: false })).toEqual({
      metadata: { resourceVersion: '7' },
      spec: { dashboard: { preload: false }, reset: null },
    });
  });

  it('leaves reset alone when only other fields change', () => {
    expect(buildPreferencesPatch(tier({ reset: ['panels.legend.placement'] }), { preload: true })).toEqual({
      spec: { dashboard: { preload: true } },
    });
  });
});

describe('buildPreferencesPatch with clearResets', () => {
  it('removes a cleared reset from spec.reset and pins the version', () => {
    const stored = tier({ reset: ['dashboard.preload', 'dashboard.cursorSync'] }, '7');
    expect(buildPreferencesPatch(stored, {}, ['preload'])).toEqual({
      metadata: { resourceVersion: '7' },
      spec: { reset: ['dashboard.cursorSync'] },
    });
  });

  it('sends reset: null when the last reset is cleared', () => {
    expect(buildPreferencesPatch(tier({ reset: ['dashboard.preload'] }, '7'), {}, ['preload'])).toEqual({
      metadata: { resourceVersion: '7' },
      spec: { reset: null },
    });
  });

  it('keeps resets for other sections when clearing a dashboard reset', () => {
    const stored = tier({ reset: ['panels.legend.placement', 'dashboard.preload'] }, '3');
    expect(buildPreferencesPatch(stored, {}, ['preload'])).toEqual({
      metadata: { resourceVersion: '3' },
      spec: { reset: ['panels.legend.placement'] },
    });
  });

  it('is not undefined when it only clears a reset', () => {
    const patch = buildPreferencesPatch(tier({ reset: ['dashboard.preload'] }), {}, ['preload']);
    expect(patch).toBeDefined();
    expect(countPatchChanges(tier({ reset: ['dashboard.preload'] }), patch)).toBe(1);
  });

  it('clears a reset and sets another field in one patch', () => {
    const stored = tier({ reset: ['dashboard.preload'] }, '9');
    expect(buildPreferencesPatch(stored, { cursorSync: 'Tooltip' }, ['preload'])).toEqual({
      metadata: { resourceVersion: '9' },
      spec: { dashboard: { cursorSync: 'Tooltip' }, reset: null },
    });
  });

  it('returns undefined when the cleared field was not reset', () => {
    expect(buildPreferencesPatch(tier({ reset: ['dashboard.cursorSync'] }), {}, ['preload'])).toBeUndefined();
  });
});

describe('resetFields', () => {
  it('lists dashboard fields only', () => {
    expect(resetFields({ reset: ['dashboard.preload', 'panels.legend.placement'] })).toEqual(['preload']);
  });

  it('returns nothing without a spec', () => {
    expect(resetFields(undefined)).toEqual([]);
  });
});

describe('countPatchChanges', () => {
  it('counts dashboard keys and the resets a patch clears', () => {
    const stored = tier({ reset: ['dashboard.preload', 'dashboard.cursorSync'] }, '2');
    const patch = buildPreferencesPatch(stored, { autoRefresh: '1m' }, ['preload']);
    expect(countPatchChanges(stored, patch)).toBe(2);
  });

  it('counts a field that is set over its reset once', () => {
    const stored = tier({ reset: ['dashboard.preload'] }, '2');
    expect(countPatchChanges(stored, buildPreferencesPatch(stored, { preload: true }))).toBe(1);
  });

  it('is zero without a patch', () => {
    expect(countPatchChanges(undefined, undefined)).toBe(0);
  });
});

describe('toInherited', () => {
  it('keeps dashboard values and sources', () => {
    expect(
      toInherited({
        spec: { dashboard: { preload: true } },
        sources: {
          'dashboard.preload': { tier: 'org', name: 'namespace' },
          'panels.legend.placement': { tier: 'org', name: 'namespace' },
        },
      })
    ).toEqual({ values: { preload: true }, sources: { preload: { tier: 'org', name: 'namespace' } } });
  });

  it('treats an inherited reset as nothing inherited', () => {
    const inherited = toInherited({
      spec: { dashboard: { cursorSync: 'Tooltip' } },
      sources: { 'dashboard.cursorSync': { tier: 'folder', name: 'folder-a', reset: true } },
    });
    expect(inherited.values).not.toHaveProperty('cursorSync');
    expect(inherited.sources).not.toHaveProperty('cursorSync');
  });

  it('returns nothing without a merged response', () => {
    expect(toInherited(undefined)).toEqual({ values: {}, sources: {} });
  });
});

describe('tier names', () => {
  it('names each tier', () => {
    expect(ORG_TIER_NAME).toBe('namespace');
    expect(folderTierName('abc')).toBe('folder-abc');
    expect(userTierName('u1')).toBe('user-u1');
  });
});

describe('toPreferenceValues', () => {
  it('treats reset fields as unset', () => {
    expect(toPreferenceValues({ dashboard: { preload: true }, reset: ['dashboard.cursorSync'] })).toEqual({
      preload: true,
    });
  });

  it('returns no values without a tier', () => {
    expect(toPreferenceValues(undefined)).toEqual({});
  });
});

describe('fieldForErrorPath', () => {
  it.each([
    ['spec.dashboard.autoRefreshIntervals.1', 'autoRefreshIntervals'],
    ['spec.dashboard.timeRange.from', 'timeRange'],
    ['spec.dashboard.preload', 'preload'],
    ['spec.reset.1', undefined],
    ['metadata.name', undefined],
  ])('maps %s', (path, field) => {
    expect(fieldForErrorPath(path)).toBe(field);
  });
});

describe('getGrafanaDefaults', () => {
  const original = config.dashboardDefaultPreload;
  afterEach(() => {
    config.dashboardDefaultPreload = original;
  });

  it('uses the server preload setting and the dashboard schema defaults', () => {
    config.dashboardDefaultPreload = true;
    expect(getGrafanaDefaults()).toEqual({
      preload: true,
      timeRange: { from: 'now-6h', to: 'now' },
      autoRefresh: '',
      autoRefreshIntervals: defaultTimeSettingsSpec().autoRefreshIntervals,
      cursorSync: 'Off',
    });
  });
});

describe('getGrafanaDefaults with a minimum refresh interval', () => {
  const original = config.minRefreshInterval;
  afterEach(() => {
    config.minRefreshInterval = original;
  });

  it('leaves out default intervals below the minimum', () => {
    config.minRefreshInterval = '30s';
    const intervals = getGrafanaDefaults().autoRefreshIntervals;
    expect(intervals).not.toContain('5s');
    expect(intervals).not.toContain('10s');
    expect(intervals).toContain('30s');
  });
});

describe('rebaseOnSave', () => {
  it('takes the saved value of every field not edited since the save, and keeps the edits', () => {
    const submitted = { preload: true, cursorSync: 'Off' as const };
    const current = { preload: true, cursorSync: 'Tooltip' as const, autoRefresh: '1m' };
    const saved = { preload: true, cursorSync: 'Off' as const, timeRange: { from: 'now-1h', to: 'now' } };

    expect(rebaseOnSave(submitted, current, saved)).toEqual({
      preload: true,
      cursorSync: 'Tooltip',
      autoRefresh: '1m',
      timeRange: { from: 'now-1h', to: 'now' },
    });
  });

  it('drops a field the save cleared when it was not edited since', () => {
    expect(rebaseOnSave({ preload: true }, { preload: true }, {})).toEqual({});
  });
});

describe('effectiveIntervals', () => {
  it('uses the set intervals', () => {
    expect(effectiveIntervals({ autoRefreshIntervals: ['1m', '5m'] })).toEqual(['1m', '5m']);
  });

  it('falls back to the default intervals', () => {
    expect(effectiveIntervals({})).toEqual(defaultTimeSettingsSpec().autoRefreshIntervals);
  });
});

describe('isAllowedRefresh', () => {
  const original = config.minRefreshInterval;
  afterEach(() => {
    config.minRefreshInterval = original;
  });

  it('rejects intervals below the minimum and ones that do not parse', () => {
    config.minRefreshInterval = '10s';
    expect(isAllowedRefresh('5s')).toBe(false);
    expect(isAllowedRefresh('1m')).toBe(true);
    expect(isAllowedRefresh('nonsense')).toBe(false);
  });

  it('accepts auto, as the API does', () => {
    config.minRefreshInterval = '10s';
    expect(isAllowedRefresh('auto')).toBe(true);
  });
});

describe('isAllowedRefreshInterval', () => {
  const original = config.minRefreshInterval;
  afterEach(() => {
    config.minRefreshInterval = original;
  });

  it('rejects auto, as the API does for intervals', () => {
    expect(isAllowedRefreshInterval('auto')).toBe(false);
  });

  it('applies the same minimum as isAllowedRefresh', () => {
    config.minRefreshInterval = '10s';
    expect(isAllowedRefreshInterval('5s')).toBe(false);
    expect(isAllowedRefreshInterval('1m')).toBe(true);
  });
});
