import { omit, partition } from 'lodash';

import { getDataSourceInstanceList } from '@grafana/runtime';
import { UserStorage } from '@grafana/runtime/internal';

import { PromAlertingRuleState, PromRuleType } from '../../../../../types/unified-alerting-dto';
import { logInfo } from '../../Analytics';
import { type SavedSearch } from '../../components/saved-searches/savedSearchesSchema';
import { readSavedSearches } from '../../components/saved-searches/savedSearchesStorage';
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
const COPIED_MARKER_KEY = 'gmaRuleListSavedSearchesCopied';

/**
 * Throws when storage fails, leaving the copy unmarked so the next visit tries again; copies already made are skipped
 * by id, so a retry adds no duplicates. Once marked, searches the user deletes or edits stay that way.
 */
export async function copyLegacySavedSearches(): Promise<void> {
  const storage = new UserStorage('alerting');
  if (await isCopyDone(storage)) {
    return;
  }

  const legacySearches = await readSavedSearches(LEGACY_CONFIG);
  const { alert, recording } = await convertLegacySearches(legacySearches);

  await addRuleListSavedSearches('alert', alert);
  await addRuleListSavedSearches('recording', recording);
  await markCopyDone(storage);
  logInfo('Copied the old rule list saved searches', {
    legacy: String(legacySearches.length),
    alert: String(alert.length),
    recording: String(recording.length),
  });
}

async function isCopyDone(storage: UserStorage): Promise<boolean> {
  return (await storage.getItem(COPIED_MARKER_KEY)) === 'true';
}

export async function convertLegacySearches(searches: SavedSearch[]): Promise<Record<RuleKind, SavedSearch[]>> {
  const dataSourceUids = await getQueryDataSourceUidsByName();
  const grafanaRuleSearches = searches
    .map((search) => ({ search, filter: getSearchFilterFromQuery(search.query) }))
    .filter(({ filter }) => filter.ruleSource !== RuleSource.DataSource);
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
      .map(({ search, filter }) => ({ ...search, query: toPageQuery(schema, toFilterValues(filter)) }))
      // With no filter left, a copy would list every rule under a name that says otherwise.
      .filter(({ query }) => query !== '')
  );
}

/**
 * The old list accepts values the page refuses, such as `policy:default` or `*` in title text, and a refused search
 * sends no request, so a copied default would open on an error. The page's own parser finds them, and the query is
 * written again without them. A refused title word removes all the title text.
 */
function toPageQuery<Filter extends SharedRuleFilter, Key extends string>(
  schema: RuleSearchSchema<Filter, Key>,
  values: FilterValues<Key>
): string {
  const query = setFilters('', schema, values);
  const refusedKeys = parse(query, schema).issues.map(({ key }) => key ?? 'rule');
  return refusedKeys.length === 0 ? query : setFilters('', schema, omit(values, refusedKeys));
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

// `setItem` would answer a failed write from browser storage, which `isCopyDone` doesn't read while the server has a copy.
function markCopyDone(storage: UserStorage): Promise<void> {
  return storage.updateItem(COPIED_MARKER_KEY, () => 'true');
}
