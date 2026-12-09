import { store } from '@grafana/data';

/**
 * The notebooks the panel menu's Add to notebook submenu offers: the one you last added to, then the
 * most recently changed others. Kept in local storage because the menu is built synchronously, with
 * no time to ask the server; the sidebar refreshes it whenever it lists notebooks.
 *
 * Design prototype only: a real version would read this from search.
 */
export interface RecentNotebook {
  uid: string;
  title: string;
  /** Unix millis of the last change we know of. */
  updated: number;
}

const RECENT_KEY = 'grafana.notebooks.sidePanel.recent';
const LAST_USED_KEY = 'grafana.notebooks.sidePanel.lastUsed';
const MAX_RECENT = 5;

export function getLastUsedNotebook(): RecentNotebook | undefined {
  return store.getObject<RecentNotebook | undefined>(LAST_USED_KEY, undefined);
}

/** Up to five notebooks besides the last used one, most recently changed first. */
export function getRecentNotebooks(): RecentNotebook[] {
  const lastUsed = getLastUsedNotebook();
  return store
    .getObject<RecentNotebook[]>(RECENT_KEY, [])
    .filter((notebook) => notebook.uid !== lastUsed?.uid)
    .slice(0, MAX_RECENT);
}

/** Whatever you add to becomes the default for the next add. */
export function rememberLastUsedNotebook(notebook: { uid: string; title: string }): void {
  const entry = { ...notebook, updated: Date.now() };
  store.setObject(LAST_USED_KEY, entry);
  mergeRecent([entry]);
}

/** Called with the sidebar's notebook list, so the menu's recent list follows the server. */
export function rememberRecentNotebooks(notebooks: RecentNotebook[]): void {
  mergeRecent(notebooks);
}

function mergeRecent(notebooks: RecentNotebook[]): void {
  const byUid = new Map(store.getObject<RecentNotebook[]>(RECENT_KEY, []).map((n) => [n.uid, n]));
  for (const notebook of notebooks) {
    const known = byUid.get(notebook.uid);
    if (!known || known.updated <= notebook.updated) {
      byUid.set(notebook.uid, notebook);
    }
  }
  const merged = [...byUid.values()].sort((a, b) => b.updated - a.updated).slice(0, MAX_RECENT + 1);
  store.setObject(RECENT_KEY, merged);
}

/** "Notebook - 2026-12-04", then "(2)", "(3)"... when there's already one from that day. */
export function nextNotebookTitle(existingTitles: string[], date: string): string {
  const base = `Notebook - ${date}`;
  const taken = new Set(existingTitles);
  if (!taken.has(base)) {
    return base;
  }
  let n = 2;
  while (taken.has(`${base} (${n})`)) {
    n++;
  }
  return `${base} (${n})`;
}
