import { dateMath, rangeUtil } from '@grafana/data';
import { isFetchError } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import {
  type DashboardCursorSync,
  type Spec as DashboardV2Spec,
  defaultTimeSettingsSpec,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';
import {
  type DashboardPreferencesDashboardDefaults,
  type GetMergedDashboardPreferencesApiArg,
  dashboardAPIv2beta1,
} from 'app/api/clients/dashboard/v2beta1';
import { AutoRefreshInterval, contextSrv } from 'app/core/services/context_srv';
import { type DashboardDataDTO } from 'app/types/dashboard';
import { dispatch } from 'app/types/store';

import { transformCursorSyncV2ToV1 } from './transformToV1TypesUtils';

/** The merged dashboard preferences a new dashboard starts from, reduced to values it can use. */
export interface CreationPreferences {
  preload?: boolean;
  autoRefresh?: string;
  autoRefreshIntervals?: string[];
  timeRange?: { from: string; to: string };
  cursorSync?: DashboardCursorSync;
}

const isCursorSync = (value: unknown): value is DashboardCursorSync =>
  value === 'Off' || value === 'Crosshair' || value === 'Tooltip';

const toMs = (interval: string): number | undefined => {
  try {
    return rangeUtil.intervalToMs(interval);
  } catch {
    return undefined;
  }
};

// contextSrv only parses an interval when a minimum refresh interval is configured.
const isAllowedRefresh = (interval: string): boolean =>
  toMs(interval) !== undefined && contextSrv.isAllowedInterval(interval);

/**
 * The refresh picker only runs a refresh that is one of its intervals, so a refresh that isn't is
 * rounded the way the picker rounds one from the URL: down to the nearest interval, or up to the
 * shortest when every interval is longer.
 */
const toAllowedRefresh = (refresh: string, intervals: string[]): string | undefined => {
  const refreshMs = toMs(refresh);
  if (refreshMs === undefined) {
    return undefined;
  }
  const byLength = intervals
    .map((interval) => ({ interval, ms: rangeUtil.intervalToMs(interval) }))
    .sort((a, b) => a.ms - b.ms);
  const notLonger = byLength.filter(({ ms }) => ms <= refreshMs);
  return (notLonger[notLonger.length - 1] ?? byLength[0])?.interval;
};

/**
 * Keeps the values a new dashboard can use. The API checks refresh values against the minimum
 * refresh interval when a tier is written, but the minimum can be raised later, and a refresh
 * below it would make the dashboard's first save fail. The refresh and its intervals can also come
 * from different tiers.
 */
export function toCreationPreferences(defaults: DashboardPreferencesDashboardDefaults = {}): CreationPreferences {
  const preferences: CreationPreferences = {};

  if (defaults.preload !== undefined) {
    preferences.preload = defaults.preload;
  }

  const intervals = defaults.autoRefreshIntervals?.filter(isAllowedRefresh);
  if (intervals?.length) {
    preferences.autoRefreshIntervals = intervals;
  }

  if (defaults.autoRefresh !== undefined) {
    // An empty string turns auto refresh off, and auto isn't one of the intervals.
    const autoRefresh =
      defaults.autoRefresh === '' || defaults.autoRefresh === AutoRefreshInterval
        ? defaults.autoRefresh
        : toAllowedRefresh(
            defaults.autoRefresh,
            preferences.autoRefreshIntervals ?? defaultTimeSettingsSpec().autoRefreshIntervals.filter(isAllowedRefresh)
          );
    if (autoRefresh !== undefined) {
      preferences.autoRefresh = autoRefresh;
    }
  }

  const { from, to } = defaults.timeRange ?? {};
  if (from && to && dateMath.isValid(from) && dateMath.isValid(to)) {
    preferences.timeRange = { from, to };
  }

  if (isCursorSync(defaults.cursorSync)) {
    preferences.cursorSync = defaults.cursorSync;
  }

  return preferences;
}

// Refetched every time, because another admin may have changed a tier since the last new dashboard.
async function fetchMerged(arg: GetMergedDashboardPreferencesApiArg) {
  const request = dispatch(
    dashboardAPIv2beta1.endpoints.getMergedDashboardPreferences.initiate(arg, { forceRefetch: true })
  );
  try {
    return await request.unwrap();
  } finally {
    request.unsubscribe();
  }
}

const isUnusableFolder = (err: unknown) => isFetchError(err) && [400, 403, 404].includes(err.status);

/**
 * Fetches the preferences a dashboard created in the folder starts from. Never throws: a failed
 * fetch leaves the new dashboard with the built-in defaults instead of blocking its creation.
 */
export async function fetchCreationPreferences(folderUid?: string): Promise<CreationPreferences> {
  if (!getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaDashboardPreferences, false)) {
    return {};
  }

  const folder = folderUid && folderUid !== 'general' ? folderUid : undefined;
  try {
    let merged;
    try {
      merged = await fetchMerged(folder ? { folder } : {});
    } catch (err) {
      // A dashboard can't be saved in a folder that is gone or that the user can't read, so it
      // starts from the top level, keeping the org and user preferences.
      if (!folder || !isUnusableFolder(err)) {
        throw err;
      }
      merged = await fetchMerged({});
    }
    return toCreationPreferences(merged.spec.dashboard);
  } catch (err) {
    console.warn('Failed to load dashboard preferences for a new dashboard', err);
    return {};
  }
}

export function applyCreationPreferencesV1(dashboard: DashboardDataDTO, preferences: CreationPreferences) {
  if (preferences.preload !== undefined) {
    dashboard.preload = preferences.preload;
  }
  if (preferences.autoRefresh !== undefined) {
    dashboard.refresh = preferences.autoRefresh;
  }
  if (preferences.autoRefreshIntervals) {
    dashboard.timepicker = { ...dashboard.timepicker, refresh_intervals: preferences.autoRefreshIntervals };
  }
  if (preferences.timeRange) {
    dashboard.time = { ...preferences.timeRange };
  }
  if (preferences.cursorSync) {
    dashboard.graphTooltip = transformCursorSyncV2ToV1(preferences.cursorSync);
  }
}

export function applyCreationPreferencesV2(spec: DashboardV2Spec, preferences: CreationPreferences) {
  if (preferences.preload !== undefined) {
    spec.preload = preferences.preload;
  }
  if (preferences.autoRefresh !== undefined) {
    spec.timeSettings.autoRefresh = preferences.autoRefresh;
  }
  if (preferences.autoRefreshIntervals) {
    spec.timeSettings.autoRefreshIntervals = preferences.autoRefreshIntervals;
  }
  if (preferences.timeRange) {
    spec.timeSettings.from = preferences.timeRange.from;
    spec.timeSettings.to = preferences.timeRange.to;
  }
  if (preferences.cursorSync) {
    spec.cursorSync = preferences.cursorSync;
  }
}
