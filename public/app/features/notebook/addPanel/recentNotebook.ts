import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from 'react';

import { store } from '@grafana/data';
import { contextSrv } from 'app/core/services/context_srv';

const RECENT_NOTEBOOK_KEY = 'grafana.notebooks.recentAdd';
const RECENT_ADD_WINDOW_MS = 4 * 60 * 60 * 1000;

export interface RecentNotebook {
  uid: string;
  title: string;
  at: number;
}

function storageKey(): string | undefined {
  const { id, orgId } = contextSrv.user;
  return id && orgId ? `${RECENT_NOTEBOOK_KEY}.${orgId}.${id}` : undefined;
}

export function getRecentNotebook(): RecentNotebook | undefined {
  const key = storageKey();
  const recent = key ? parseRecentNotebook(store.get(key)) : undefined;
  return isCurrent(recent) ? recent : undefined;
}

function parseRecentNotebook(raw: string | undefined): RecentNotebook | undefined {
  let value: RecentNotebook | undefined;
  try {
    value = raw ? JSON.parse(raw) : undefined;
  } catch {
    return undefined;
  }
  if (
    !value ||
    typeof value.uid !== 'string' ||
    !value.uid ||
    typeof value.title !== 'string' ||
    !value.title ||
    typeof value.at !== 'number' ||
    !Number.isFinite(value.at)
  ) {
    return undefined;
  }

  return value;
}

function isCurrent(recent: RecentNotebook | undefined): recent is RecentNotebook {
  if (!recent) {
    return false;
  }
  const age = Date.now() - recent.at;
  return age >= 0 && age < RECENT_ADD_WINDOW_MS;
}

export function setRecentNotebook(uid: string, title: string): void {
  const key = storageKey();
  if (key && uid && title) {
    try {
      store.setObject(key, { uid, title, at: Date.now() });
    } catch {
      return;
    }
  }
}

export function clearRecentNotebook(): void {
  const key = storageKey();
  if (key) {
    try {
      store.delete(key);
    } catch {
      return;
    }
  }
}

export function useRecentNotebook(): RecentNotebook | undefined {
  const key = storageKey();
  const subscribe = useCallback((onChange: () => void) => (key ? store.subscribe(key, onChange) : () => {}), [key]);
  const getSnapshot = useCallback(() => {
    try {
      return key ? store.get(key) : undefined;
    } catch {
      return undefined;
    }
  }, [key]);
  const value = useSyncExternalStore(subscribe, getSnapshot, () => undefined);
  const [, refresh] = useState(0);
  const recent = useMemo(() => parseRecentNotebook(value), [value]);

  useEffect(() => {
    if (!isCurrent(recent)) {
      return;
    }
    const timeout = window.setTimeout(() => refresh((n) => n + 1), recent.at + RECENT_ADD_WINDOW_MS - Date.now());
    return () => window.clearTimeout(timeout);
  }, [recent]);

  return isCurrent(recent) ? recent : undefined;
}
