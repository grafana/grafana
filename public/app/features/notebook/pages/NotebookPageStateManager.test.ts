import { configureStore } from '@reduxjs/toolkit';
import { waitFor } from '@testing-library/react';
import { HttpResponse, delay, http } from 'msw';
import { type UnknownAction } from 'redux';

import { setBackendSrv } from '@grafana/runtime';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { dashboardAPIv2beta1 } from 'app/api/clients/dashboard/v2beta1';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { type Resource } from 'app/features/apiserver/types';

import { NotebookAnalytics } from '../analytics/main';
import { NOTEBOOK_ENTRY_POINT } from '../analytics/types';
import { NotebookAutosave } from '../scene/NotebookAutosave';
import { NotebookScene } from '../scene/NotebookScene';
import { type Spec as NotebookSpec, defaultSpec as defaultNotebookSpec } from '../types';

import { NotebookPageStateManager } from './NotebookPageStateManager';

jest.mock('../analytics/main', () => ({ NotebookAnalytics: { loaded: jest.fn() } }));

const mockGetPanelPluginMetasMap = jest.fn();
jest.mock('@grafana/runtime/internal', () => {
  const actual = jest.requireActual('@grafana/runtime/internal');
  return {
    ...actual,
    getPanelPluginMetasMap: (...args: unknown[]) =>
      mockGetPanelPluginMetasMap(...args) ?? actual.getPanelPluginMetasMap(...args),
  };
});

const NOTEBOOK_URL = '/apis/dashboard.grafana.app/v2beta1/namespaces/:namespace/notebooks/:name';

/** Long enough for a request made after this one to answer first. */
const SLOW_RESPONSE_MS = 50;

// The api client issues its requests through the backend service, which msw then intercepts.
setBackendSrv(backendSrv);
setupMockServer();

// The state manager dispatches the notebook query through the app store; route that dispatch to a
// test store that carries the dashboard v2beta1 API so the RTK query actually runs.
const createTestStore = () =>
  configureStore({
    reducer: { [dashboardAPIv2beta1.reducerPath]: dashboardAPIv2beta1.reducer },
    // The dev-only serializable/immutable checks log on the error path (the rejected RTK action
    // carries an Error instance) and jest-fail-on-console turns that into a failure.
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

function notebookResource(name = 'nb-1', generation = 1): Resource<NotebookSpec> {
  return {
    apiVersion: 'dashboard.grafana.app/v2beta1',
    kind: 'Notebook',
    metadata: { name, resourceVersion: '1', generation, creationTimestamp: '2026-07-01T00:00:00Z' },
    spec: {
      ...defaultNotebookSpec(),
      title: 'My notebook',
      tags: ['incident'],
      elements: {
        md1: { kind: 'Cell', spec: { content: { kind: 'Markdown', spec: { text: 'Hello' } } } },
      },
      layout: {
        kind: 'NotebookLayout',
        spec: {
          cells: [
            {
              kind: 'NotebookLayoutItem',
              spec: { element: { kind: 'ElementReference', name: 'md1' }, source: 'assistant' },
            },
          ],
        },
      },
    },
  };
}

/** What the network was actually asked for, so a test can show nothing was fetched. */
let requested: string[] = [];

function notebookHandler(respond: (name: string) => Response | Promise<Response>, options?: { once: boolean }) {
  return http.get(
    NOTEBOOK_URL,
    async ({ params }) => {
      const name = String(params.name);
      requested.push(name);
      return respond(name);
    },
    options
  );
}

/** Serves whichever notebook is asked for, at generation 1 unless one is listed otherwise. */
function serveNotebooks(generations: Record<string, number> = {}) {
  server.use(notebookHandler((name) => HttpResponse.json(notebookResource(name, generations[name] ?? 1))));
}

/** One response per generation, in order, so a reload can see the resource move underneath it. */
function serveGenerations(...generations: number[]) {
  server.use(
    ...generations.map((generation) =>
      notebookHandler((name) => HttpResponse.json(notebookResource(name, generation)), { once: true })
    )
  );
}

/** Holds `nb-slow` back, so a request made after it lands first. */
function serveNotebooksHoldingSlowOne() {
  server.use(
    notebookHandler(async (name) => {
      if (name === 'nb-slow') {
        await delay(SLOW_RESPONSE_MS);
      }
      return HttpResponse.json(notebookResource(name));
    })
  );
}

describe('NotebookPageStateManager', () => {
  beforeEach(() => {
    testStore = createTestStore();
    requested = [];
    jest.mocked(NotebookAnalytics.loaded).mockClear();
    // The scene cache is module state, shared by every manager so that one notebook on screen twice
    // is one scene and therefore one autosave. That makes it outlive a `new` manager, so each case
    // has to start from empty or it inherits the previous one's scenes and reads as a cache hit.
    new NotebookPageStateManager({ isLoading: false }).clearSceneCache();
  });

  it('fetches the notebook and builds a NotebookScene', async () => {
    serveNotebooks();
    const manager = new NotebookPageStateManager({ isLoading: false });

    await manager.loadNotebook('nb-1');

    expect(manager.state.loadError).toBeUndefined();
    expect(manager.state.isLoading).toBe(false);
    expect(manager.state.scene).toBeInstanceOf(NotebookScene);
    expect(manager.state.scene?.state.title).toBe('My notebook');
    expect(manager.state.scene?.state.body.state.cells).toHaveLength(1);
  });

  it('reuses the cached scene when the resource generation is unchanged', async () => {
    serveNotebooks();
    const manager = new NotebookPageStateManager({ isLoading: false });

    await manager.loadNotebook('nb-1');
    const first = manager.state.scene?.state.key;
    await manager.loadNotebook('nb-1');

    expect(manager.state.scene?.state.key).toBe(first);
  });

  // Leaving a notebook and coming back to it is not a document replacement: it's the same scene,
  // with the same editHistory, reused from the cache above. A person who navigated away by mistake
  // should not find their undo history gone.
  it('keeps the cached scene’s undo history across a revisit', async () => {
    serveNotebooks();
    const manager = new NotebookPageStateManager({ isLoading: false });

    await manager.loadNotebook('nb-1');
    manager.state.scene?.state.body.addCell('code', 1);
    expect(manager.state.scene?.editHistory.state.canUndo).toBe(true);

    await manager.loadNotebook('nb-1');

    expect(manager.state.scene?.editHistory.state.canUndo).toBe(true);
  });

  it("reuses the cached scene when the only thing that moved the generation was this page's own save", async () => {
    serveGenerations(1, 2);
    const manager = new NotebookPageStateManager({ isLoading: false });

    await manager.loadNotebook('nb-1');
    const first = manager.state.scene?.state.key;
    manager.state.scene?.autosave.setState({ savedGeneration: 2 });
    // Emptied so the second load actually reaches the server, which is what happens once the query
    // layer's own entry expires.
    testStore.dispatch(dashboardAPIv2beta1.util.resetApiState());

    await manager.loadNotebook('nb-1');

    expect(manager.state.scene?.state.key).toBe(first);
  });

  it('rebuilds the scene when the server moved past what this page saved', async () => {
    serveGenerations(1, 3);
    const manager = new NotebookPageStateManager({ isLoading: false });

    await manager.loadNotebook('nb-1');
    const first = manager.state.scene?.state.key;
    manager.state.scene?.autosave.setState({ savedGeneration: 2 });
    testStore.dispatch(dashboardAPIv2beta1.util.resetApiState());

    await manager.loadNotebook('nb-1');

    expect(manager.state.scene).toBeInstanceOf(NotebookScene);
    expect(manager.state.scene?.state.key).not.toBe(first);
  });

  // The flip side of the cache-reuse case above: once the server moved past what this page saved,
  // the rebuild is a genuinely different document, built fresh — its editHistory starts empty by
  // construction, not by anything clearing the old one.
  it('starts with an empty undo history when the scene is rebuilt rather than reused', async () => {
    serveGenerations(1, 3);
    const manager = new NotebookPageStateManager({ isLoading: false });

    await manager.loadNotebook('nb-1');
    manager.state.scene?.state.body.addCell('code', 1);
    expect(manager.state.scene?.editHistory.state.canUndo).toBe(true);
    manager.state.scene?.autosave.setState({ savedGeneration: 2 });
    testStore.dispatch(dashboardAPIv2beta1.util.resetApiState());

    await manager.loadNotebook('nb-1');

    expect(manager.state.scene?.editHistory.state.canUndo).toBe(false);
  });

  it('keeps the cached scene when the query layer answers from before this page saved', async () => {
    // No reset here: the query layer still holds the response from the first load, so the second one is
    // answered with the generation from before the save. Rebuilding from that would put the notebook
    // back to how it looked before the edits autosave had already persisted.
    serveNotebooks();
    const manager = new NotebookPageStateManager({ isLoading: false });

    await manager.loadNotebook('nb-1');
    const first = manager.state.scene?.state.key;
    manager.state.scene?.autosave.setState({ savedGeneration: 2 });

    await manager.loadNotebook('nb-1');

    expect(manager.state.scene?.state.key).toBe(first);
  });

  it('rebuilds the scene after removeSceneCache, even at an unchanged generation', async () => {
    serveNotebooks();
    const manager = new NotebookPageStateManager({ isLoading: false });

    await manager.loadNotebook('nb-1');
    const first = manager.state.scene?.state.key;
    manager.removeSceneCache('nb-1');
    await manager.loadNotebook('nb-1');

    expect(manager.state.scene).toBeInstanceOf(NotebookScene);
    expect(manager.state.scene?.state.key).not.toBe(first);
  });

  it('rebuilds every notebook after clearSceneCache', async () => {
    serveNotebooks();
    const manager = new NotebookPageStateManager({ isLoading: false });

    await manager.loadNotebook('nb-1');
    const firstOne = manager.state.scene?.state.key;
    await manager.loadNotebook('nb-2');
    const firstTwo = manager.state.scene?.state.key;
    // Guards the handler: if both loads resolved to the same cache entry the test below would pass
    // trivially without ever proving two entries were cleared.
    expect(firstTwo).not.toBe(firstOne);

    manager.clearSceneCache();

    await manager.loadNotebook('nb-1');
    expect(manager.state.scene?.state.key).not.toBe(firstOne);
    await manager.loadNotebook('nb-2');
    expect(manager.state.scene?.state.key).not.toBe(firstTwo);
  });

  it('ignores removeSceneCache for an unknown uid and leaves other entries cached', async () => {
    serveNotebooks();
    const manager = new NotebookPageStateManager({ isLoading: false });

    await manager.loadNotebook('nb-1');
    const first = manager.state.scene?.state.key;

    expect(() => manager.removeSceneCache('does-not-exist')).not.toThrow();

    await manager.loadNotebook('nb-1');
    expect(manager.state.scene?.state.key).toBe(first);
  });

  it('waits for the panel plugin metas before building the scene', async () => {
    serveNotebooks();
    let resolveMetas: () => void = () => {};
    mockGetPanelPluginMetasMap.mockReturnValueOnce(new Promise<void>((resolve) => (resolveMetas = resolve)));
    const manager = new NotebookPageStateManager({ isLoading: false });

    const loading = manager.loadNotebook('nb-1');
    await waitFor(() => expect(mockGetPanelPluginMetasMap).toHaveBeenCalled());

    expect(manager.state.scene).toBeUndefined();
    expect(manager.state.isLoading).toBe(true);

    resolveMetas();
    await loading;

    expect(manager.state.scene?.state.uid).toBe('nb-1');
    expect(manager.state.isLoading).toBe(false);
  });

  // `await` does not cancel, so a load started for an earlier uid still resumes. If it wrote its
  // scene the page would end up on B's URL showing A, and stay there — nothing fires afterwards.
  // The slow/fast split reproduces the ordering inversion an RTK cache hit causes in practice.
  it('ignores a superseded load so fast navigation cannot show the previous notebook', async () => {
    serveNotebooksHoldingSlowOne();
    const manager = new NotebookPageStateManager({ isLoading: false });

    const slow = manager.loadNotebook('nb-slow');
    const fast = manager.loadNotebook('nb-fast');
    await Promise.all([fast, slow]);

    expect(manager.state.scene?.state.uid).toBe('nb-fast');
    expect(manager.state.loadError).toBeUndefined();
  });

  it('ignores a superseded failure so a stale error cannot replace a loaded notebook', async () => {
    server.use(
      notebookHandler(async (name) => {
        if (name === 'nb-slow') {
          await delay(SLOW_RESPONSE_MS);
          return HttpResponse.json({ message: 'gone' }, { status: 404 });
        }
        return HttpResponse.json(notebookResource(name));
      })
    );
    const manager = new NotebookPageStateManager({ isLoading: false });

    const slow = manager.loadNotebook('nb-slow');
    const fast = manager.loadNotebook('nb-fast');
    await Promise.all([fast, slow]);

    expect(manager.state.loadError).toBeUndefined();
    expect(manager.state.scene?.state.uid).toBe('nb-fast');
  });

  describe('the time range of a cached notebook', () => {
    /** Reads the notebook once and closes it, which is what gives autosave a range to go back to. */
    function readAndClose(scene: NotebookScene) {
      scene.activate()();
    }

    it("puts the notebook's own range back when a reader's range is still on the cached scene", async () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.loadNotebook('nb-1');
      const scene = manager.state.scene!;
      readAndClose(scene);
      scene.state.$timeRange.setState({ from: 'now-1h', to: 'now' });
      manager.clearState();

      await manager.loadNotebook('nb-1');

      expect(manager.state.scene?.state.key).toBe(scene.state.key);
      expect(manager.state.scene?.state.$timeRange.state.from).toBe('now-6h');
    });

    // An embed can hold the same notebook open while the route reloads it, and the scene is shared.
    // Resetting would move the range under someone still reading it.
    it('leaves the range alone while the notebook is open somewhere else', async () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.loadNotebook('nb-1');
      const scene = manager.state.scene!;
      const release = scene.activate();

      try {
        scene.state.$timeRange.setState({ from: 'now-1h', to: 'now' });
        await manager.loadNotebook('nb-1');

        expect(manager.state.scene?.state.$timeRange.state.from).toBe('now-1h');
      } finally {
        release();
      }
    });
  });

  describe('cell ids on load', () => {
    const ID = '00000000-0000-4000-8000-0000000000a0';

    /** The notebook as the server stores it after a write: the same content, an id on its cell, a newer revision. */
    function withId(notebook: Resource<NotebookSpec>): Resource<NotebookSpec> {
      return {
        ...notebook,
        metadata: { ...notebook.metadata, resourceVersion: '2', generation: 2 },
        spec: {
          ...notebook.spec,
          layout: {
            ...notebook.spec.layout,
            spec: {
              cells: notebook.spec.layout.spec.cells.map((item) => ({ ...item, spec: { ...item.spec, id: ID } })),
            },
          },
        },
      };
    }

    let written: Array<{ name: string; body: Resource<NotebookSpec> }> = [];

    /** Serves the id-less notebook, and answers a PUT the way the server would. */
    function serveIdlessNotebook(put?: () => Response) {
      written = [];
      server.use(
        notebookHandler((name) => HttpResponse.json(notebookResource(name))),
        http.put(NOTEBOOK_URL, async ({ params, request }) => {
          const body = (await request.json()) as Resource<NotebookSpec>;
          written.push({ name: String(params.name), body });
          return put ? put() : HttpResponse.json(withId(body));
        })
      );
    }

    beforeEach(() => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    });

    afterEach(() => {
      jest.restoreAllMocks();
    });

    it('writes a notebook without ids back as fetched, and builds the scene from what the server stored', async () => {
      serveIdlessNotebook();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.loadNotebook('nb-1');

      expect(written).toHaveLength(1);
      expect(written[0].body.metadata.resourceVersion).toBe('1');
      expect(written[0].body.spec.title).toBe('My notebook');
      const scene = manager.state.scene;
      expect(scene?.state.body.state.cells[0].state.id).toBe(ID);
      expect(scene?.autosave.state.savedResourceVersion).toBe('2');
      expect(scene?.autosave.state.savedGeneration).toBe(2);
    });

    /** A notebook with one cell per entry, each with the id given, or none. */
    function notebookWithCellIds(...ids: Array<string | undefined>): Resource<NotebookSpec> {
      const notebook = notebookResource();
      const names = ids.map((_, index) => `md${index + 1}`);
      return {
        ...notebook,
        spec: {
          ...notebook.spec,
          elements: Object.fromEntries(
            names.map((name) => [name, { kind: 'Cell', spec: { content: { kind: 'Markdown', spec: { text: name } } } }])
          ),
          layout: {
            kind: 'NotebookLayout',
            spec: {
              cells: names.map((name, index) => ({
                kind: 'NotebookLayoutItem',
                spec: { element: { kind: 'ElementReference', name }, source: 'user', id: ids[index] },
              })),
            },
          },
        },
      };
    }

    function serveNotebookWithCellIds(...ids: Array<string | undefined>) {
      written = [];
      server.use(
        notebookHandler(() => HttpResponse.json(notebookWithCellIds(...ids))),
        http.put(NOTEBOOK_URL, async ({ params, request }) => {
          const body = (await request.json()) as Resource<NotebookSpec>;
          written.push({ name: String(params.name), body });
          return HttpResponse.json(body);
        })
      );
    }

    it('does not write a notebook whose cells all have ids, and leaves each cell its own', async () => {
      const ids = [
        '00000000-0000-4000-8000-0000000000a1',
        '00000000-0000-4000-8000-0000000000a2',
        '00000000-0000-4000-8000-0000000000a3',
      ];
      serveNotebookWithCellIds(...ids);
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.loadNotebook('nb-1');

      expect(written).toEqual([]);
      expect(manager.state.scene?.state.body.state.cells.map((cell) => cell.state.id)).toEqual(ids);
    });

    // The reason the check is "every cell has an id" and not "some cell has one": a notebook can be left
    // half done, for example by a cell an older client added after the ids were assigned.
    it('writes a notebook in which only some cells have ids', async () => {
      serveNotebookWithCellIds(
        '00000000-0000-4000-8000-0000000000a1',
        undefined,
        '00000000-0000-4000-8000-0000000000a3'
      );
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.loadNotebook('nb-1');

      expect(written).toHaveLength(1);
      expect(written[0].body.spec.layout.spec.cells.map((cell) => cell.spec.id)).toEqual([
        '00000000-0000-4000-8000-0000000000a1',
        undefined,
        '00000000-0000-4000-8000-0000000000a3',
      ]);
    });

    it('does not write for someone who cannot write', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);
      serveIdlessNotebook();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.loadNotebook('nb-1');

      expect(written).toEqual([]);
      expect(manager.state.scene?.state.body.state.cells[0].state.id).toBeUndefined();
    });

    it('does not write when the page only looks at the notebook, as the PDF render does', async () => {
      serveIdlessNotebook();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.loadNotebook('nb-1', undefined, { readOnly: true });

      expect(written).toEqual([]);
      expect(manager.state.scene).toBeInstanceOf(NotebookScene);
    });

    it('opens the notebook as fetched, without an error, when someone saved it first', async () => {
      serveIdlessNotebook(() => HttpResponse.json({ message: 'the object has been modified' }, { status: 409 }));
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.loadNotebook('nb-1');

      expect(manager.state.loadError).toBeUndefined();
      expect(manager.state.scene?.state.body.state.cells[0].state.id).toBeUndefined();
      expect(manager.state.scene?.autosave.state.savedResourceVersion).toBe('1');
    });

    // The route and an embed each have their own manager, and both can be loading the same notebook.
    it('keeps one scene when two loads of the same notebook are in flight, however the second write ends', async () => {
      let puts = 0;
      written = [];
      server.use(
        notebookHandler((name) => HttpResponse.json(notebookResource(name))),
        http.put(NOTEBOOK_URL, async ({ request }) => {
          // Read the count before awaiting: both PUTs can be in flight at once, so `puts` may move during the await.
          const put = ++puts;
          const body = (await request.json()) as Resource<NotebookSpec>;
          // The second write is a conflict, as it would be at the server: the first already moved the revision.
          return put === 1
            ? HttpResponse.json(withId(body))
            : HttpResponse.json({ message: 'the object has been modified' }, { status: 409 });
        })
      );
      const route = new NotebookPageStateManager({ isLoading: false });
      const embed = new NotebookPageStateManager({ isLoading: false });

      await Promise.all([route.loadNotebook('nb-1'), embed.loadNotebook('nb-1')]);

      expect(route.state.scene).toBe(embed.state.scene);
      expect(route.state.scene?.state.body.state.cells[0].state.id).toBe(ID);
    });

    it('does not write again when the scene is reused from the cache', async () => {
      serveIdlessNotebook();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.loadNotebook('nb-1');
      await manager.loadNotebook('nb-1');

      expect(written).toHaveLength(1);
    });
  });

  describe('loaded event', () => {
    it('fires once on a fresh load, reporting it was not cached', async () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.loadNotebook('nb-1');

      expect(jest.mocked(NotebookAnalytics.loaded)).toHaveBeenCalledTimes(1);
      expect(jest.mocked(NotebookAnalytics.loaded)).toHaveBeenCalledWith(expect.anything(), false, false, 'direct');
    });

    it('fires again on a second navigation to a cached scene, reporting it was cached', async () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.loadNotebook('nb-1');
      await manager.loadNotebook('nb-1');

      expect(jest.mocked(NotebookAnalytics.loaded)).toHaveBeenCalledTimes(2);
      expect(jest.mocked(NotebookAnalytics.loaded)).toHaveBeenNthCalledWith(
        2,
        expect.anything(),
        true,
        false,
        'direct'
      );
    });

    it('does not fire when a blank notebook adopts its own uid instead of being fetched', async () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.newNotebook();
      const blank = manager.state.scene!;
      blank.setState({ uid: 'nb-new' });

      await manager.loadNotebook('nb-new');

      expect(jest.mocked(NotebookAnalytics.loaded)).not.toHaveBeenCalled();
    });

    it('fires only for the load that wins a superseded race', async () => {
      serveNotebooksHoldingSlowOne();
      const manager = new NotebookPageStateManager({ isLoading: false });

      const slow = manager.loadNotebook('nb-slow');
      const fast = manager.loadNotebook('nb-fast');
      await Promise.all([fast, slow]);

      expect(jest.mocked(NotebookAnalytics.loaded)).toHaveBeenCalledTimes(1);
      expect(manager.state.scene?.state.uid).toBe('nb-fast');
    });
  });

  describe('newNotebook', () => {
    /** Nobody is asked for a name, so the notebook arrives named after the moment it was made. */
    const TITLE_PATTERN = /^Notebook \d{4}-\d{2}-\d{2} \d{2}:\d{2}$/;

    it.each([NOTEBOOK_ENTRY_POINT.QUICK_ADD, NOTEBOOK_ENTRY_POINT.COMMAND_PALETTE])(
      'preserves the %s entry point when the blank scene finishes loading',
      async (source) => {
        const setEntryPoint = jest.spyOn(NotebookAutosave.prototype, 'setEntryPoint');
        const manager = new NotebookPageStateManager({ isLoading: false });

        await manager.newNotebook(source);

        expect(manager.state.isLoading).toBe(false);
        expect(setEntryPoint).toHaveBeenCalledTimes(1);
        expect(setEntryPoint).toHaveBeenCalledWith(source);
        setEntryPoint.mockRestore();
      }
    );

    it('builds an empty notebook with no resource behind it and nothing fetched', async () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.newNotebook();

      expect(manager.state.scene?.state.uid).toBeUndefined();
      expect(manager.state.scene?.state.title).toMatch(TITLE_PATTERN);
      expect(manager.state.scene?.state.body.state.cells).toEqual([]);
      expect(manager.state.isLoading).toBe(false);
      expect(manager.state.loadError).toBeUndefined();
      expect(requested).toEqual([]);
    });

    // The reason for naming them at all: autosave creates these without asking for a name, so
    // notebooks made at different times have to be tellable apart in the list. The clock is stubbed
    // through Date.now rather than with fake timers, which msw's delayed handlers would hang on.
    it('names each new notebook after the time it was created', async () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });
      const now = jest.spyOn(Date, 'now');

      now.mockReturnValue(new Date('2026-07-01T09:15:00Z').getTime());
      await manager.newNotebook();
      const first = manager.state.scene?.state.title;
      now.mockReturnValue(new Date('2026-07-01T11:42:00Z').getTime());
      await manager.newNotebook();
      const second = manager.state.scene?.state.title;

      now.mockRestore();

      expect(first).toMatch(TITLE_PATTERN);
      expect(second).toMatch(TITLE_PATTERN);
      expect(second).not.toBe(first);
    });

    // The scene cache is keyed by uid and a blank notebook has none, so caching it would mean every
    // blank page after the first reopened whatever the previous one was left holding.
    it('does not keep the blank notebook, so a second one starts empty again', async () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.newNotebook();
      const first = manager.state.scene;
      await manager.newNotebook();

      expect(manager.state.scene).not.toBe(first);
    });

    // Clicking New notebook while a notebook is still loading. `await` does not cancel, so without
    // the sequence bump the load would resolve on top of the blank page the user is now looking at.
    it('is not replaced by a load that was already in flight', async () => {
      serveNotebooksHoldingSlowOne();
      const manager = new NotebookPageStateManager({ isLoading: false });

      const slow = manager.loadNotebook('nb-slow');
      await manager.newNotebook();
      await slow;

      expect(manager.state.scene?.state.uid).toBeUndefined();
      expect(manager.state.loadError).toBeUndefined();
    });

    // Leaving /notebooks/new before the panel metas resolve. The page's cleanup clears the state, and
    // without the sequence check the blank notebook lands on whatever the page moved on to.
    it('does not put the blank notebook back after the page has moved on', async () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });

      const blank = manager.newNotebook();
      manager.clearState();
      await blank;

      expect(manager.state.scene).toBeUndefined();
    });

    it('reports the page as loading while the panel metas are still in flight', () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });

      manager.newNotebook();

      expect(manager.state.isLoading).toBe(true);
    });
  });

  /**
   * Once a blank notebook's first save creates it, the page navigates to the real url and loads that uid.
   * The scene being typed into has to survive that, or the caret and the undo history go with it.
   */
  describe('the blank notebook once it has been created', () => {
    it('takes up the scene already on screen instead of fetching it', async () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.newNotebook();
      const blank = manager.state.scene!;
      // What autosave does when the create comes back.
      blank.setState({ uid: 'nb-new' });

      await manager.loadNotebook('nb-new');

      expect(manager.state.scene?.state.key).toBe(blank.state.key);
      expect(requested).toEqual([]);
      expect(manager.state.isLoading).toBe(false);
      expect(manager.state.loadError).toBeUndefined();
    });

    it('caches it, so coming back to it later does not rebuild it either', async () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.newNotebook();
      const blank = manager.state.scene!;
      blank.setState({ uid: 'nb-new' });
      // Both of these are what a real create produces: the uid on the scene, and the generation the
      // response reported. Without the generation a later load cannot tell this scene from a stale one.
      blank.autosave.setState({ savedGeneration: 1 });
      await manager.loadNotebook('nb-new');

      manager.clearState();
      await manager.loadNotebook('nb-new');

      expect(manager.state.scene?.state.key).toBe(blank.state.key);
    });

    // Adoption returns before the cache is consulted: this is the same scene they are looking at, not
    // one being reopened, so their range stays.
    it('keeps the range set on it while it was blank', async () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.newNotebook();
      const blank = manager.state.scene!;
      blank.setState({ uid: 'nb-new' });
      blank.state.$timeRange.setState({ from: 'now-1h', to: 'now' });

      await manager.loadNotebook('nb-new');

      expect(manager.state.scene?.state.key).toBe(blank.state.key);
      expect(manager.state.scene?.state.$timeRange.state.from).toBe('now-1h');
    });

    // Only the notebook it actually became. Anything else is a real load.
    it('still fetches a different notebook while a blank one is held', async () => {
      serveNotebooks();
      const manager = new NotebookPageStateManager({ isLoading: false });

      await manager.newNotebook();
      const blank = manager.state.scene!;

      await manager.loadNotebook('nb-other');

      expect(manager.state.scene?.state.key).not.toBe(blank.state.key);
      expect(manager.state.scene?.state.uid).toBe('nb-other');
    });
  });

  // A response the query layer accepts but that carries no notebook. The manager throws its own
  // Error for it, which is a different shape from the API failure below.
  it('surfaces a response with no notebook in it as loadError instead of a scene', async () => {
    server.use(notebookHandler(() => HttpResponse.json(null)));
    const manager = new NotebookPageStateManager({ isLoading: false });

    await manager.loadNotebook('missing');

    expect(manager.state.scene).toBeUndefined();
    expect(manager.state.isLoading).toBe(false);
    expect(manager.state.loadError?.message).toBe('Notebook not found');
  });

  // A notebook whose delete has started is still served until its comments are cleaned up.
  it('treats a notebook being deleted as not found', async () => {
    server.use(
      notebookHandler((name) => {
        const notebook = notebookResource(name);
        return HttpResponse.json({
          ...notebook,
          metadata: { ...notebook.metadata, deletionTimestamp: '2026-12-16T10:00:00Z' },
        });
      })
    );
    const manager = new NotebookPageStateManager({ isLoading: false });

    await manager.loadNotebook('nb-1');

    expect(manager.state.scene).toBeUndefined();
    expect(manager.state.isLoading).toBe(false);
    expect(manager.state.loadError?.status).toBe(404);
  });

  // RTK rejects with { status, data } rather than an Error. Both fields have to survive: the status
  // drives the 404 not-found state and the body carries the backend message.
  it('preserves the HTTP status and backend message of an API failure', async () => {
    server.use(notebookHandler(() => HttpResponse.json({ message: 'notebook not found' }, { status: 404 })));
    const manager = new NotebookPageStateManager({ isLoading: false });

    await manager.loadNotebook('missing');

    expect(manager.state.scene).toBeUndefined();
    expect(manager.state.loadError).toEqual({
      status: 404,
      message: 'notebook not found',
      messageId: undefined,
    });
  });
});
