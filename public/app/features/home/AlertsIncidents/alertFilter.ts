import { escapeRegex } from '@grafana/data';
import { matcherToMatcherField } from 'app/features/alerting/unified/utils/alertmanager';
import { encodeMatcher } from 'app/features/alerting/unified/utils/matchers';
import { type AlertmanagerAlert, type Matcher } from 'app/plugins/datasource/alertmanager/types';

import { teamLabelRegex, tolerantTeamsPattern } from '../teamScope/teamLabel';

import { type FilterScope } from './filterSelection';

// Alertmanager takes matchers only in the query string. A matcher of up to this many encoded
// characters keeps the request line well under proxy limits like nginx's 8 KiB default.
const MAX_SERVER_FILTER_LENGTH = 4096;

function fitsRequestLine(matcher: Matcher): boolean {
  return encodeURIComponent(encodeMatcher(matcherToMatcherField(matcher))).length <= MAX_SERVER_FILTER_LENGTH;
}

/**
 * Each entry of `requests` is the matchers of one request, and the alerts shown are the ones any
 * of them returns: Alertmanager ANDs the matchers of a request, so matchers that widen each other
 * each go in a request of their own. No entry at all asks for no alert. `clientTeamPattern`, when
 * set, is matched against each fetched alert's team label.
 */
export interface AlertFilter {
  requests: Matcher[][];
  clientTeamPattern?: string;
}

// One request without a matcher: every firing alert.
const EVERY_ALERT: AlertFilter = { requests: [[]] };

/**
 * One regex matcher for the owned namespaces, split wherever it would outgrow the request line:
 * fetching every alert to filter in the browser is megabytes on a large stack.
 */
export function buildNamespaceMatchers(namespaces: string[]): Matcher[] {
  const toMatcher = (names: string[]): Matcher => ({
    name: 'namespace',
    value: names.map(escapeRegex).join('|'),
    isRegex: true,
    isEqual: true,
  });
  const matchers: Matcher[] = [];
  let chunk: string[] = [];
  for (const namespace of namespaces) {
    if (chunk.length > 0 && !fitsRequestLine(toMatcher([...chunk, namespace]))) {
      matchers.push(toMatcher(chunk));
      chunk = [];
    }
    chunk.push(namespace);
  }
  return chunk.length > 0 ? [...matchers, toMatcher(chunk)] : matchers;
}

/**
 * The owners' own alerts: those labelled with one of their teams, and those in a namespace they
 * own. No request at all when there is neither to tell their alerts by.
 */
export function ownAlertsFilter(teamNames: string[], namespaceMatchers: Matcher[]): AlertFilter {
  // The `team` alert label is free-form, typically some slugged or re-cased variant of the team's
  // name, so it is matched tolerantly.
  const pattern = tolerantTeamsPattern(teamNames);
  if (pattern === null) {
    return { requests: namespaceMatchers.map((matcher) => [matcher]) };
  }
  // (?i) (a Go RE2 inline flag): the label's casing is as unpredictable as its separators.
  const teamMatcher = { name: 'team', value: `(?i)${pattern}`, isRegex: true, isEqual: true };
  // Past the limit the team filter runs in the browser, on a request for every alert; that
  // request already holds the alerts in owned namespaces.
  return fitsRequestLine(teamMatcher)
    ? { requests: [teamMatcher, ...namespaceMatchers].map((matcher) => [matcher]) }
    : { ...EVERY_ALERT, clientTeamPattern: pattern };
}

/**
 * How to filter for the current dropdown selection: an explicit "All" pick means no filter at all,
 * a picked label wins next, and with no selection the list holds the owners' `own` alerts when
 * anything tells those apart. An `exclusive` list reaches no further than `own`: its default is
 * those even when they are none, and a picked label narrows them.
 */
export function resolveAlertFilter(scope: FilterScope, own: AlertFilter, exclusive: boolean): AlertFilter {
  switch (scope.kind) {
    case 'all':
      return EVERY_ALERT;
    case 'label': {
      // Picks are labels set on real rules, so they're matched exactly.
      const picked = { name: scope.label.key, value: scope.label.value, isRegex: false, isEqual: true };
      // Alertmanager ANDs the matchers of a request, so the pick joins each request for the owners' own.
      return exclusive
        ? { ...own, requests: own.requests.map((matchers) => [...matchers, picked]) }
        : { requests: [[picked]] };
    }
    case 'default':
      return exclusive || own.requests.length > 0 ? own : EVERY_ALERT;
  }
}

/**
 * The fetched alerts the owners' own filter keeps when it runs in the browser: `clientTeamPattern`
 * is set on a request for every alert, which also returns the alerts in owned namespaces.
 */
export function keepOwnAlerts(
  alerts: AlertmanagerAlert[],
  clientTeamPattern: string,
  ownedNamespaces: string[]
): AlertmanagerAlert[] {
  const teamRegex = teamLabelRegex(clientTeamPattern);
  const owned = new Set(ownedNamespaces);
  return alerts.filter((alert) => teamRegex.test(alert.labels.team ?? '') || owned.has(alert.labels.namespace ?? ''));
}
