import { Navigate, useLocation } from 'react-router-dom-v5-compat';

import { AppEvents } from '@grafana/data';
import { t } from '@grafana/i18n';
import { useDataSourceInstanceList } from '@grafana/runtime';
import { appEvents } from 'app/core/app_events';

import { RuleSource, type RulesFilter, getSearchFilterFromQuery } from '../search/rulesSearchParser';
import { parsePromQLStyleMatcherLooseSafe } from '../utils/matchers';

import {
  type AlertFilterKey,
  type AlertRuleFilter,
  STATE_API_VALUES,
  alertRuleSearchSchema,
} from './alert-rules/alertRuleFilters';
import {
  type RecordingFilterKey,
  type RecordingRuleFilter,
  recordingRuleSearchSchema,
} from './recording-rules/recordingRuleFilters';
import { setFilters } from './rule-search/setFilterValues';
import { type SharedFilterKey } from './rule-search/sharedFilters';

const ALERT_TARGET = '/alerting/rules/alert';
const RECORDING_TARGET = '/alerting/rules/recording';

/**
 * Redirect /alerting/list to the GMA alert or recording rules page, migrating legacy URL params.
 *
 * Decisions:
 *   - Target page is recording when ?ruleType=recording OR the ?search= has a `type:recording` token.
 *   - Legacy standalone params (dataSource, alertState, queryString) and old search tokens
 *     are mapped onto the typed filter each target page accepts, via `setFilters` + its schema.
 *     Filters the target page has no slot for are dropped with one warning that lists the keys only.
 *   - Search tokens win over standalone params for the same filter.
 *   - Data source names resolve to UIDs through the loaded data source list; unresolved names warn.
 *   - view=list is forwarded (bookmarked list mode); view=groups is dropped.
 */
export function RedirectOldListPage() {
  const { search, hash } = useLocation();
  const { items, isLoading } = useDataSourceInstanceList();

  if (isLoading) {
    return null;
  }

  const nameToUid = new Map<string, string>();
  for (const item of items) {
    nameToUid.set(item.name, item.uid);
  }
  return <Navigate replace to={`${buildListRedirectUrl(search, nameToUid)}${hash}`} />;
}

export function RedirectOldRecentlyDeletedPage() {
  return <Navigate replace to="/alerting/rules/alert/deleted" />;
}

// Exported for testing.
export function buildListRedirectUrl(locationSearch: string, dataSourceNameToUid: ReadonlyMap<string, string>): string {
  const urlParams = new URLSearchParams(locationSearch);
  const warnings = new Set<string>();

  const legacyFilter = getSearchFilterFromQuery(urlParams.get('search') ?? '');

  const target = pickTarget(urlParams, legacyFilter);
  const isRecording = target === RECORDING_TARGET;

  // The old UI writes datasource names, so try the name lookup first. Fall back to passing a known UID
  // through unchanged, for hand-edited URLs or URLs shared from a new page.
  // Name wins when a value could be either: a datasource named `X` and a different one with UID `X` can
  // coexist, and the legacy URL meant the name.
  const knownUids = new Set(dataSourceNameToUid.values());
  const resolveDs = (ref: string): string | undefined =>
    dataSourceNameToUid.get(ref) ?? (knownUids.has(ref) ? ref : undefined);

  const shared = buildSharedChanges(legacyFilter, urlParams, resolveDs, warnings);
  const alertOnly = buildAlertOnlyChanges(legacyFilter, urlParams, warnings, isRecording);

  if (legacyFilter.ruleSource === RuleSource.DataSource) {
    warnings.add('source');
  }
  if (legacyFilter.groupName) {
    warnings.add('group');
  }

  const searchString = isRecording
    ? setFilters<RecordingRuleFilter, RecordingFilterKey>('', recordingRuleSearchSchema, shared)
    : setFilters<AlertRuleFilter, AlertFilterKey>('', alertRuleSearchSchema, { ...shared, ...alertOnly });

  if (warnings.size > 0) {
    appEvents.publish({
      type: AppEvents.alertWarning.name,
      payload: [
        t(
          'alerting.gma-rule-list.redirect.dropped-filters',
          'The following filters are no longer supported and were removed: {{keys}}',
          { keys: [...warnings].join(', ') }
        ),
      ],
    });
  }

  const outParams = new URLSearchParams();
  if (searchString) {
    outParams.set('search', searchString);
  }
  if (urlParams.get('view') === 'list') {
    outParams.set('view', 'list');
  }
  const qs = outParams.toString();
  return qs ? `${target}?${qs}` : target;
}

function pickTarget(urlParams: URLSearchParams, legacyFilter: RulesFilter): string {
  if (urlParams.get('ruleType') === 'recording' || legacyFilter.ruleType === 'recording') {
    return RECORDING_TARGET;
  }
  return ALERT_TARGET;
}

function buildSharedChanges(
  legacyFilter: RulesFilter,
  urlParams: URLSearchParams,
  resolveDs: (ref: string) => string | undefined,
  warnings: Set<string>
): Partial<Record<SharedFilterKey, string[]>> {
  const dsUids: string[] = [];
  for (const ref of legacyFilter.dataSourceNames) {
    const uid = resolveDs(ref);
    if (uid) {
      dsUids.push(uid);
    } else {
      warnings.add('datasource');
    }
  }
  // Standalone dataSource param applies only when the search didn't set one (search wins).
  const standaloneDs = urlParams.get('dataSource');
  if (standaloneDs && legacyFilter.dataSourceNames.length === 0) {
    const uid = resolveDs(standaloneDs);
    if (uid) {
      dsUids.push(uid);
    } else {
      warnings.add('datasource');
    }
  }

  const labels: string[] = [...legacyFilter.labels];
  const queryString = urlParams.get('queryString');
  if (queryString) {
    for (const matcher of parsePromQLStyleMatcherLooseSafe(queryString)) {
      labels.push(`${matcher.name}${matcherOp(matcher.isEqual, matcher.isRegex)}${matcher.value}`);
    }
  }

  const rule: string[] = [...legacyFilter.freeFormWords];
  if (legacyFilter.ruleName) {
    rule.push(legacyFilter.ruleName);
  }

  const changes: Partial<Record<SharedFilterKey, string[]>> = {};
  if (rule.length) {
    changes.rule = rule;
  }
  if (labels.length) {
    changes.label = labels;
  }
  if (dsUids.length) {
    changes.datasource = dsUids;
  }
  if (legacyFilter.namespace) {
    changes.folder = [legacyFilter.namespace];
  }
  if (legacyFilter.ruleHealth) {
    changes.health = [legacyFilter.ruleHealth];
  }
  if (legacyFilter.plugins === 'hide') {
    changes.plugins = ['hide'];
  }
  return changes;
}

type AlertOnlyKey = 'state' | 'dashboard' | 'contactPoint' | 'policy';

function buildAlertOnlyChanges(
  legacyFilter: RulesFilter,
  urlParams: URLSearchParams,
  warnings: Set<string>,
  isRecording: boolean
): Partial<Record<AlertOnlyKey, string[]>> {
  const changes: Partial<Record<AlertOnlyKey, string[]>> = {};

  // state: search token wins over the standalone alertState param.
  const stateFromSearch = legacyFilter.ruleState ? mapLegacyState(legacyFilter.ruleState) : undefined;
  if (stateFromSearch) {
    if (isRecording) {
      warnings.add('state');
    } else {
      changes.state = [stateFromSearch];
    }
  } else {
    const alertState = urlParams.get('alertState');
    if (alertState) {
      if (isRecording) {
        warnings.add('alertState');
      } else {
        const mapped = mapLegacyState(alertState);
        if (mapped) {
          changes.state = [mapped];
        } else {
          warnings.add('alertState');
        }
      }
    }
  }

  if (legacyFilter.dashboardUid) {
    if (isRecording) {
      warnings.add('dashboard');
    } else {
      changes.dashboard = [legacyFilter.dashboardUid];
    }
  }
  if (legacyFilter.contactPoint) {
    if (isRecording) {
      warnings.add('contactPoint');
    } else {
      changes.contactPoint = [legacyFilter.contactPoint];
    }
  }
  if (legacyFilter.policy) {
    if (isRecording) {
      warnings.add('policy');
    } else {
      changes.policy = [legacyFilter.policy];
    }
  }

  return changes;
}

// Handles both legacy Prometheus-style `alerting` (`alertState=alerting`) and the old parser's
// `inactive` enum value, which the new schema calls `normal`.
function mapLegacyState(raw: string): string | undefined {
  const value = raw.toLowerCase();
  if (value === 'alerting') {
    return 'firing';
  }
  if (value === 'inactive') {
    return 'normal';
  }
  return Object.hasOwn(STATE_API_VALUES, value) ? value : undefined;
}

function matcherOp(isEqual: boolean, isRegex: boolean): string {
  if (isRegex) {
    return isEqual ? '=~' : '!~';
  }
  return isEqual ? '=' : '!=';
}
