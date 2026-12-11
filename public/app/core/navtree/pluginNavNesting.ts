import { type NavModelItem } from '@grafana/data';

import { isStandalonePluginPage, pluginPageId } from './utils';

/** The pages an app put in the nav, which are the ones that may nest */
export interface AppPages {
  appId: string;
  urls: ReadonlySet<string>;
  /**
   * Pages with no place in the tree because the app is hidden. They may still
   * follow a relocated page they sit under, which is placed in its own right.
   */
  unplaced: NavModelItem[];
}

/**
 * Nests each app's pages under the page whose url is their nearest path
 * ancestor, in the finished tree. Whatever is not in the tree cannot be a
 * parent, so a page lifted to a section that never got built takes nobody with
 * it. The Go equivalent is attachPendingIncludes in
 * pkg/services/navtree/navtreeimpl/applinks.go.
 *
 * Dashboards never nest, nor does a page lifted out of its app. The app's
 * default page is folded into the app link, so it is not in the tree to nest.
 */
export function nestPluginPages(tree: NavModelItem[], apps: AppPages[]): NavModelItem[] {
  return apps.reduce((next, app) => nestAppPages(next, app), tree);
}

function nestAppPages(tree: NavModelItem[], { appId, urls, unplaced }: AppPages): NavModelItem[] {
  const owned = flatten(tree).filter(
    (node) =>
      node.pluginId === appId &&
      node.id !== pluginPageId(appId) &&
      (isStandalonePluginPage(node) || urls.has(node.url ?? ''))
  );
  const nested = new Map<NavModelItem, NavModelItem[]>();
  const removed = new Set<NavModelItem>();

  // The app's own pages, wherever they ended up, hoisted ones included. A page
  // lifted out of the app is not one of them, so it parents but never moves.
  const pages = [...owned, ...unplaced].filter((node) => urls.has(node.url ?? ''));
  // A page at the app root is the app link itself, so nesting under it is nesting under the app
  const parents = [...owned, ...unplaced].filter(
    (node) => !urls.has(node.url ?? '') || cleanNavUrl(node.url) !== `/a/${appId}`
  );
  for (const page of pages) {
    const parent = nearestAncestorByPath(page, parents);
    if (parent) {
      nested.set(parent, [...(nested.get(parent) ?? []), page]);
      removed.add(page);
    }
  }
  if (nested.size === 0) {
    return tree;
  }

  // An app whose pages all nested elsewhere has nothing left to show, as on the
  // server. One with a default or root page still has that page, folded into it.
  const appNode = flatten(tree).find((node) => node.id === pluginPageId(appId));
  if (appNode && !urls.has(appNode.url ?? '') && (appNode.children ?? []).every((child) => removed.has(child))) {
    removed.add(appNode);
  }

  const build = (node: NavModelItem): NavModelItem => {
    const own = (node.children ?? []).filter((child) => !removed.has(child));
    const added = nested.get(node) ?? [];
    if (own.length === (node.children ?? []).length && added.length === 0 && !own.some(hasNestedChanges)) {
      return node;
    }
    return { ...node, children: [...own, ...added].map(build) };
  };
  const hasNestedChanges = (node: NavModelItem): boolean =>
    nested.has(node) || (node.children ?? []).some((child) => removed.has(child) || hasNestedChanges(child));

  return tree.filter((node) => !removed.has(node)).map(build);
}

function flatten(nodes: NavModelItem[]): NavModelItem[] {
  return nodes.flatMap((node) => [node, ...flatten(node.children ?? [])]);
}

/**
 * The candidate whose url is the deepest segment prefix of the page's url, or
 * undefined when none is, which leaves the page where it is.
 */
function nearestAncestorByPath(page: NavModelItem, candidates: NavModelItem[]): NavModelItem | undefined {
  const child = cleanNavUrl(page.url);
  let best: NavModelItem | undefined;
  for (const candidate of candidates) {
    const parent = cleanNavUrl(candidate.url);
    // An empty path is no ancestor of anything, and /settings is not one of
    // /settings-advanced
    if (candidate === page || !parent || !child.startsWith(`${parent}/`)) {
      continue;
    }
    if (!best || parent.length > cleanNavUrl(best.url).length) {
      best = candidate;
    }
  }
  return best;
}

/** Strips query, fragment and trailing slash so urls compare on segment boundaries */
function cleanNavUrl(url: string | undefined): string {
  const path = url ?? '';
  const end = path.search(/[?#]/);
  return (end >= 0 ? path.slice(0, end) : path).replace(/\/+$/, '');
}
