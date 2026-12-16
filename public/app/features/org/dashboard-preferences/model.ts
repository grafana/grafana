import { isEqual, omit, pick } from 'lodash';

import { rangeUtil } from '@grafana/data';
import { config } from '@grafana/runtime';
import { defaultTimeSettingsSpec } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import {
  type DashboardPreferences,
  type DashboardPreferencesDashboardDefaults,
  type DashboardPreferencesSpec,
} from 'app/api/clients/dashboard/v2beta1';
import { AutoRefreshInterval, contextSrv } from 'app/core/services/context_srv';

export type PreferenceField = 'preload' | 'timeRange' | 'autoRefresh' | 'autoRefreshIntervals' | 'cursorSync';

const PREFERENCE_FIELDS: PreferenceField[] = [
  'preload',
  'timeRange',
  'autoRefresh',
  'autoRefreshIntervals',
  'cursorSync',
];

type DashboardDefaults = Required<DashboardPreferencesDashboardDefaults>;

/** The fields one tier sets. A field that is absent comes from the next tier or Grafana's default. */
export type PreferenceValues = Partial<DashboardDefaults>;

export type PreferencesPatch = {
  metadata?: { resourceVersion: string };
  spec: {
    dashboard?: Partial<Record<PreferenceField, unknown>>;
    reset?: string[] | null;
  };
};

const resetPath = (field: PreferenceField) => `dashboard.${field}`;

export function getGrafanaDefaults(): DashboardDefaults {
  const timeSettings = defaultTimeSettingsSpec();
  return {
    preload: config.dashboardDefaultPreload,
    timeRange: { from: timeSettings.from, to: timeSettings.to },
    autoRefresh: timeSettings.autoRefresh,
    // New dashboards don't get intervals below the minimum, so neither does the form.
    autoRefreshIntervals: timeSettings.autoRefreshIntervals.filter(isAllowedRefresh),
    cursorSync: 'Off',
  };
}

export function toPreferenceValues(spec?: DashboardPreferencesSpec): PreferenceValues {
  const reset = new Set(spec?.reset ?? []);
  const values: PreferenceValues = { ...spec?.dashboard };
  for (const field of PREFERENCE_FIELDS) {
    if (values[field] === undefined || reset.has(resetPath(field))) {
      delete values[field];
    }
  }
  return values;
}

// The API rejects an empty interval list, so clearing every interval means clearing the field.
const normalize = (field: PreferenceField, value: unknown) =>
  field === 'autoRefreshIntervals' && Array.isArray(value) && value.length === 0 ? undefined : value;

/**
 * The merge patch that turns the stored tier into `values`, or undefined when nothing changed. Only
 * changed fields are sent, and `null` clears one. Setting a field the tier had reset also rewrites
 * `spec.reset`; merge patch replaces that list whole, so that patch is pinned to the tier's version.
 */
export function buildPreferencesPatch(
  stored: DashboardPreferences | undefined,
  values: PreferenceValues
): PreferencesPatch | undefined {
  const current = toPreferenceValues(stored?.spec);
  const storedReset = stored?.spec.reset ?? [];
  const dashboard: Partial<Record<PreferenceField, unknown>> = {};
  const unreset = new Set<string>();

  for (const field of PREFERENCE_FIELDS) {
    const next = normalize(field, values[field]);
    if (!isEqual(next, current[field])) {
      dashboard[field] = next ?? null;
    }
    if (next !== undefined && storedReset.includes(resetPath(field))) {
      unreset.add(resetPath(field));
    }
  }

  if (Object.keys(dashboard).length === 0) {
    return undefined;
  }

  const patch: PreferencesPatch = { spec: { dashboard } };
  if (unreset.size > 0) {
    const reset = storedReset.filter((path) => !unreset.has(path));
    patch.spec.reset = reset.length > 0 ? reset : null;
    if (stored?.metadata.resourceVersion) {
      patch.metadata = { resourceVersion: stored.metadata.resourceVersion };
    }
  }
  return patch;
}

/**
 * The form's values once saving `submitted` returns `saved`: a field edited while the save was in flight keeps the
 * edit, and every other field takes the saved value.
 */
export function rebaseOnSave(
  submitted: PreferenceValues,
  current: PreferenceValues,
  saved: PreferenceValues
): PreferenceValues {
  const untouched = PREFERENCE_FIELDS.filter((field) => isEqual(current[field], submitted[field]));
  return { ...omit(current, untouched), ...pick(saved, untouched) };
}

/** Maps a field path from a 422 response, such as `spec.dashboard.autoRefreshIntervals.1`, to its field. */
export function fieldForErrorPath(path: string): PreferenceField | undefined {
  const [spec, section, field] = path.split('.');
  if (spec !== 'spec' || section !== 'dashboard') {
    return undefined;
  }
  return PREFERENCE_FIELDS.find((candidate) => candidate === field);
}

export function effectiveIntervals(values: PreferenceValues): string[] {
  return values.autoRefreshIntervals?.length ? values.autoRefreshIntervals : getGrafanaDefaults().autoRefreshIntervals;
}

const toMs = (interval: string): number | undefined => {
  try {
    return rangeUtil.intervalToMs(interval);
  } catch {
    return undefined;
  }
};

// The API accepts `auto` and any parsable interval at or above the minimum. contextSrv only parses an
// interval when a minimum is configured, and getValidIntervals reads a minimum fixed at startup.
export const isAllowedRefresh = (interval: string): boolean =>
  interval === AutoRefreshInterval || (toMs(interval) !== undefined && contextSrv.isAllowedInterval(interval));

// The time picker adds its own Auto option, so the API rejects `auto` as an interval.
export const isAllowedRefreshInterval = (interval: string): boolean =>
  interval !== AutoRefreshInterval && isAllowedRefresh(interval);
