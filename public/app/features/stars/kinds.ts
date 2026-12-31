import { API_VERSION as NOTEBOOK_API_VERSION } from '@grafana/api-clients/rtkq/dashboard/v2beta1';
import { getAPIGroup } from '@grafana/runtime';
import { type KindInfo } from '@grafana/runtime/unstable';
import { appKindKey, CORE_KINDS, getAppKinds } from 'app/core/kinds/coreKinds';
import { notebooksAvailable } from 'app/features/notebook/permissions';

/**
 * A kind whose starred objects Grafana shows. The Stars resource stores names per API group and kind; this says how
 * those names are shown.
 */
export interface StarredKind extends Pick<
  KindInfo,
  'group' | 'kind' | 'folderScoped' | 'getLabel' | 'getPluralLabel' | 'icon'
> {
  /**
   * The kind string search rows and nav leaves carry. A kind of the dashboard index has the index's own spelling,
   * which the index filters on and labels its rows with. The rows of a kind's own search are labelled by the
   * client: a core kind by a short name, an app kind as `group/Kind`, since kind names repeat across groups and
   * two kinds sharing a string would share one entry.
   */
  searchKind: string;
}

/**
 * A kind whose rows come from the kind's own search endpoint, not from the dashboard index. The hits of that
 * search carry no link, so the kind needs a page to build one from the object's name.
 */
export interface StarredEndpointKind extends StarredKind, Pick<KindInfo, 'resource'> {
  getRoute: NonNullable<KindInfo['getRoute']>;
  /**
   * The version the kind's search endpoint is served at for the current user, or undefined when it is not served
   * to them.
   */
  searchVersion: () => Promise<string | undefined>;
}

/**
 * The kinds of the dashboard search index whose stars Grafana shows, in display order. The index holds no other
 * kind, so a search of it never finds their stars.
 */
export const STARRED_INDEX_KINDS: readonly StarredKind[] = [CORE_KINDS.dashboard, CORE_KINDS.folder];

/** Grafana's own kind outside the dashboard index: its stars are searched like an app kind's. */
const NOTEBOOK: StarredEndpointKind = {
  ...CORE_KINDS.notebook,
  searchKind: 'notebook',
  // Its API group prefers a version that does not serve it. The server refuses the search of a user it is not
  // available to, so that search is not made
  searchVersion: async () => (notebooksAvailable() ? NOTEBOOK_API_VERSION : undefined),
};

// The app kinds the lists below were built from; undefined until the first read, which builds them
let registered: readonly KindInfo[] | undefined;
let endpointKinds: readonly StarredEndpointKind[] = [];
let allKinds: readonly StarredKind[] = [];

// Rebuilt when the registry's app kinds changed since the last read, and the same arrays until then: a view
// memoizes on them, and reads them as the snapshot of the registry it follows
function readAppKinds() {
  const kinds = getAppKinds();
  if (kinds.length === registered?.length && kinds.every((kind, index) => kind === registered?.[index])) {
    return;
  }
  registered = kinds;
  endpointKinds = [
    NOTEBOOK,
    ...kinds.flatMap((info) =>
      info.getRoute
        ? [
            {
              ...info,
              getRoute: info.getRoute,
              searchKind: appKindKey(info),
              // An app owns its kind's versions, and core reads only the search results, which every version
              // shares, so the version its API group prefers will do. There is none when the instance does not
              // serve the group, as when the plugin is not installed, or when API discovery cannot answer
              searchVersion: async () => (await getAPIGroup(info.group))?.preferredVersion,
            },
          ]
        : []
    ),
  ];
  allKinds = [...STARRED_INDEX_KINDS, ...endpointKinds];
}

/**
 * The kinds whose stars are searched through their own endpoint: Grafana's own kinds outside the dashboard index,
 * then the app kinds in the kind registry with a page, in the order they were added. A kind without a page has
 * nowhere to link its objects to.
 */
export function getStarredEndpointKinds(): readonly StarredEndpointKind[] {
  readAppKinds();
  return endpointKinds;
}

/** Every kind whose stars Grafana shows, in display order: the kinds of the index, then those searched apart. */
export function getStarredKinds(): readonly StarredKind[] {
  readAppKinds();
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
