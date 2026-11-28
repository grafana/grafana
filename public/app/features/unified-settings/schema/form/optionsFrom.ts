import { useEffect, useRef, useState } from 'react';
import { type Subscription } from 'rxjs';

import { t } from '@grafana/i18n';
import { getBackendSrv, isFetchError } from '@grafana/runtime';
import { getPluginResourcesBaseUrl } from '@grafana/runtime/internal';

import { type SettingsOption, type SettingsOptionsFrom } from '../model';
import { getOwn, isObject, type Values } from '../paths';

import { resourceUrl } from './actions';

/** A list longer than this is cut: a select that long is unusable, and every option is rendered on open */
export const MAX_REMOTE_OPTIONS = 1000;
/** Typing in a field a list depends on refetches once the typing stops */
export const REFETCH_DEBOUNCE_MS = 300;
const MAX_LABEL_LENGTH = 200;
const MAX_DESCRIPTION_LENGTH = 2000;

export interface RemoteOptions {
  /** `waiting`: a setting the list depends on is empty, so nothing is fetched */
  status: 'waiting' | 'loading' | 'ready' | 'error';
  options: SettingsOption[];
  /** The resource returned more than `MAX_REMOTE_OPTIONS` items */
  truncated: boolean;
  error?: string;
  retry: () => void;
}

/**
 * The query string for the current values of the settings the list depends on, or undefined while one of them is
 * empty. A string, so a row is only re-rendered when it changes.
 */
export function optionsQuery(source: SettingsOptionsFrom, values: Values): string | undefined {
  const query = new URLSearchParams();
  for (const { name, key } of source.params) {
    const value = getOwn(values, key);
    if ((typeof value !== 'string' && typeof value !== 'number' && typeof value !== 'boolean') || value === '') {
      return undefined;
    }
    query.set(name, String(value));
  }
  return query.toString();
}

/** Throws unless the path stays inside the plugin's resources; the query only carries encoded setting values */
export function optionsUrl(base: string, source: SettingsOptionsFrom, query: string): string {
  const url = resourceUrl(base, source.path);
  return query ? `${url}?${query}` : url;
}

function fitsType(type: SettingsOptionsFrom['valueType'], value: unknown): value is string | number {
  switch (type) {
    case 'string':
      return typeof value === 'string';
    case 'number':
      return typeof value === 'number' && Number.isFinite(value);
    case 'integer':
      return typeof value === 'number' && Number.isInteger(value);
  }
}

function text(value: unknown, max: number): string | undefined {
  return typeof value === 'string' || typeof value === 'number' ? String(value).slice(0, max) || undefined : undefined;
}

/**
 * Reads a JSON array of strings, numbers or objects, or `{items: [...]}`. Items of the wrong type and repeated values
 * are dropped, since the server would reject them or the select could not tell them apart.
 */
export function parseRemoteOptions(
  source: SettingsOptionsFrom,
  data: unknown
): { options: SettingsOption[]; truncated: boolean } {
  const items = Array.isArray(data) ? data : isObject(data) && Array.isArray(data.items) ? data.items : undefined;
  if (!items) {
    throw new Error(t('unified-settings.options-from.bad-response', 'The plugin did not answer with a list.'));
  }
  const seen = new Set<string | number>();
  const options: SettingsOption[] = [];
  for (const item of items.slice(0, MAX_REMOTE_OPTIONS)) {
    const value: unknown = isObject(item) ? getOwn(item, source.valueKey) : item;
    if (!fitsType(source.valueType, value) || seen.has(value)) {
      continue;
    }
    seen.add(value);
    options.push({
      value,
      label: (isObject(item) ? text(getOwn(item, source.labelKey), MAX_LABEL_LENGTH) : undefined) ?? String(value),
      description:
        isObject(item) && source.descriptionKey
          ? text(getOwn(item, source.descriptionKey), MAX_DESCRIPTION_LENGTH)
          : undefined,
    });
  }
  return { options, truncated: items.length > MAX_REMOTE_OPTIONS };
}

function describeError(err: unknown): string {
  if (isFetchError(err) && isObject(err.data) && typeof err.data.message === 'string') {
    return err.data.message;
  }
  return err instanceof Error && err.message
    ? err.message
    : t('unified-settings.options-from.failed', 'The plugin did not answer.');
}

/**
 * Fetches the choices of an `x-grafana-options-from` field from the plugin's resources. The first fetch starts
 * right away; a change of the settings it depends on refetches after `REFETCH_DEBOUNCE_MS`, and the request that
 * was in flight is cancelled, as it is on unmount.
 * @param pluginId - Owner of the resources; undefined where the form has none (App Platform resource forms)
 * @param query - From `optionsQuery`; undefined while a setting the list depends on is empty
 */
export function useRemoteOptions(
  pluginId: string | undefined,
  source: SettingsOptionsFrom,
  query: string | undefined
): RemoteOptions {
  const [attempt, setAttempt] = useState(0);
  // The outcome of one request, keyed so that an outcome for other values or an earlier attempt is never shown
  const [settled, setSettled] = useState<(Omit<RemoteOptions, 'retry'> & { request: string }) | undefined>();
  const request = query === undefined ? undefined : `${attempt}?${query}`;
  // The query of the previous run: undefined before the first, null while waiting for an empty setting. Only the
  // first fetch of a mount starts at once; the user typing in a setting the list depends on is waited out.
  const lastQuery = useRef<string | null | undefined>(undefined);

  useEffect(() => {
    if (query === undefined) {
      lastQuery.current = null;
      return undefined;
    }
    if (!pluginId) {
      return undefined;
    }
    let cancelled = false;
    let subscription: Subscription | undefined;
    const key = `${attempt}?${query}`;
    const fail = (err: unknown) => {
      if (!cancelled) {
        setSettled({ request: key, status: 'error', options: [], truncated: false, error: describeError(err) });
      }
    };
    const load = async () => {
      try {
        const url = optionsUrl(await getPluginResourcesBaseUrl(pluginId), source, query);
        if (cancelled) {
          return;
        }
        subscription = getBackendSrv()
          .fetch<unknown>({ url, method: 'GET', showErrorAlert: false, showSuccessAlert: false })
          .subscribe({
            next: ({ data }) => {
              try {
                setSettled({ request: key, status: 'ready', ...parseRemoteOptions(source, data) });
              } catch (err) {
                fail(err);
              }
            },
            error: fail,
          });
      } catch (err) {
        fail(err);
      }
    };

    const debounce = lastQuery.current !== undefined && lastQuery.current !== query;
    lastQuery.current = query;
    const timer = debounce ? setTimeout(load, REFETCH_DEBOUNCE_MS) : undefined;
    if (!debounce) {
      void load();
    }
    return () => {
      cancelled = true;
      clearTimeout(timer);
      subscription?.unsubscribe();
    };
  }, [pluginId, source, query, attempt]);

  const retry = () => setAttempt((n) => n + 1);
  if (query === undefined) {
    return { status: 'waiting', options: [], truncated: false, retry };
  }
  if (!pluginId) {
    return {
      status: 'error',
      options: [],
      truncated: false,
      error: t('unified-settings.options-from.unsupported', 'This form cannot load choices from a plugin.'),
      retry,
    };
  }
  if (settled && settled.request === request) {
    const { request: _request, ...outcome } = settled;
    return { ...outcome, retry };
  }
  // Choices for other values would be wrong, so they go as soon as the values change
  return { status: 'loading', options: [], truncated: false, retry };
}
