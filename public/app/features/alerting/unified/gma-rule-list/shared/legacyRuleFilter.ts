import { isEqual, uniq } from 'lodash';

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

/** Adds the old list's standalone URL params to the filter; the search wins. */
export function applyLegacyParams(filter: RulesFilter, params: URLSearchParams): RulesFilter {
  const dataSource = params.get('dataSource');
  // Older links wrote the Prometheus name for firing.
  const alertState = params.get('alertState') === 'alerting' ? 'firing' : (params.get('alertState') ?? '');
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

interface ConvertedSearch {
  kind: RuleKind;
  query: string;
  /** Keys only: values can hold names and UIDs. */
  droppedKeys: string[];
}

/** Values the page's parser refuses are left out, because a refused search sends no request. */
export function convertLegacyFilter(filter: RulesFilter, dataSourceUids: ReadonlyMap<string, string>): ConvertedSearch {
  if (filter.ruleType === PromRuleType.Recording) {
    return { kind: 'recording', ...buildSearch(recordingRuleSearchSchema, filter, dataSourceUids) };
  }
  return { kind: 'alert', ...buildSearch(alertRuleSearchSchema, filter, dataSourceUids) };
}

function buildSearch<Filter extends SharedRuleFilter>(
  schema: RuleSearchSchema<Filter>,
  legacyFilter: RulesFilter,
  dataSourceUids: ReadonlyMap<string, string>
): Omit<ConvertedSearch, 'kind'> {
  const strippedFilter = withoutTitleWildcards(legacyFilter);
  const ruleToken = toRuleToken(schema, strippedFilter.ruleName);
  const valuesByNewKey = toValuesByNewKey(
    ruleToken ? { ...strippedFilter, ruleName: undefined } : strippedFilter,
    dataSourceUids
  );

  const pageKeys = new Set<string>(schema.filters.map(({ key }) => key));
  const usedFilters = Object.entries(valuesByNewKey).filter(([, values]) => values.length > 0);

  // `undefined` is a data source name that matched none, such as a deleted one.
  const keptValues: Record<string, string[]> = Object.fromEntries(
    usedFilters
      .filter(([key]) => pageKeys.has(key))
      .map(([key, values]) => [
        key,
        values.filter((value): value is string => value !== undefined && isAccepted(schema, key, value)),
      ])
  );
  const droppedKeys = usedFilters
    .filter(([key, values]) => (keptValues[key]?.length ?? 0) < values.length)
    .map(([key]) => key);
  // Stripping wildcards changes what the title matches.
  const hadWildcards = [...legacyFilter.freeFormWords, legacyFilter.ruleName ?? ''].some((word) => /[*%]/.test(word));
  const wildcardKeys = hadWildcards ? ['rule'] : [];

  const query = [ruleToken, setFilters('', schema, keptValues)].filter(Boolean).join(' ');
  return { query, droppedKeys: uniq([...wildcardKeys, ...droppedKeys]) };
}

function toValuesByNewKey(
  filter: RulesFilter,
  dataSourceUids: ReadonlyMap<string, string>
): Record<string, Array<string | undefined>> {
  return {
    rule: [...filter.freeFormWords, filter.ruleName].filter(Boolean),
    folder: whenSet(filter.namespace),
    datasource: filter.dataSourceNames.map((name) => dataSourceUids.get(name)),
    label: filter.labels,
    health: whenSet(filter.ruleHealth),
    plugins: whenSet(filter.plugins),
    // The new page calls `inactive` normal.
    state: whenSet(filter.ruleState === PromAlertingRuleState.Inactive ? 'normal' : filter.ruleState),
    dashboard: whenSet(filter.dashboardUid),
    contactPoint: whenSet(filter.contactPoint),
    policy: whenSet(filter.policy),
    group: whenSet(filter.groupName),
    // The GMA pages only show `source:grafana`.
    source: whenSet(filter.ruleSource === RuleSource.DataSource ? filter.ruleSource : undefined),
  };
}

function whenSet(value: string | null | undefined): string[] {
  return value ? [value] : [];
}

/** The page refuses `*` and `%` in title text as wildcards. */
function withoutTitleWildcards(filter: RulesFilter): RulesFilter {
  const strip = (text: string) => text.replace(/[*%]/g, '');
  return {
    ...filter,
    freeFormWords: filter.freeFormWords.map(strip),
    ruleName: filter.ruleName && strip(filter.ruleName),
  };
}

/** Keeps `rule:` when it parses back to the same name; otherwise the name joins the title words. */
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

function isAccepted<Filter extends SharedRuleFilter>(
  schema: RuleSearchSchema<Filter>,
  key: string,
  value: string
): boolean {
  return parse(setFilters('', schema, { [key]: [value] }), schema).issues.length === 0;
}
