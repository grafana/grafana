import { isEqual } from 'lodash';

import { PromAlertingRuleState, PromRuleType, isPromAlertingRuleState } from 'app/types/unified-alerting-dto';

import { RuleSource, type RulesFilter } from '../../search/rulesSearchParser';
import { matcherToOperator } from '../../utils/alertmanager';
import { parsePromQLStyleMatcherLooseSafe } from '../../utils/matchers';
import { isPromRuleType } from '../../utils/rules';
import { alertRuleSearchSchema } from '../alert-rules/alertRuleFilters';
import { recordingRuleSearchSchema } from '../recording-rules/recordingRuleFilters';
import { type RuleSearchSchema } from '../rule-search/filterDefinitions';
import { parse } from '../rule-search/parser';
import { setFilters } from '../rule-search/setFilterValues';
import { type SharedRuleFilter } from '../rule-search/sharedRuleFilter';

import { type RuleKind } from './ruleKind';

/** Reads the old list's standalone URL params into its search filter. The search wins for the same filter. */
export function applyLegacyParams(filter: RulesFilter, params: URLSearchParams): RulesFilter {
  const dataSource = params.get('dataSource');
  const alertState = params.get('alertState') ?? '';
  const ruleType = params.get('ruleType') ?? '';
  const labels = parsePromQLStyleMatcherLooseSafe(params.get('queryString') ?? '').map(
    (matcher) => `${matcher.name}${matcherToOperator(matcher)}${matcher.value}`
  );

  return {
    ...filter,
    dataSourceNames: filter.dataSourceNames.length === 0 && dataSource ? [dataSource] : filter.dataSourceNames,
    ruleState: filter.ruleState ?? (isPromAlertingRuleState(alertState) ? alertState : undefined),
    ruleType: filter.ruleType ?? (isPromRuleType(ruleType) ? ruleType : undefined),
    labels: filter.labels.length === 0 ? labels : filter.labels,
  };
}

interface PageSearch {
  kind: RuleKind;
  query: string;
  /** Keys of the old filters the page can't apply. Keys only: values can hold names and UIDs. */
  droppedKeys: string[];
}

/**
 * Converts an old rule list filter into the search of the page it belongs to. Each value is checked with the page's
 * own parser, and a refused one is left out, keeping the other values of that filter, because a refused search sends
 * no request.
 */
export function toPageSearch(filter: RulesFilter, dataSourceUids: ReadonlyMap<string, string>): PageSearch {
  if (filter.ruleType === PromRuleType.Recording) {
    return { kind: 'recording', ...toPageQuery(recordingRuleSearchSchema, filter, dataSourceUids) };
  }
  return { kind: 'alert', ...toPageQuery(alertRuleSearchSchema, filter, dataSourceUids) };
}

type FilterValues = Partial<Record<string, Array<string | undefined>>>;

function toPageQuery<Filter extends SharedRuleFilter, Key extends string>(
  schema: RuleSearchSchema<Filter, Key>,
  legacyFilter: RulesFilter,
  dataSourceUids: ReadonlyMap<string, string>
): Omit<PageSearch, 'kind'> {
  const filter = withoutTitleWildcards(legacyFilter);
  const ruleToken = toRuleToken(schema, filter.ruleName);
  const values = toFilterValues(ruleToken ? { ...filter, ruleName: undefined } : filter, dataSourceUids);

  const dropped = new Set<string>();
  // A name that matches no data source, such as a deleted one, is dropped.
  if (filter.dataSourceNames.some((name) => !dataSourceUids.has(name))) {
    dropped.add('datasource');
  }
  // Stripping `*` or `%` from title text silently changes the search — report it as a dropped
  // rule filter so the user knows the bookmark won't match quite what it used to.
  if (hasTitleWildcards(legacyFilter)) {
    dropped.add('rule');
  }

  const accepted: Partial<Record<Key, Array<string | undefined>>> = {};
  const pageKeys = new Set<string>();
  for (const { key } of schema.filters) {
    pageKeys.add(key);
    const given = values[key]?.filter((value) => value !== undefined) ?? [];
    accepted[key] = given.filter((value) => isAccepted(schema, key, value));
    if (accepted[key].length < given.length) {
      dropped.add(key);
    }
  }
  for (const [key, given] of Object.entries(values)) {
    if (!pageKeys.has(key) && given?.some((value) => value !== undefined)) {
      dropped.add(key);
    }
  }

  const query = [ruleToken, setFilters('', schema, accepted)].filter(Boolean).join(' ');
  return { query, droppedKeys: [...dropped] };
}

/** Every old filter, by the new key; keys the target page doesn't have are reported as dropped. */
function toFilterValues(filter: RulesFilter, dataSourceUids: ReadonlyMap<string, string>): FilterValues {
  return {
    rule: [...filter.freeFormWords, filter.ruleName],
    folder: [filter.namespace],
    datasource: filter.dataSourceNames.map((name) => dataSourceUids.get(name)),
    label: filter.labels,
    health: [filter.ruleHealth],
    plugins: [filter.plugins],
    // The new page calls `inactive` normal.
    state: [filter.ruleState === PromAlertingRuleState.Inactive ? 'normal' : filter.ruleState],
    dashboard: [filter.dashboardUid],
    contactPoint: [filter.contactPoint ?? undefined],
    policy: [filter.policy ?? undefined],
    group: [filter.groupName],
    // `source:grafana` is what the GMA pages show anyway, so only `source:datasource` is reported.
    source: [filter.ruleSource === RuleSource.DataSource ? filter.ruleSource : undefined],
  };
}

/** The page refuses `*` and `%` in title text, reading them as wildcards, so they go and the rest of the word stays. */
function withoutTitleWildcards(filter: RulesFilter): RulesFilter {
  const strip = (text: string) => text.replace(/[*%]/g, '');
  return {
    ...filter,
    freeFormWords: filter.freeFormWords.map(strip),
    ruleName: filter.ruleName && strip(filter.ruleName),
  };
}

function hasTitleWildcards(filter: RulesFilter): boolean {
  const WILDCARDS = /[*%]/;
  return (
    Boolean(filter.ruleName && WILDCARDS.test(filter.ruleName)) || filter.freeFormWords.some((w) => WILDCARDS.test(w))
  );
}

/**
 * Keeps `rule:` as the user wrote it, since the page writes the rule name as plain words. A name that wouldn't read
 * back as itself stays in the title words.
 */
function toRuleToken<Filter extends SharedRuleFilter, Key extends string>(
  schema: RuleSearchSchema<Filter, Key>,
  ruleName: string | undefined
): string | undefined {
  if (!ruleName) {
    return undefined;
  }
  const token = /\s/.test(ruleName) ? `rule:"${ruleName}"` : `rule:${ruleName}`;
  const { filter, issues } = parse(token, schema);
  return issues.length === 0 && isEqual(filter.text, [ruleName]) ? token : undefined;
}

function isAccepted<Filter extends SharedRuleFilter, Key extends string>(
  schema: RuleSearchSchema<Filter, Key>,
  key: Key,
  value: string
): boolean {
  const single: Partial<Record<Key, string[]>> = {};
  single[key] = [value];
  return parse(setFilters('', schema, single), schema).issues.length === 0;
}
