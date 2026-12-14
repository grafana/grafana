import { useEffect } from 'react';
import { Navigate, useLocation } from 'react-router-dom-v5-compat';
import { useAsync } from 'react-use';

import { isDefaultRoutingTreeName } from '@grafana/alerting/unstable';
import { AppEvents, type DataSourceInstanceListItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { getDataSourceInstanceList } from '@grafana/runtime';
import { getLogger } from '@grafana/runtime/unstable';
import { LoadingPlaceholder } from '@grafana/ui';
import { appEvents } from 'app/core/app_events';

import { RuleSource, type RulesFilter, getSearchFilterFromQuery } from '../search/rulesSearchParser';
import { parseMatcher, parsePromQLStyleMatcherLooseSafe } from '../utils/matchers';
import { withTimeout } from '../utils/promise';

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
import { type RuleKind } from './shared/ruleKind';

const TARGET_PATH: Record<RuleKind, string> = {
  alert: '/alerting/rules/alert',
  recording: '/alerting/rules/recording',
};

const DATA_SOURCE_RESOLUTION_TIMEOUT_MS = 5_000;

interface DataSourceResolution {
  items: DataSourceInstanceListItem[];
  errored: boolean;
}

/**
 * Redirect /alerting/list to the GMA alert or recording rules page, migrating legacy URL params.
 *
 * Decisions:
 *   - Target page is recording when the ?search= has a `type:recording` token (search wins) or
 *     when the standalone ?ruleType=recording param is set.
 *   - Legacy standalone params (dataSource, alertState, queryString) and old search tokens
 *     are mapped onto the typed filter each target page accepts, via `setFilters` + its schema.
 *     Filters the target page has no slot for are dropped with one warning that lists the keys only.
 *   - Search tokens win over standalone params for the same filter.
 *   - Data source names resolve to UIDs through the loaded data source list; unresolved names warn.
 *     When the DS list failed to load, values that would already be acceptable to the destination
 *     parser (UID-shaped and not an expression UID) pass through; everything else is dropped.
 *   - view=list is forwarded (bookmarked list mode); view=groups is dropped.
 */
export function RedirectOldListPage() {
  const { pathname, search, hash } = useLocation();
  const { value: resolution } = useAsync(resolveDataSources, []);

  // The fallback matches the route proxy's pattern — up to this point the page shows "Redirecting…"
  // rather than a blank frame, and the redirect only commits once the data source list is settled.
  if (!resolution) {
    return <RedirectingPage />;
  }

  const nameToUid = new Map<string, string>();
  for (const item of resolution.items) {
    nameToUid.set(item.name, item.uid);
  }
  const { url, droppedKeys } = buildListRedirectUrl(search, nameToUid, {
    preserveUnknownDatasources: resolution.errored,
  });
  return (
    <>
      <DroppedFiltersToast sourceUrl={`${pathname}${search}`} droppedKeys={droppedKeys} />
      <Navigate replace to={`${url}${hash}`} />
    </>
  );
}

function RedirectingPage() {
  return <LoadingPlaceholder text={t('alerting.gma-rule-list.redirect.loading', 'Redirecting…')} />;
}

/**
 * Timeout: a request that never comes back would leave the page stuck on the loader. Error: the
 * filter is still supported, we just couldn't check names — forwarded to the URL builder so it
 * doesn't warn "no longer supported" for something that is.
 */
async function resolveDataSources(): Promise<DataSourceResolution> {
  try {
    // `all: true` — the default filter drops any datasource lacking one of
    // {metrics, annotations, tracing, logs, alerting}. The old rule list resolved names against
    // the full instance set, so matching that here keeps rules on uncommon datasource types from
    // being silently dropped as "unresolved".
    const items = await withTimeout(getDataSourceInstanceList({ all: true }), DATA_SOURCE_RESOLUTION_TIMEOUT_MS, () =>
      timedOut()
    );
    return { items, errored: false };
  } catch (error) {
    getLogger('features.alerting').logWarning('Failed to load data sources for /alerting/list redirect', {
      error: String(error),
    });
    return { items: [], errored: true };
  }
}

function timedOut(): Error {
  return new Error('Timed out resolving data sources for the /alerting/list redirect');
}

// Module-scoped so StrictMode's dev-only unmount/remount cycle — which resets any useRef guard —
// still sees the previous publish and skips the duplicate. Keyed by the redirected URL, so a later
// redirect with a different URL still fires even when it drops the same set of filters.
const toastedForUrl = new Set<string>();

// Exported only for tests, so each test starts with a clean slate.
export function __resetPublishedToastKeysForTests(): void {
  toastedForUrl.clear();
}

function DroppedFiltersToast({ sourceUrl, droppedKeys }: { sourceUrl: string; droppedKeys: string[] }) {
  useEffect(() => {
    if (droppedKeys.length === 0) {
      return;
    }
    if (toastedForUrl.has(sourceUrl)) {
      return;
    }
    toastedForUrl.add(sourceUrl);
    appEvents.publish({
      type: AppEvents.alertWarning.name,
      payload: [
        t(
          'alerting.gma-rule-list.redirect.dropped-filters',
          'The following filters are no longer supported and were removed: {{keys}}',
          { keys: droppedKeys.join(', ') }
        ),
      ],
    });
    // Empty deps: the toast belongs to this one redirect; a later re-render with a different
    // sourceUrl would mean the user went somewhere else and this component unmounted.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return null;
}

export function RedirectOldRecentlyDeletedPage() {
  return <Navigate replace to="/alerting/rules/alert/deleted" />;
}

export interface RedirectResult {
  url: string;
  /** Keys of filters that couldn't be migrated. Reported to the user via a single toast in the component. */
  droppedKeys: string[];
}

export interface RedirectOptions {
  /**
   * When the data source list failed to load, the UIDs for names can't be resolved. Pass true to
   * forward the user's value unchanged instead of dropping the datasource filter with a warning —
   * the filter is still supported, we just couldn't check.
   */
  preserveUnknownDatasources?: boolean;
}

// Exported for testing.
export function buildListRedirectUrl(
  locationSearch: string,
  dataSourceNameToUid: ReadonlyMap<string, string>,
  options: RedirectOptions = {}
): RedirectResult {
  const urlParams = new URLSearchParams(locationSearch);
  const dropped = new Set<string>();

  const legacyFilter = getSearchFilterFromQuery(urlParams.get('search') ?? '');

  const kind = pickTarget(urlParams, legacyFilter);
  const isRecording = kind === 'recording';
  const target = TARGET_PATH[kind];

  // Name match first (old URLs always wrote names); UID passthrough is a fallback for hand-edited URLs.
  // A name that collides with another datasource's UID is still treated as the name.
  // The resolved value must also pass the destination's UID check — a name that happens to
  // resolve to an expression UID (`__expr__`, `-100`, `__ml__`) would be rejected downstream.
  const knownUids = new Set(dataSourceNameToUid.values());
  const resolveDs = (ref: string): string | undefined => {
    const resolved = dataSourceNameToUid.get(ref) ?? (knownUids.has(ref) ? ref : undefined);
    return resolved && isAcceptableDatasourceUid(resolved) ? resolved : undefined;
  };

  const shared = buildSharedChanges(legacyFilter, urlParams, resolveDs, dropped, options);
  const alertOnly = buildAlertOnlyChanges(legacyFilter, urlParams, dropped, isRecording);

  if (legacyFilter.ruleSource === RuleSource.DataSource) {
    dropped.add('source');
  }
  if (legacyFilter.groupName) {
    dropped.add('group');
  }

  const searchString = isRecording
    ? setFilters<RecordingRuleFilter, RecordingFilterKey>('', recordingRuleSearchSchema, shared)
    : setFilters<AlertRuleFilter, AlertFilterKey>('', alertRuleSearchSchema, { ...shared, ...alertOnly });

  const outParams = new URLSearchParams();
  if (searchString) {
    outParams.set('search', searchString);
  }
  if (urlParams.get('view') === 'list') {
    outParams.set('view', 'list');
  }
  const qs = outParams.toString();
  return { url: qs ? `${target}?${qs}` : target, droppedKeys: [...dropped] };
}

function pickTarget(urlParams: URLSearchParams, legacyFilter: RulesFilter): RuleKind {
  // Consistent with the search-wins rule for every other filter: a `type:` token in the search beats
  // the standalone ?ruleType= param when the two disagree.
  if (legacyFilter.ruleType) {
    return legacyFilter.ruleType === 'recording' ? 'recording' : 'alert';
  }
  return urlParams.get('ruleType') === 'recording' ? 'recording' : 'alert';
}

function buildSharedChanges(
  legacyFilter: RulesFilter,
  urlParams: URLSearchParams,
  resolveDs: (ref: string) => string | undefined,
  warnings: Set<string>,
  options: RedirectOptions
): Partial<Record<SharedFilterKey, string[]>> {
  const addDsRef = (ref: string, out: string[]) => {
    const uid = resolveDs(ref);
    if (uid) {
      out.push(uid);
    } else if (options.preserveUnknownDatasources && isAcceptableDatasourceUid(ref)) {
      // DS list errored; forward the user's value only when the destination parser would accept it.
      // Names with spaces, punctuation, or expression UIDs would land on an error page instead of
      // a usable list — dropping with a warning is less bad.
      out.push(ref);
    } else {
      warnings.add('datasource');
    }
  };

  const dsUids: string[] = [];
  for (const ref of legacyFilter.dataSourceNames) {
    addDsRef(ref, dsUids);
  }
  const standaloneDs = urlParams.get('dataSource');
  if (standaloneDs && legacyFilter.dataSourceNames.length === 0) {
    addDsRef(standaloneDs, dsUids);
  }

  const rawLabels: string[] = [...legacyFilter.labels];
  // The queryString param applies only when the search has no label tokens — the old list uses
  // the same precedence (`useFilteredRules.ts`), so merging would quietly narrow results.
  const queryString = urlParams.get('queryString');
  if (queryString && legacyFilter.labels.length === 0) {
    for (const matcher of parsePromQLStyleMatcherLooseSafe(queryString)) {
      rawLabels.push(`${matcher.name}${matcherOp(matcher.isEqual, matcher.isRegex)}${matcher.value}`);
    }
  }
  // The destination parser refuses `*` in a non-regex label's key or value; forwarding it would
  // show an error page instead of filtering. Drop just the offending matchers and warn.
  const labels = rawLabels.filter((raw) => !hasWildcardInNonRegexLabel(raw));
  if (labels.length !== rawLabels.length) {
    warnings.add('label');
  }

  const rawRule: string[] = [...legacyFilter.freeFormWords];
  if (legacyFilter.ruleName) {
    rawRule.push(legacyFilter.ruleName);
  }
  // Same for title words — the destination parser refuses `*` and `%` (treated as wildcards).
  const rule = rawRule.filter((word) => !/[*%]/.test(word));
  if (rule.length !== rawRule.length) {
    warnings.add('rule');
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

  // The search owns the state filter whenever the old parser recognised a `state:` token, even
  // when the value has no equivalent on the new page (e.g. `state:unknown`). Falling through to the
  // standalone alertState param would silently substitute a different value for the user's intent.
  if (legacyFilter.ruleState) {
    const stateFromSearch = mapLegacyState(legacyFilter.ruleState);
    if (isRecording || !stateFromSearch) {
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
    // The new page marks the default policy as unavailable and sends no request, so forwarding
    // `policy:user-defined` would land the user on an empty error page. Drop with a warning.
    if (isRecording || isDefaultRoutingTreeName(legacyFilter.policy)) {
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

/**
 * Mirrors the destination parser's `isQueryDatasourceUid` in sharedFilters.ts: the `datasource:`
 * filter accepts values matching `[A-Za-z0-9_-]+` and rejects the expression datasource UIDs.
 * Keeping the sets in sync here prevents a redirect from landing the user on an error page.
 */
const EXPRESSION_DATASOURCE_UIDS: ReadonlySet<string> = new Set(['__expr__', '-100', '__ml__']);
function isAcceptableDatasourceUid(value: string): boolean {
  return /^[A-Za-z0-9_-]+$/.test(value) && !EXPRESSION_DATASOURCE_UIDS.has(value);
}

/**
 * Mirrors the destination parser's `isRejectedLabel` check: a `*` in a non-regex label matcher
 * (`=` or `!=`) is a wildcard the new rule search refuses. Regex matchers (`=~`, `!~`) and the
 * `exists`/`absent` shapes get the value through unchanged.
 *
 * Parses the matcher properly rather than substring-matching for `=~`/`!~` — a non-regex value
 * can legitimately contain those characters (e.g. `path="/api=~*"` is a `=` matcher whose value
 * happens to contain `=~`), and the destination still rejects the wildcard there.
 */
function hasWildcardInNonRegexLabel(raw: string): boolean {
  let matcher;
  try {
    matcher = parseMatcher(raw);
  } catch {
    // No operator — the destination reads this as `exists` (`team`) or `absent` (`!team`), and
    // still rejects `*` in the key. Fall back to a raw-string check for the wildcard.
    return raw.includes('*');
  }
  if (matcher.isRegex) {
    return false;
  }
  return matcher.name.includes('*') || matcher.value.includes('*');
}
