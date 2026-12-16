import { getDataSourceInstanceList } from '@grafana/runtime';

import { logInfo } from '../../Analytics';
import { type SavedSearch } from '../../components/saved-searches/savedSearchesSchema';
import {
  getAlertingStorage,
  readFreshItem,
  readSavedSearches,
} from '../../components/saved-searches/savedSearchesStorage';
import { RuleSource, getSearchFilterFromQuery } from '../../search/rulesSearchParser';
import { alertRuleSearchSchema } from '../alert-rules/alertRuleFilters';
import { recordingRuleSearchSchema } from '../recording-rules/recordingRuleFilters';
import { parse } from '../rule-search/parser';
import { convertLegacyFilter } from '../shared/legacyRuleFilter';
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
    .map((search) => ({ search, filter: getSearchFilterFromQuery(search.query) }))
    .filter(({ filter }) => filter.ruleSource !== RuleSource.DataSource);

  const needsDataSources = grafanaRuleSearches.some(({ filter }) => filter.dataSourceNames.length > 0);
  // The lookup can wait on a request, which would delay or fail the copy for searches that don't need it.
  const dataSourceUids = needsDataSources ? await getQueryDataSourceUidsByName() : new Map<string, string>();

  const converted: Record<RuleKind, SavedSearch[]> = { alert: [], recording: [] };
  for (const { search, filter } of grafanaRuleSearches) {
    const { kind, query } = convertLegacyFilter(filter, dataSourceUids);
    // With no filter left, a copy would list every rule under a name that says otherwise.
    if (query !== '') {
      converted[kind].push({ ...search, query, isDefault: search.isDefault && !hasLabelRegex(kind, query) });
    }
  }
  return converted;
}

/** Only the data sources a Grafana-managed rule can query, as in the rule editor. */
async function getQueryDataSourceUidsByName(): Promise<Map<string, string>> {
  const dataSources = await getDataSourceInstanceList({ alerting: true });
  return new Map(dataSources.map(({ name, uid }) => [name, uid]));
}

/**
 * The rule search accepts a narrower regex syntax than the old list, without `\d` or `(?:)` for example, and only the
 * server can tell. A default with a refused regex would open the page on an error on every visit.
 */
function hasLabelRegex(kind: RuleKind, query: string): boolean {
  const { filter } =
    kind === 'recording' ? parse(query, recordingRuleSearchSchema) : parse(query, alertRuleSearchSchema);
  return filter.labels.some(({ operator }) => operator === 'regex' || operator === 'notRegex');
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
