import { isEqual, partition } from 'lodash';

import { getDataSourceInstanceList } from '@grafana/runtime';

import { PromAlertingRuleState, PromRuleType } from '../../../../../types/unified-alerting-dto';
import { logInfo } from '../../Analytics';
import { type SavedSearch } from '../../components/saved-searches/savedSearchesSchema';
import {
  getAlertingStorage,
  readFreshItem,
  readSavedSearches,
} from '../../components/saved-searches/savedSearchesStorage';
import { RuleSource, type RulesFilter, getSearchFilterFromQuery } from '../../search/rulesSearchParser';
import { type AlertFilterKey, alertRuleSearchSchema } from '../alert-rules/alertRuleFilters';
import { recordingRuleSearchSchema } from '../recording-rules/recordingRuleFilters';
import { type RuleSearchSchema } from '../rule-search/filterDefinitions';
import { parse } from '../rule-search/parser';
import { setFilters } from '../rule-search/setFilterValues';
import { type SharedFilterKey } from '../rule-search/sharedFilters';
import { type SharedRuleFilter } from '../rule-search/sharedRuleFilter';
import { type RuleKind } from '../shared/ruleKind';

import { addRuleListSavedSearches } from './useRuleListSavedSearches';

const LEGACY_CONFIG = { storageKey: 'savedSearches' };

/**
 * Throws when storage fails, leaving the copy unmarked so the next visit tries again; copies already made are skipped
 * by id, so a retry adds no duplicates. Once marked, searches the user deletes or edits stay that way.
 */
export async function copyLegacySavedSearches(): Promise<void> {
  if (await copyMarker.isDone()) {
    return;
  }

  const legacySearches = await readSavedSearches(LEGACY_CONFIG);
  const { alert, recording } = await convertLegacySearches(legacySearches);

  await addRuleListSavedSearches('alert', alert);
  await addRuleListSavedSearches('recording', recording);
  await copyMarker.markDone();
  logInfo('Copied the old rule list saved searches', {
    legacy: String(legacySearches.length),
    alert: String(alert.length),
    recording: String(recording.length),
  });
}

export async function convertLegacySearches(searches: SavedSearch[]): Promise<Record<RuleKind, SavedSearch[]>> {
  const grafanaRuleSearches = searches
    .map((search) => ({ search, filter: withoutTitleWildcards(getSearchFilterFromQuery(search.query)) }))
    .filter(({ filter }) => filter.ruleSource !== RuleSource.DataSource);

  const needsDataSources = grafanaRuleSearches.some(({ filter }) => filter.dataSourceNames.length > 0);
  // The lookup can wait on a request, which would delay or fail the copy for searches that don't need it.
  const dataSourceUids = needsDataSources ? await getQueryDataSourceUidsByName() : new Map<string, string>();

  const [recording, alert] = partition(grafanaRuleSearches, ({ filter }) => filter.ruleType === PromRuleType.Recording);

  return {
    alert: withConvertedQuery(alert, alertRuleSearchSchema, (filter) => alertRulesFilterValues(filter, dataSourceUids)),
    recording: withConvertedQuery(recording, recordingRuleSearchSchema, (filter) =>
      sharedFilterValues(filter, dataSourceUids)
    ),
  };
}

/** Only the data sources a Grafana-managed rule can query, as in the rule editor. */
async function getQueryDataSourceUidsByName(): Promise<Map<string, string>> {
  const dataSources = await getDataSourceInstanceList({ alerting: true });
  return new Map(dataSources.map(({ name, uid }) => [name, uid]));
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

interface ParsedLegacySearch {
  search: SavedSearch;
  filter: RulesFilter;
}

type FilterValues<Key extends string> = Partial<Record<Key, Array<string | undefined>>>;

function withConvertedQuery<Filter extends SharedRuleFilter, Key extends string>(
  searches: ParsedLegacySearch[],
  schema: RuleSearchSchema<Filter, Key>,
  toFilterValues: (filter: RulesFilter) => FilterValues<NoInfer<Key>>
): SavedSearch[] {
  return (
    searches
      .map(({ search, filter }) => {
        const ruleToken = toRuleToken(schema, filter.ruleName);
        const values = toFilterValues(ruleToken ? { ...filter, ruleName: undefined } : filter);
        const query = [ruleToken, toPageQuery(schema, values)].filter(Boolean).join(' ');
        return { ...search, query, isDefault: search.isDefault && !hasLabelRegex(schema, query) };
      })
      // With no filter left, a copy would list every rule under a name that says otherwise.
      .filter(({ query }) => query !== '')
  );
}

/**
 * The rule search accepts a narrower regex syntax than the old list, without `\d` or `(?:)` for example, and only the
 * server can tell. A default with a refused regex would open the page on an error on every visit.
 */
function hasLabelRegex<Filter extends SharedRuleFilter, Key extends string>(
  schema: RuleSearchSchema<Filter, Key>,
  query: string
): boolean {
  return parse(query, schema).filter.labels.some(({ operator }) => operator === 'regex' || operator === 'notRegex');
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

/**
 * The old list accepts values the page refuses, such as `policy:default` or `*` in `dashboard:`, and a refused search
 * sends no request, so a copied default would open on an error. Each value is checked with the page's own parser and
 * a refused one is left out, keeping the other values of that filter.
 */
function toPageQuery<Filter extends SharedRuleFilter, Key extends string>(
  schema: RuleSearchSchema<Filter, Key>,
  values: FilterValues<Key>
): string {
  const accepted: FilterValues<Key> = {};
  for (const { key } of schema.filters) {
    accepted[key] = values[key]?.filter((value) => value === undefined || isAccepted(schema, key, value));
  }
  return setFilters('', schema, accepted);
}

function isAccepted<Filter extends SharedRuleFilter, Key extends string>(
  schema: RuleSearchSchema<Filter, Key>,
  key: Key,
  value: string
): boolean {
  const single: FilterValues<Key> = {};
  single[key] = [value];
  return parse(setFilters('', schema, single), schema).issues.length === 0;
}

function alertRulesFilterValues(
  filter: RulesFilter,
  dataSourceUids: Map<string, string>
): FilterValues<AlertFilterKey> {
  return {
    ...sharedFilterValues(filter, dataSourceUids),
    // The new page calls `inactive` normal.
    state: [filter.ruleState === PromAlertingRuleState.Inactive ? 'normal' : filter.ruleState],
    dashboard: [filter.dashboardUid],
    contactPoint: [filter.contactPoint ?? undefined],
    policy: [filter.policy ?? undefined],
  };
}

function sharedFilterValues(filter: RulesFilter, dataSourceUids: Map<string, string>): FilterValues<SharedFilterKey> {
  return {
    rule: [...filter.freeFormWords, filter.ruleName],
    folder: [filter.namespace],
    // A name that matches no data source, such as a deleted one, is dropped.
    datasource: filter.dataSourceNames.map((name) => dataSourceUids.get(name)),
    label: filter.labels,
    health: [filter.ruleHealth],
    plugins: [filter.plugins],
  };
}

const copyMarker = {
  key: 'gmaRuleListSavedSearchesCopied',

  async isDone(): Promise<boolean> {
    const storage = getAlertingStorage();
    const doneInCache = (await storage.getItem(this.key)) === 'true';
    if (doneInCache) {
      return true;
    }
    // A cache loaded before another tab finished the copy still says not done; only the server can confirm that.
    const doneOnServer = (await readFreshItem(storage, this.key)) === 'true';
    return doneOnServer;
  },

  // `setItem` would answer a failed write from browser storage, which `isDone` doesn't read while the server has a copy.
  markDone(): Promise<void> {
    return getAlertingStorage().updateItem(this.key, () => 'true');
  },
};
