import { useCallback, useEffect, useMemo, useState } from 'react';

import { searchServices } from '../kg/kgClient';
import { type KgEntity, type KgSearchResult } from '../kg/kgTypes';
import { NO_SCOPE, type ScopeChoice } from '../scope/scope';

import { clearPinnedService, getPinnedService, setPinnedService } from './pinnedService';
import { findPinned, selectServices, toPin } from './selectServices';

export interface ServiceListRange {
  startMs: number;
  endMs: number;
}

export type ServiceListState =
  | { status: 'loading' }
  | { status: 'error'; message: string; httpStatus?: number }
  | {
      status: 'ready';
      /** The services to list: at most ten, the ones the user asked for first. */
      entities: KgEntity[];
      /** Every service the unnamed search returned, most urgent first, which the recommendations are derived from. */
      allEntities: KgEntity[];
      /** The service the user searched last, which the card marks. */
      lastSearchedId?: number;
      /** The search hit the tenant's result limit, so a more urgent service may be missing. */
      capped: boolean;
      /** False when the graph holds more services than the search returned. */
      complete: boolean;
      /** The name being searched for, when the user has a search. */
      searchedName?: string;
    };

type Search = KgSearchResult | { status: 'loading' } | { status: 'idle' };
type SearchOk = Extract<KgSearchResult, { status: 'ok' }>;

// One search. The key names everything the answer depends on, so an answer that belongs to an earlier key is never
// shown for the current one, and the request for an earlier key is aborted.
function useSearch(
  datasourceUid: string,
  { startMs, endMs }: ServiceListRange,
  name: string | undefined,
  enabled: boolean,
  onResult?: (result: SearchOk) => void
): Search {
  const key = JSON.stringify([datasourceUid, name, startMs, endMs]);
  const [settled, setSettled] = useState<{ key: string; result: KgSearchResult }>();

  useEffect(() => {
    if (!enabled) {
      return;
    }
    const controller = new AbortController();
    searchServices({ datasourceUid, startMs, endMs, name, signal: controller.signal }).then(
      (result) => {
        if (controller.signal.aborted) {
          return;
        }
        setSettled({ key, result });
        if (result.status === 'ok') {
          onResult?.(result);
        }
      },
      (error) => {
        if (!controller.signal.aborted) {
          setSettled({
            key,
            result: { status: 'error', message: error instanceof Error ? error.message : String(error) },
          });
        }
      }
    );
    return () => controller.abort();
  }, [enabled, datasourceUid, startMs, endMs, name, key, onResult]);

  if (!enabled) {
    return { status: 'idle' };
  }
  return settled?.key === key ? settled.result : { status: 'loading' };
}

/**
 * The services the page lists. It searches the Knowledge Graph once for every service, looks the pinned service
 * up by name only when that search did not return it, and searches by name when the user does. The first service
 * a search finds becomes the pin, so the next visit lists it first. `unpin` forgets the pin and ends the search that
 * set it, so the list goes back to the most urgent services. A `scope` lists only the services found in that cluster
 * and namespace, and leaves `allEntities` whole so the pickers keep their options.
 */
export function useServiceList({
  kgDatasourceUid,
  range,
  scope = NO_SCOPE,
}: {
  kgDatasourceUid: string;
  range: ServiceListRange;
  scope?: ScopeChoice;
}) {
  const [pin, setPin] = useState(getPinnedService);
  const [searchedName, setSearchedName] = useState<string>();

  const all = useSearch(kgDatasourceUid, range, undefined, true);

  const pinIsMissing = all.status === 'ok' && pin !== undefined && !findPinned(all.entities, pin);
  const lookup = useSearch(kgDatasourceUid, range, pin?.name, pinIsMissing && searchedName === undefined);

  const rememberFirst = useCallback((result: SearchOk) => {
    const [first] = result.entities;
    if (first) {
      const next = toPin(first);
      setPinnedService(next);
      setPin(next);
    }
  }, []);
  const matches = useSearch(kgDatasourceUid, range, searchedName, searchedName !== undefined, rememberFirst);

  const state = useMemo((): ServiceListState => {
    if (all.status === 'error') {
      return all;
    }
    if (all.status !== 'ok') {
      return { status: 'loading' };
    }
    if (searchedName !== undefined) {
      if (matches.status === 'error') {
        return matches;
      }
      if (matches.status !== 'ok') {
        return { status: 'loading' };
      }
    } else if (pinIsMissing && lookup.status === 'loading') {
      return { status: 'loading' };
    }

    const selected = selectServices({
      all: all.entities,
      // A pin that cannot be looked up is left out, and the page lists the most urgent services.
      pinLookup: lookup.status === 'ok' ? lookup.entities : [],
      pin,
      matches: searchedName !== undefined && matches.status === 'ok' ? matches.entities : undefined,
      scope,
    });
    return {
      status: 'ready',
      ...selected,
      allEntities: all.entities,
      capped: all.capped,
      complete: all.complete,
      searchedName,
    };
  }, [all, lookup, matches, pin, pinIsMissing, searchedName, scope]);

  const search = useCallback((name: string) => {
    const trimmed = name.trim();
    setSearchedName(trimmed === '' ? undefined : trimmed);
  }, []);
  const clearSearch = useCallback(() => setSearchedName(undefined), []);
  const unpin = useCallback(() => {
    clearPinnedService();
    setPin(undefined);
    setSearchedName(undefined);
  }, []);

  return { state, search, clearSearch, unpin };
}
