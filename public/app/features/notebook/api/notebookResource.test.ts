import { configureStore } from '@reduxjs/toolkit';
import { type UnknownAction } from 'redux';
import { of, throwError } from 'rxjs';
import { createFetchResponse } from 'test/helpers/createFetchResponse';

import { type Notebook } from '@grafana/api-clients/rtkq/dashboard/v2beta1';
import { type BackendSrv, setBackendSrv } from '@grafana/runtime';
import { dashboardAPIv2beta1 } from 'app/api/clients/dashboard/v2beta1';

import { codeCell, markdownCell, notebookSpec, panelCell } from '../mutation-api/test-utils';
import { type Spec as NotebookSpec } from '../types';

import {
  createNotebook,
  duplicateNotebook,
  NotebookConflictError,
  updateNotebook,
  writeBackWithCellIds,
} from './notebookResource';

// The write dispatches through the app store; route that dispatch to a test store carrying the dashboard
// v2beta1 API so the real RTK mutation, and the real base query that decides the patch content type, both
// run. Only the transport is faked.
const createTestStore = () =>
  configureStore({
    reducer: { [dashboardAPIv2beta1.reducerPath]: dashboardAPIv2beta1.reducer },
    // The dev-only serializable/immutable checks log on the error path (the rejected RTK action carries an
    // Error instance) and jest-fail-on-console turns that into a failure.
    middleware: (getDefaultMiddleware) =>
      getDefaultMiddleware({ serializableCheck: false, immutableCheck: false }).concat(dashboardAPIv2beta1.middleware),
  });

let testStore: ReturnType<typeof createTestStore>;

jest.mock('app/store/store', () => {
  const actual = jest.requireActual('app/store/store');
  return {
    ...actual,
    dispatch: jest.fn((action: UnknownAction) => (testStore ? testStore.dispatch(action) : action)),
  };
});

/** What the apiserver returns from a notebook write: the whole resource, not just the fields one test reads. */
function savedNotebook(spec: NotebookSpec, generation = 2) {
  return {
    apiVersion: 'dashboard.grafana.app/v2beta1',
    kind: 'Notebook',
    metadata: {
      name: 'nb-1',
      namespace: 'default',
      uid: '9f1c4d2e-0b7a-4c33-8a11-6d2e5b8f0c41',
      resourceVersion: '1755',
      generation,
      creationTimestamp: '2026-08-17T09:12:44Z',
      annotations: { 'grafana.app/folder': 'incidents' },
    },
    spec,
  };
}

/** The element and id of every cell in a spec, the way the API reports what the server stored. */
function cellsOf(spec: NotebookSpec) {
  return spec.layout.spec.cells.map((item) => ({ element: item.spec.element.name, id: item.spec.id }));
}

function fetchOf(response: unknown) {
  const fetch = jest.fn().mockReturnValue(of(createFetchResponse(response)));
  setBackendSrv({ fetch } as unknown as BackendSrv);
  return fetch;
}

describe('updateNotebook', () => {
  beforeEach(() => {
    testStore = createTestStore();
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('patches the notebook by replacing its whole spec in one json-patch op', async () => {
    const spec = notebookSpec();
    const fetch = fetchOf(savedNotebook(spec));

    await updateNotebook('nb-1', spec);

    expect(fetch).toHaveBeenCalledTimes(1);
    const request = fetch.mock.calls[0][0];
    expect(request.method).toBe('PATCH');
    expect(request.url).toMatch(/\/notebooks\/nb-1$/);
    expect(request.data).toEqual([{ op: 'replace', path: '/spec', value: spec }]);
    // Not merge-patch: the base query infers this from the op array, and the whole point of the op array
    // is that a merge patch would keep elements this spec no longer has.
    expect(request.headers['Content-Type']).toBe('application/json-patch+json');
  });

  it("returns the resource's new generation and resourceVersion, so a caller can update what it cached", async () => {
    const spec = notebookSpec();
    fetchOf(savedNotebook(spec, 7));

    await expect(updateNotebook('nb-1', spec)).resolves.toEqual({
      generation: 7,
      resourceVersion: '1755',
      cells: cellsOf(spec),
    });
  });

  it('leaves resourceVersion unset when the response carries none', async () => {
    const spec = notebookSpec();
    const saved = savedNotebook(spec);
    fetchOf({ ...saved, metadata: { ...saved.metadata, resourceVersion: undefined } });

    await expect(updateNotebook('nb-1', spec)).resolves.toEqual({ generation: 2, cells: cellsOf(spec) });
  });

  it('sends only the remaining elements once a cell is deleted', async () => {
    // The case a merge patch gets wrong: `query` is gone from both the layout and the elements map, and a
    // patch that merely mentioned the survivors would leave it on the server.
    const spec = notebookSpec({
      elements: { intro: markdownCell('## Checkout latency spike') },
      cells: ['intro'],
    });
    const fetch = fetchOf(savedNotebook(spec));

    await updateNotebook('nb-1', spec);

    const sentSpec = fetch.mock.calls[0][0].data[0].value;
    expect(Object.keys(sentSpec.elements)).toEqual(['intro']);
    expect(sentSpec.layout.spec.cells).toHaveLength(1);
  });

  it('sends a resourceVersion precondition op when the caller knows the last saved one', async () => {
    const spec = notebookSpec();
    const fetch = fetchOf(savedNotebook(spec));

    await updateNotebook('nb-1', spec, '1700');

    const request = fetch.mock.calls[0][0];
    expect(request.data).toEqual([
      { op: 'replace', path: '/spec', value: spec },
      { op: 'replace', path: '/metadata/resourceVersion', value: '1700' },
    ]);
  });

  it('throws NotebookConflictError, not a generic error, when the precondition is stale', async () => {
    setBackendSrv({
      fetch: jest
        .fn()
        .mockReturnValue(throwError(() => ({ status: 409, data: { message: 'the object has been modified' } }))),
    } as unknown as BackendSrv);

    await expect(updateNotebook('nb-1', notebookSpec(), '1700')).rejects.toBeInstanceOf(NotebookConflictError);
  });

  it("throws the apiserver's own rejection message", async () => {
    setBackendSrv({
      fetch: jest
        .fn()
        .mockReturnValue(throwError(() => ({ status: 400, data: { message: 'spec.layout: unsupported kind' } }))),
    } as unknown as BackendSrv);

    await expect(updateNotebook('nb-1', notebookSpec())).rejects.toThrow('spec.layout: unsupported kind');
  });

  it('throws rather than reporting a saved notebook when the write fails with no message', async () => {
    setBackendSrv({
      fetch: jest.fn().mockReturnValue(throwError(() => ({ status: 500 }))),
    } as unknown as BackendSrv);

    // The message here comes from the shared base query's normalization, so this only pins that a failure
    // reaches the caller at all: resolving would report a generation of undefined as if the save worked.
    await expect(
      updateNotebook('nb-1', notebookSpec({ elements: { query: codeCell('up') }, cells: ['query'] }))
    ).rejects.toThrow();
  });
});

describe('createNotebook', () => {
  beforeEach(() => {
    testStore = createTestStore();
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('posts the notebook and returns the uid, url, generation and resourceVersion the server assigned', async () => {
    const spec = notebookSpec();
    const fetch = fetchOf(savedNotebook(spec, 1));

    const created = await createNotebook(spec);

    expect(fetch).toHaveBeenCalledTimes(1);
    expect(fetch.mock.calls[0][0].method).toBe('POST');
    // The generation is what lets a notebook created by autosave be reopened without its scene being
    // rebuilt from a fetch, so it has to come back rather than being dropped here. The resourceVersion
    // lets a caller that just created the notebook through a live scene (e.g. the mutation-api commands)
    // report its revision without a second read.
    expect(created).toEqual({
      uid: 'nb-1',
      url: '/notebooks/nb-1',
      generation: 1,
      resourceVersion: '1755',
      cells: cellsOf(spec),
    });
  });

  it('leaves resourceVersion unset when the response carries none', async () => {
    const spec = notebookSpec();
    const saved = savedNotebook(spec, 1);
    fetchOf({ ...saved, metadata: { ...saved.metadata, resourceVersion: undefined } });

    await expect(createNotebook(spec)).resolves.toEqual({
      uid: 'nb-1',
      url: '/notebooks/nb-1',
      generation: 1,
      cells: cellsOf(spec),
    });
  });

  it('leaves the generation unset when the response carries none', async () => {
    const spec = notebookSpec();
    const saved = savedNotebook(spec);
    // The field is optional on the wire even though the helper always fills it in.
    fetchOf({ ...saved, metadata: { ...saved.metadata, generation: undefined } });

    await expect(createNotebook(spec)).resolves.toEqual({
      uid: 'nb-1',
      url: '/notebooks/nb-1',
      resourceVersion: '1755',
      cells: cellsOf(spec),
    });
  });
});

describe('duplicateNotebook', () => {
  beforeEach(() => {
    testStore = createTestStore();
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('creates a new resource with the source content, settings and references but no source metadata', async () => {
    const sourceSpec = notebookSpec({
      title: "Checkout's errors/sec & <alerts>",
      elements: {
        chart: panelCell(1, 'p95 latency'),
        library: {
          kind: 'LibraryPanel',
          spec: { id: 2, title: 'Shared chart', libraryPanel: { uid: 'lib-1', name: 'shared-chart' } },
        },
        note: markdownCell('What we found'),
      },
    });
    const source = savedNotebook(sourceSpec, 8);
    const duplicateSpec = { ...sourceSpec, title: `Copy of ${sourceSpec.title}` };
    const copy = {
      ...savedNotebook(duplicateSpec, 1),
      metadata: { ...source.metadata, name: 'nb-copy', generation: 1, resourceVersion: '1' },
    };
    const fetch = jest
      .fn()
      .mockReturnValueOnce(of(createFetchResponse(source)))
      .mockReturnValueOnce(of(createFetchResponse(copy)));
    setBackendSrv({ fetch } as unknown as BackendSrv);

    await expect(duplicateNotebook('nb-1')).resolves.toMatchObject({ uid: 'nb-copy', cellCount: 3 });

    expect(fetch).toHaveBeenCalledTimes(2);
    expect(fetch.mock.calls[0][0]).toEqual(
      expect.objectContaining({ method: 'GET', url: expect.stringMatching(/\/notebooks\/nb-1$/) })
    );
    const created = fetch.mock.calls[1][0];
    expect(created.method).toBe('POST');
    expect(created.data.metadata).toEqual({ generateName: 'n' });
    expect(created.data.spec).toEqual(duplicateSpec);
    expect(source.spec).toEqual(sourceSpec);
  });

  it.each([
    { name: 'null', layoutSpec: { cells: null } },
    { name: 'missing', layoutSpec: {} },
  ])('saves an empty cell list and returns a count of zero when source cells are $name', async ({ layoutSpec }) => {
    const spec = notebookSpec({ elements: {} });
    const source = savedNotebook(spec);
    const sourceWithoutCells = { ...source, spec: { ...spec, layout: { ...spec.layout, spec: layoutSpec } } };
    const fetch = jest
      .fn()
      .mockReturnValueOnce(of(createFetchResponse(sourceWithoutCells)))
      .mockReturnValueOnce(of(createFetchResponse({ metadata: { name: 'nb-copy' } })));
    setBackendSrv({ fetch } as unknown as BackendSrv);

    await expect(duplicateNotebook('nb-1')).resolves.toMatchObject({ uid: 'nb-copy', cellCount: 0 });
    expect(fetch.mock.calls[1][0].data.spec.layout.spec.cells).toEqual([]);
  });

  it('does not create a copy when reading the source fails', async () => {
    const fetch = jest.fn().mockReturnValue(throwError(() => ({ status: 403, data: { message: 'Forbidden' } })));
    setBackendSrv({ fetch } as unknown as BackendSrv);

    await expect(duplicateNotebook('nb-1')).rejects.toThrow('Forbidden');
    expect(fetch).toHaveBeenCalledTimes(1);
  });
});

/** The generated client's Notebook, for a fixture built with the schema's spec type. */
function asNotebook(notebook: ReturnType<typeof savedNotebook>): Notebook {
  return notebook as unknown as Notebook;
}

describe('writeBackWithCellIds', () => {
  beforeEach(() => {
    testStore = createTestStore();
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('puts the notebook back as fetched, carrying the version it was read at, and returns what the server stored', async () => {
    const spec = notebookSpec();
    const fetched = savedNotebook(spec);
    const after = savedNotebook(spec, 3);
    const fetch = fetchOf({ ...after, metadata: { ...after.metadata, resourceVersion: '1800' } });

    const stored = await writeBackWithCellIds('nb-1', asNotebook(fetched));

    expect(fetch).toHaveBeenCalledTimes(1);
    const request = fetch.mock.calls[0][0];
    expect(request.method).toBe('PUT');
    expect(request.url).toMatch(/\/notebooks\/nb-1$/);
    expect(request.data).toEqual(fetched);
    expect(stored.metadata?.resourceVersion).toBe('1800');
    expect(stored.metadata?.generation).toBe(3);
  });

  it('fails when the server rejects the write, a conflict included', async () => {
    const fetch = jest.fn().mockReturnValue(throwError(() => ({ status: 409, data: { message: 'modified' } })));
    setBackendSrv({ fetch } as unknown as BackendSrv);

    await expect(writeBackWithCellIds('nb-1', asNotebook(savedNotebook(notebookSpec())))).rejects.toThrow();
  });
});
