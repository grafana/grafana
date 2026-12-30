import { type ComponentType } from 'react';
import { useAsync } from 'react-use';

import { locationService } from '@grafana/runtime';
import { PageLoader } from '@grafana/ui';

import { logError } from '../../Analytics';
import { stringifyErrorLike } from '../../utils/misc';
import { type RuleKind } from '../shared/ruleKind';

import { copyLegacySavedSearches } from './legacySavedSearches';
import { loadDefaultSavedSearch, trackDefaultSavedSearchApplied } from './useRuleListSavedSearches';

/**
 * Mounts `Page` once the old rule list's saved searches are copied and the kind's default saved search is in the URL,
 * so the page's first request already carries it, a default copied from the old list included.
 * Only a URL without a `search` parameter gets the default: an empty `search=` is a deliberate unfiltered list.
 */
export function withSavedSearchesSetup<P extends {}>(kind: RuleKind, Page: ComponentType<P>): ComponentType<P> {
  function SavedSearchesSetup(props: P) {
    const { loading } = useAsync(() => setUpSavedSearches(kind), []);
    return loading ? <PageLoader /> : <Page {...props} />;
  }
  return SavedSearchesSetup;
}

/** Never rejects: without a default the page is still usable, and the toolbar control reports a failed load. */
async function setUpSavedSearches(kind: RuleKind): Promise<void> {
  const opened = locationService.getLocation();
  try {
    await copyLegacySavedSearches();
  } catch (error) {
    logError(toLoggableError(error), { context: 'copyLegacySavedSearches' });
  }
  if (new URLSearchParams(opened.search).has('search')) {
    return;
  }
  try {
    const defaultSearch = await loadDefaultSavedSearch(kind);
    const current = locationService.getLocation();
    // The user may have navigated away while the default loaded; the default belongs only to the URL that opened the page.
    const stillOpened = current.pathname === opened.pathname && current.search === opened.search;
    if (defaultSearch && stillOpened) {
      // Replacing keeps the bare URL out of the history, so Back never lands on an unfiltered list.
      locationService.partial({ search: defaultSearch.query }, true);
      trackDefaultSavedSearchApplied(kind);
    }
  } catch (error) {
    logError(toLoggableError(error), { context: 'loadDefaultSavedSearch' });
  }
}

// UserStorage rejects with the fetch error itself, which isn't an `Error`.
function toLoggableError(error: unknown): Error {
  return error instanceof Error ? error : new Error(stringifyErrorLike(error));
}
