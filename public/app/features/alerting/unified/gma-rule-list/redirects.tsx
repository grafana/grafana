import { Navigate, useLocation } from 'react-router-dom-v5-compat';

import { AppEvents } from '@grafana/data';
import { appEvents } from 'app/core/app_events';
import { type Matcher } from 'app/plugins/datasource/alertmanager/types';

import { getDataSourceByName } from '../utils/datasource';
import { parsePromQLStyleMatcherLooseSafe } from '../utils/matchers';

import { STATE_API_VALUES } from './alert-rules/alertRuleFilters';
import { tokenize } from './rule-search/tokenizer';

/**
 * Redirect /alerting/list to the GMA alert or recording rules page, migrating legacy URL params.
 *
 * Decisions:
 *   - Target page is recording when ?ruleType=recording OR search contains a `type:recording` token.
 *   - Legacy standalone params (dataSource, alertState, queryString) are translated into the
 *     new tokenized search grammar.
 *   - Forwarded `search` is re-tokenized so unsupported old-format keys
 *     (namespace, group, type, source) are stripped — the new parser would otherwise treat
 *     them as free text and change the result set silently.
 *   - Dropped filters raise a one-shot warning naming them, per the ticket.
 *   - `view` is dropped silently (the new page has its own list/folders toggle).
 */
export function RedirectOldListPage() {
  const { search, hash } = useLocation();
  return <Navigate replace to={`${buildListRedirectUrl(search)}${hash}`} />;
}

/**
 * Redirect /alerting/recently-deleted to the GMA alert rules recently-deleted page.
 */
export function RedirectOldRecentlyDeletedPage() {
  return <Navigate replace to="/alerting/rules/alert/deleted" />;
}

// Exported for testing.
export function buildListRedirectUrl(locationSearch: string): string {
  const params = new URLSearchParams(locationSearch);
  const warnings: string[] = [];

  const { tokens: migratedSearchTokens, routeByType } = migrateSearchParam(params.get('search') ?? '', warnings);
  const target = pickTarget(params, routeByType);
  const legacyTokens = migrateLegacyParams(params, warnings);

  if (warnings.length > 0) {
    appEvents.publish({
      type: AppEvents.alertWarning.name,
      payload: [`The following filters are no longer supported and were removed: ${warnings.join(', ')}`],
    });
  }

  const newSearch = [...migratedSearchTokens, ...legacyTokens].join(' ');
  if (!newSearch) {
    return target;
  }

  const newParams = new URLSearchParams({ search: newSearch });
  return `${target}?${newParams.toString()}`;
}

// Keys recognised by the old parser but not by the new one. Dropped with a warning.
const UNSUPPORTED_SEARCH_KEYS: ReadonlySet<string> = new Set(['namespace', 'group', 'source']);

/**
 * Re-tokenizes a legacy search string, keeping only tokens the new parser understands and
 * extracting the `type:recording` hint for routing. Unsupported keys are dropped with a warning.
 */
function migrateSearchParam(
  search: string,
  warnings: string[]
): { tokens: string[]; routeByType: 'alert' | 'recording' | undefined } {
  const tokens: string[] = [];
  let routeByType: 'alert' | 'recording' | undefined;

  for (const token of tokenize(search)) {
    // The `type:` token is consumed for routing but not forwarded — the new pages are route-scoped.
    if (token.key === 'type') {
      if (token.value === 'recording' || token.value === 'alerting') {
        routeByType = token.value === 'recording' ? 'recording' : 'alert';
      }
      continue;
    }
    if (token.key !== null && UNSUPPORTED_SEARCH_KEYS.has(token.key)) {
      warnings.push(token.key);
      continue;
    }
    tokens.push(reemitToken(token.key, token.value));
  }

  return { tokens, routeByType };
}

function pickTarget(params: URLSearchParams, routeByType: 'alert' | 'recording' | undefined): string {
  const explicit = params.get('ruleType');
  if (explicit === 'recording' || routeByType === 'recording') {
    return '/alerting/rules/recording';
  }
  return '/alerting/rules/alert';
}

function migrateLegacyParams(params: URLSearchParams, warnings: string[]): string[] {
  const tokens: string[] = [];

  const dataSourceName = params.get('dataSource');
  if (dataSourceName) {
    const uid = getDataSourceByName(dataSourceName)?.uid;
    if (uid) {
      tokens.push(`datasource:${uid}`);
    } else {
      warnings.push(`dataSource (unknown datasource "${dataSourceName}")`);
    }
  }

  const alertState = params.get('alertState');
  if (alertState) {
    const mapped = mapLegacyState(alertState);
    if (mapped) {
      tokens.push(`state:${mapped}`);
    } else {
      warnings.push(`alertState (unsupported value "${alertState}")`);
    }
  }

  const queryString = params.get('queryString');
  if (queryString) {
    for (const matcher of parsePromQLStyleMatcherLooseSafe(queryString)) {
      tokens.push(`label:${matcher.name}${matcherOperator(matcher)}${quoteIfNeeded(matcher.value)}`);
    }
  }

  return tokens;
}

/**
 * Maps a legacy `alertState` URL value to a value the new parser accepts.
 * Prometheus's `alerting` state corresponds to the new `firing`; `inactive` to `normal`.
 * Unknown values return undefined (caller drops them with a warning).
 */
function mapLegacyState(raw: string): string | undefined {
  const normalised = raw.toLowerCase();
  if (normalised === 'alerting') {
    return 'firing';
  }
  if (normalised === 'inactive') {
    return 'normal';
  }
  if (Object.hasOwn(STATE_API_VALUES, normalised)) {
    return normalised;
  }
  return undefined;
}

function matcherOperator({ isEqual, isRegex }: Matcher): string {
  if (isRegex) {
    return isEqual ? '=~' : '!~';
  }
  return isEqual ? '=' : '!=';
}

// Values with whitespace or quotes must be wrapped so the new tokenizer reads them as one token.
function quoteIfNeeded(value: string): string {
  return /[\s"]/.test(value) ? `"${value.replace(/"/g, '')}"` : value;
}

// Preserves quoting around values that contained whitespace in the original search.
function reemitToken(key: string | null, value: string): string {
  const quoted = quoteIfNeeded(value);
  return key === null ? quoted : `${key}:${quoted}`;
}
