import { API_VERSION as NOTEBOOK_API_VERSION } from '@grafana/api-clients/rtkq/dashboard/v2beta1';
import { type KindInfo } from '@grafana/runtime/unstable';
import { CORE_KINDS, getAppKinds } from 'app/core/kinds/coreKinds';
import { notebooksAvailable } from 'app/features/notebook/permissions';

/**
 * A kind whose starred objects Grafana shows. The Stars resource stores names per API group and kind; this says how
 * those names are shown.
 */
export interface StarredKind extends Pick<KindInfo, 'group' | 'kind' | 'getLabel' | 'icon'> {
  /**
   * The kind string search rows and nav leaves carry. `dashboard` and `folder` are the dashboard index's own
   * spelling, which it filters on and labels its rows with. `notebook` and an app kind's `group/Kind` label the
   * rows of a kind's own search: an app kind's kind name repeats across groups, and two kinds sharing a string
   * would share one entry.
   */
  searchKind: string;
}

/**
 * A kind whose rows come from the kind's own search endpoint, not from the dashboard index. The hits of that
 * search carry no link, so the kind needs a page to build one from the object's name.
 */
export interface KindSearchStarredKind extends StarredKind, Pick<KindInfo, 'resource'> {
  getRoute: NonNullable<KindInfo['getRoute']>;
  /**
   * The version the kind's search endpoint is mounted at, when its API group prefers another one. Notebooks share
   * the dashboard group, whose preferred version serves dashboards but not notebooks.
   */
  version?: string;
}

/**
 * The kinds of the dashboard search index whose stars Grafana shows, in display order. The index holds no other
 * kind, so a search of it never finds their stars.
 */
export const STARRED_INDEX_KINDS: readonly StarredKind[] = [CORE_KINDS.dashboard, CORE_KINDS.folder];

/** Grafana's own kind outside the dashboard index: its stars are searched like an app kind's. */
const NOTEBOOK: KindSearchStarredKind = {
  ...CORE_KINDS.notebook,
  version: NOTEBOOK_API_VERSION,
  searchKind: 'notebook',
};

let registered: readonly KindInfo[] = [];
let notebooksListed = false;
let kindSearchKinds: readonly KindSearchStarredKind[] = [];
let allKinds: readonly StarredKind[] = STARRED_INDEX_KINDS;

// Rebuilt when the registry's app kinds, or whether the user can open notebooks, changed since the last read, and
// the same arrays until then: a view memoizes on them, and reads them as the snapshot it follows. Nothing
// announces the latter change, which a view follows on its next render
function readKinds() {
  const kinds = getAppKinds();
  const listNotebooks = notebooksAvailable();
  if (
    listNotebooks === notebooksListed &&
    kinds.length === registered.length &&
    kinds.every((kind, index) => kind === registered[index])
  ) {
    return;
  }
  registered = kinds;
  notebooksListed = listNotebooks;
  kindSearchKinds = [
    ...(listNotebooks ? [NOTEBOOK] : []),
    ...kinds.flatMap(({ group, kind, resource, getLabel, icon, getRoute }) =>
      getRoute ? [{ group, kind, resource, getLabel, icon, getRoute, searchKind: `${group}/${kind}` }] : []
    ),
  ];
  allKinds = [...STARRED_INDEX_KINDS, ...kindSearchKinds];
}

/**
 * The kinds whose stars are searched through their own endpoint: notebooks, for a user who can open one, and the
 * app kinds their plugins added with a page, in the order they were added. A kind without a page has nowhere to
 * link its objects to.
 */
export function getKindSearchStarredKinds(): readonly KindSearchStarredKind[] {
  readKinds();
  return kindSearchKinds;
}

/** Every kind whose stars Grafana shows, in display order: the kinds of the index, then those searched apart. */
export function getStarredKinds(): readonly StarredKind[] {
  readKinds();
  return allKinds;
}

/** The kind with this API group and kind name, when it is one Grafana shows stars of. */
export function findStarredKind(group: string, kind: string): StarredKind | undefined {
  return getStarredKinds().find((candidate) => candidate.group === group && candidate.kind === kind);
}

/** The kind behind a search row's or nav leaf's kind string; undefined for kinds nobody can star, such as panels. */
export function findStarredKindBySearchKind(searchKind: string): StarredKind | undefined {
  return getStarredKinds().find((candidate) => candidate.searchKind === searchKind);
}
