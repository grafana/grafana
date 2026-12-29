import { config } from '@grafana/runtime';
import { defaultTimeSettingsSpec } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { type DashboardPreferences, type DashboardPreferencesSpec } from 'app/api/clients/dashboard/v2beta1';

import {
  buildPreferencesPatch,
  effectiveIntervals,
  fieldForErrorPath,
  getGrafanaDefaults,
  isAllowedRefresh,
  isAllowedRefreshInterval,
  rebaseOnSave,
  toPreferenceValues,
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
