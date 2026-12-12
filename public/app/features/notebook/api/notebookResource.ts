/**
 * Notebook resource I/O: reading and writing the `notebooks` resource itself, as opposed to the scene
 * that renders one. When the spec moves off `v2beta1` this is the file that changes, and nothing that
 * renders or serializes a notebook has to.
 */

import { API_GROUP, API_VERSION, type Notebook } from '@grafana/api-clients/rtkq/dashboard/v2beta1';
import { t } from '@grafana/i18n';
import { dashboardAPIv2beta1 } from 'app/api/clients/dashboard/v2beta1';
import { extractErrorMessage } from 'app/api/utils';
import { type Resource } from 'app/features/apiserver/types';
import { dispatch } from 'app/store/store';

import { NOTEBOOK_KIND } from '../constants';
import { type Spec as NotebookSpec } from '../types';
import { notebookViewUrl } from '../urls';

/**
 * Prefix for a server-generated notebook name, as Grafana's new-dashboard save uses `generateName: 'd'`.
 * The apiserver appends a random suffix and returns the final name, so no uid is invented client-side.
 */
const NOTEBOOK_NAME_PREFIX = 'n';

const NOTEBOOK_API_VERSION = `${API_GROUP}/${API_VERSION}`;

export interface CreatedNotebook {
  uid: string;
  url: string;
  /** The generation the server assigned it, when the response reported one. */
  generation?: number;
  /** The resourceVersion the server assigned it, when the response reported one. */
  resourceVersion?: string;
  /** The cells the server stored, in layout order, which is where the ids it gave them are. */
  cells?: StoredCell[];
}

/** What a client needs to know about a cell the server stored: which element it points at, and its id. */
export interface StoredCell {
  element: string;
  id?: string;
}

function storedCellsOf(spec: Notebook['spec'] | undefined): StoredCell[] | undefined {
  return spec?.layout?.spec?.cells?.map((item) => ({ element: item.spec.element.name, id: item.spec.id }));
}

/**
 * Assemble the resource envelope `transformNotebookToScene` reads, for a spec that is not coming off a
 * fetch. Only `metadata.name` and `spec` are read by the transform, and the cast is what lets the name be
 * absent for an unsaved notebook rather than `''`: a uid the scene would then carry on a field that means
 * the resource's k8s name.
 */
export function notebookResourceFor(uid: string | undefined, spec: NotebookSpec): Resource<NotebookSpec> {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- in-memory envelope: the transform reads metadata.name and spec, and there is no server response to carry the rest
  return {
    apiVersion: NOTEBOOK_API_VERSION,
    kind: NOTEBOOK_KIND,
    metadata: uid ? { name: uid } : {},
    spec,
  } as Resource<NotebookSpec>;
}

/** Create a notebook and return the uid the apiserver assigned it. */
export async function createNotebook(spec: NotebookSpec): Promise<CreatedNotebook> {
  const notebook: Notebook = {
    // A k8s create body carries its own type: the apiserver will not infer them from the endpoint.
    apiVersion: NOTEBOOK_API_VERSION,
    kind: NOTEBOOK_KIND,
    metadata: { generateName: NOTEBOOK_NAME_PREFIX },
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- generated client type bridged to the schema spec type at the write seam
    spec: spec as unknown as Notebook['spec'],
  };

  // `track: false`: nothing renders this mutation's state, so a tracked create would leave a cache entry
  // in the store that no component subscribes to and nothing resets.
  const result = await dispatch(dashboardAPIv2beta1.endpoints.createNotebook.initiate({ notebook }, { track: false }));

  if ('error' in result && result.error) {
    throw new Error(extractErrorMessage(result.error, 'Failed to create the notebook.'));
  }

  const uid = result.data?.metadata?.name;
  if (!uid) {
    throw new Error('The notebook was created but the response carried no name, so it cannot be opened.');
  }

  // The route's own helper, not a path restated here: `opened` compares this against where the push
  // landed, so a second spelling of the route reports success from a page with no notebook on it.
  //
  // The generation comes back so a notebook created by autosave can be reopened without rebuilding its
  // scene: NotebookPageStateManager compares it, and a missing number reads as somebody else's write.
  //
  // The resourceVersion comes back too, so a caller that just wrote through the scene (e.g. the
  // mutation-api commands) can report the new revision without a second, racy read of its own.
  return {
    uid,
    url: notebookViewUrl(uid),
    generation: result.data?.metadata?.generation,
    resourceVersion: result.data?.metadata?.resourceVersion,
    cells: storedCellsOf(result.data?.spec),
  };
}

/** Copy the saved spec into a new resource, preserving panel and datasource references but not resource history. */
export async function duplicateNotebook(uid: string): Promise<CreatedNotebook & { cellCount: number }> {
  const read = await dispatch(
    dashboardAPIv2beta1.endpoints.getNotebook.initiate({ name: uid }, { subscribe: false, forceRefetch: true })
  );

  if ('error' in read && read.error) {
    throw new Error(extractErrorMessage(read.error, 'Failed to read the notebook.'));
  }

  if (!read.data) {
    throw new Error('The notebook could not be read, so it was not duplicated.');
  }

  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- generated client type bridged to the schema spec at the read seam
  const source = read.data.spec as unknown as NotebookSpec;
  const cells = source.layout.spec.cells ?? [];
  const created = await createNotebook({
    ...source,
    layout: { ...source.layout, spec: { ...source.layout.spec, cells } },
    title: t('notebooks.duplicate.title', 'Copy of {{title}}', {
      title: source.title,
      interpolation: { escapeValue: false },
    }),
  });
  return { ...created, cellCount: created.cells?.length ?? cells.length };
}

/**
 * Someone else wrote to the notebook between the read and the write below. Its own type rather than a
 * status code the caller has to sniff for: this is the one write failure a user can act on, and the
 * resourceVersion that produces it is this module's business, not the caller's.
 */
export class NotebookConflictError extends Error {}

/**
 * Read-modify-write of a notebook's spec.
 *
 * The whole resource goes back, not just the spec, because that carries its `resourceVersion` — which
 * is what makes the apiserver reject a notebook someone else edited in between instead of silently
 * overwriting them. A caller that only sent the spec would win every race by accident.
 *
 * The read is deliberately uncached: a spec left over from an earlier fetch would be written straight
 * back, dropping whatever changed since.
 */
export async function updateNotebookSpec(
  uid: string,
  update: (spec: NotebookSpec) => NotebookSpec
): Promise<NotebookSpec> {
  const read = await dispatch(
    dashboardAPIv2beta1.endpoints.getNotebook.initiate({ name: uid }, { subscribe: false, forceRefetch: true })
  );

  if ('error' in read && read.error) {
    throw new Error(extractErrorMessage(read.error, 'Failed to read the notebook.'));
  }

  const current = read.data;
  if (!current) {
    throw new Error('The notebook could not be read, so the change was not applied.');
  }

  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- generated client type bridged to the schema spec type at the read seam
  const next = update(current.spec as unknown as NotebookSpec);

  // `track: false` for the same reason as the create above: nothing renders this mutation's state, so
  // a tracked write parks its result in the store with no component subscribed and nothing to reset
  // it - and for a PUT that result is the whole notebook the server echoed back. The invalidation
  // that drops this notebook's cached GET is unaffected: RTK Query keys tag invalidation off the
  // thunk being fulfilled, not off `track`.
  const result = await dispatch(
    dashboardAPIv2beta1.endpoints.replaceNotebook.initiate(
      {
        name: uid,
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- generated client type bridged to the schema spec type at the write seam
        notebook: { ...current, spec: next as unknown as Notebook['spec'] },
      },
      { track: false }
    )
  );

  if ('error' in result && result.error) {
    if (isConflict(result.error)) {
      throw new NotebookConflictError(
        extractErrorMessage(result.error, 'The notebook changed while you were editing.')
      );
    }
    throw new Error(extractErrorMessage(result.error, 'Failed to save the notebook.'));
  }

  return next;
}

/**
 * Writes a notebook back exactly as it was read, so the server gives its cells ids, and returns what the
 * server stored.
 *
 * For a notebook that predates ids, at load, before a scene exists to be edited. The notebook goes back
 * as fetched, resourceVersion included, so someone else's save in between is a conflict rather than an
 * overwrite, and the caller builds its scene from what comes back, which holds the ids and the new
 * revision. Not from a scene, which is not the stored notebook: a panel still waiting on its plugin's
 * migration has had its original settings moved into the scene.
 */
export async function writeBackWithCellIds(uid: string, notebook: Notebook): Promise<Notebook> {
  const result = await dispatch(
    dashboardAPIv2beta1.endpoints.replaceNotebook.initiate({ name: uid, notebook }, { track: false })
  );

  if ('error' in result && result.error) {
    throw new Error(extractErrorMessage(result.error, 'Failed to save the notebook.'));
  }
  if (!result.data) {
    throw new Error('The server returned no notebook.');
  }

  return result.data;
}

/**
 * The resourceVersion the server holds for a notebook right now, or undefined when it cannot be read.
 *
 * Uncached for the same reason as `updateNotebookSpec`'s read: a version left over from an earlier fetch
 * is exactly the stale answer a caller checking for someone else's save is trying to avoid. A failed read
 * is undefined, not an error, because the check it serves is advisory: the save still carries its own
 * precondition.
 */
export async function readNotebookResourceVersion(uid: string): Promise<string | undefined> {
  const read = await dispatch(
    dashboardAPIv2beta1.endpoints.getNotebook.initiate({ name: uid }, { subscribe: false, forceRefetch: true })
  );
  return 'error' in read && read.error ? undefined : read.data?.metadata?.resourceVersion;
}

/**
 * Replace an existing notebook's spec, leaving its metadata alone.
 *
 * A JSON patch replacing all of `/spec`, not a merge patch: `spec.elements` is a keyed map, so a merge
 * would leave a deleted cell's element behind. Not a PUT either, which would replace metadata and strip
 * the notebook's folder annotation. Full reasoning in the spec, section 5.1.
 *
 * `generation` is optional rather than defaulted to 0, because the caller compares it with `===` against
 * an optional field and a 0 would read as a difference. `resourceVersion` is carried the same way, for a
 * caller that needs to report the post-write revision without a second read racing this write's own
 * persistence.
 */
export async function updateNotebook(
  uid: string,
  spec: NotebookSpec,
  resourceVersion?: string
): Promise<{ generation?: number; resourceVersion?: string; cells?: StoredCell[] }> {
  const patch = [
    { op: 'replace', path: '/spec', value: spec },
    ...(resourceVersion !== undefined
      ? [{ op: 'replace', path: '/metadata/resourceVersion', value: resourceVersion }]
      : []),
  ];

  const result = await dispatch(
    dashboardAPIv2beta1.endpoints.updateNotebook.initiate(
      // `createBaseQuery` infers the json-patch content type from the array of ops.
      { name: uid, patch },
      // Untracked like the create: nothing renders this mutation's state, and autosave writes often.
      { track: false }
    )
  );

  if ('error' in result && result.error) {
    if (isConflict(result.error)) {
      throw new NotebookConflictError(
        extractErrorMessage(result.error, 'The notebook changed while you were editing.')
      );
    }
    throw new Error(extractErrorMessage(result.error, 'Failed to save the notebook.'));
  }

  return {
    generation: result.data?.metadata?.generation,
    resourceVersion: result.data?.metadata?.resourceVersion,
    cells: storedCellsOf(result.data?.spec),
  };
}

function isConflict(error: unknown): boolean {
  return typeof error === 'object' && error !== null && 'status' in error && error.status === 409;
}
