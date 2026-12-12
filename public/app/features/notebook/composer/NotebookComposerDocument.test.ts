import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils } from '@grafana/runtime';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { appEvents } from 'app/core/app_events';
import {
  getEffectiveExtensionSidebarPresentation,
  notifyExtensionSidebarClosed,
  resetExtensionSidebarPresentationForTests,
  setExtensionSidebarPresentation,
} from 'app/core/components/AppChrome/ExtensionSidebar/extensionSidebarLayout';
import { contextSrv } from 'app/core/services/context_srv';
import {
  clearPendingComposerEnterRequest,
  requestComposerEnter,
} from 'app/features/dashboard-scene/composer/composerEntryRequests';
import { createDeferred } from 'app/features/dashboard-scene/utils/test-utils';
import { composerApi } from 'app/features/plugins/components/restrictedGrafanaApis/composer/composerApi';
import { ShowConfirmModalEvent } from 'app/types/events';

import { NOTEBOOK_EDIT_SESSION_SOURCE } from '../analytics/types';
import {
  NotebookConflictError,
  notebookResourceFor,
  readNotebookResourceVersion,
  updateNotebook,
} from '../api/notebookResource';
import { NotebookMutationClient } from '../mutation-api/NotebookMutationClient';
import { codeCell, markdownCell, NOTEBOOKS_FLAG, notebookSpec } from '../mutation-api/test-utils';
import { needsConfirmBeforeLeaving } from '../scene/NotebookPrompt';
import { type NotebookScene } from '../scene/NotebookScene';
import { NotebookSceneUrlSync } from '../scene/NotebookSceneUrlSync';
import { transformNotebookSceneToSaveModel } from '../serialization/transformNotebookSceneToSaveModel';
import { transformNotebookToScene } from '../serialization/transformNotebookToScene';

import { enterNotebookComposer } from './NotebookComposerDocument';
import { canEnterNotebookComposer, setRouteNotebook } from './notebookComposerAccess';

// The Assistant's sidebar: the plugin that may float.
const sidebarPresentation = () => getEffectiveExtensionSidebarPresentation('grafana-assistant-app');

// Stub the notebook network requests while exercising the real scene and save path.
jest.mock('../api/notebookResource', () => ({
  ...jest.requireActual('../api/notebookResource'),
  updateNotebook: jest.fn(),
  createNotebook: jest.fn(),
  readNotebookResourceVersion: jest.fn(),
}));

setPluginImportUtils({
  importPanelPlugin: (id: string) => Promise.resolve(getPanelPlugin({ id }).useFieldConfig()),
  getPanelPluginFromCache: () => undefined,
});

const COMPOSER_FLAGS = { [NOTEBOOKS_FLAG]: true, 'grafana.notebookComposer': true };
const NOTEBOOK = { resource: 'notebook' as const, uid: 'nb-1' };
/** Past autosave's longest wait (15 s), so a save that was going to happen has happened. */
const PAST_AUTOSAVE_MS = 20_000;

let cleanups: Array<() => void> = [];

beforeEach(() => {
  setTestFlags(COMPOSER_FLAGS);
  jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  jest.mocked(updateNotebook).mockReset().mockResolvedValue({ generation: 2, resourceVersion: '2' });
  jest.mocked(readNotebookResourceVersion).mockReset().mockResolvedValue(undefined);
});

afterEach(() => {
  cleanups.splice(0).forEach((cleanup) => cleanup());
  jest.useRealTimers();
  jest.restoreAllMocks();
  resetExtensionSidebarPresentationForTests();
  setTestFlags({});
});

const deactivations = new Map<NotebookScene, () => void>();

/** An activated notebook, deactivated after the test unless the test already did (`leave`). */
function mounted(uid = 'nb-1'): NotebookScene {
  const scene = transformNotebookToScene(notebookResourceFor(uid, notebookSpec()));
  deactivations.set(scene, scene.activate());
  cleanups.push(() => leave(scene));
  return scene;
}

/** A notebook on its route, as NotebookScenePage registers it. */
function onRoute(scene = mounted()): NotebookScene {
  cleanups.push(setRouteNotebook(scene));
  return scene;
}

/** The page going away: the scene deactivates. */
function leave(scene: NotebookScene) {
  deactivations.get(scene)?.();
  deactivations.delete(scene);
}

const live = () => new AbortController().signal;

async function retitle(session: ReturnType<typeof enterNotebookComposer>, title: string) {
  const { spec, revision } = await session.readSpec();
  return session.applySpec({ ...spec, title }, { signal: live(), baseRevision: revision });
}

describe('entering Composer on a notebook', () => {
  it('is available on the notebook its route renders', () => {
    onRoute();
    expect(composerApi.canEnter(NOTEBOOK)).toEqual({ ok: true });
  });

  it('offers Select for cells and regions and keeps it active when another tool is requested', async () => {
    onRoute();
    const session = await composerApi.enter(NOTEBOOK, { presentation: 'none' });

    expect(session.tools).toEqual(['select']);
    session.setTool('remove');
    expect(session.tool).toBe('select');
  });

  it('is unsupported while its toggle is off, even with notebooks on', async () => {
    onRoute();
    setTestFlags({ [NOTEBOOKS_FLAG]: true });
    expect(composerApi.canEnter(NOTEBOOK)).toEqual({ ok: false, reason: 'unsupported' });
    await expect(composerApi.enter(NOTEBOOK, { presentation: 'none' })).rejects.toThrow('unsupported');
  });

  it('needs notebooks:write', async () => {
    const scene = onRoute();
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);
    expect(composerApi.canEnter(NOTEBOOK)).toEqual({ ok: false, reason: 'no_permission' });
    await expect(composerApi.enter(NOTEBOOK, { presentation: 'none' })).rejects.toThrow('no_permission');
    expect(scene.state.isComposing).toBeFalsy();
  });

  it('is unsupported for a notebook drawn somewhere other than its route, such as the Assistant canvas', async () => {
    const scene = mounted();
    expect(composerApi.canEnter(NOTEBOOK)).toEqual({ ok: false, reason: 'unsupported' });
    await expect(composerApi.enter(NOTEBOOK, { presentation: 'none' })).rejects.toThrow('unsupported');
    expect(() => enterNotebookComposer(scene)).toThrow('unsupported');
  });

  it('is unsupported for a notebook that does not exist yet, and while Composer is already open', () => {
    const scene = onRoute(mounted(''));
    // `/notebooks/new` before its first save: there is nothing to save Composer's edits to yet.
    expect(canEnterNotebookComposer(scene, { onRoute: true })).toEqual({ ok: false, reason: 'unsupported' });
    expect(() => enterNotebookComposer(scene)).toThrow('unsupported');

    const saved = onRoute();
    enterNotebookComposer(saved);
    expect(composerApi.canEnter(NOTEBOOK)).toEqual({ ok: false, reason: 'unsupported' });
    expect(scene.state.isComposing).toBeFalsy();
  });

  it('finds no document for a notebook that is not mounted', () => {
    onRoute();
    expect(composerApi.canEnter({ resource: 'notebook', uid: 'elsewhere' })).toEqual({
      ok: false,
      reason: 'no_document',
    });
  });

  it('enters through the API, leaving edit mode first and hiding its chrome', async () => {
    const scene = onRoute();
    scene.onEnterEditMode();
    expect(scene.state.isEditing).toBe(true);

    const session = await composerApi.enter(NOTEBOOK, { presentation: 'none' });

    expect(session.target).toEqual(NOTEBOOK);
    expect(scene.state.isComposing).toBe(true);
    expect(scene.state.isEditing).toBe(false);
    expect(scene.state.body.state.isEditing).toBe(false);
    expect(scene.getComposerSession()).toBe(session);
  });
});

// grafana.extensionSidebarFloating is off here: a sidebar the switch opened floats without it.
describe('the extension sidebar', () => {
  it('keeps floating a sidebar the switch opened floating, and goes back to docked when the session ends', async () => {
    const stopListening = composerApi.onEnterRequested(() => {}, { resources: ['notebook'] });
    cleanups.push(stopListening, clearPendingComposerEnterRequest);
    const scene = onRoute();
    requestComposerEnter(NOTEBOOK, { float: true });
    const session = await composerApi.enter(NOTEBOOK);
    expect(sidebarPresentation()).toBe('floating');

    session.exit();

    expect(scene.state.isComposing).toBe(false);
    expect(sidebarPresentation()).toBe('docked');
  });

  it('keeps an open docked sidebar docked for the session', async () => {
    const scene = onRoute();
    const session = await composerApi.enter(NOTEBOOK);
    expect(sidebarPresentation()).toBe('docked');

    session.exit();

    expect(scene.state.isComposing).toBe(false);
    expect(sidebarPresentation()).toBe('docked');
  });

  it('keeps the notebook session open, and writing, when the user docks it', async () => {
    const scene = onRoute();
    const session = await composerApi.enter(NOTEBOOK);

    setExtensionSidebarPresentation('docked');

    expect(session.signal.aborted).toBe(false);
    expect(scene.state.isComposing).toBe(true);
    expect(sidebarPresentation()).toBe('docked');
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the notebook session the API entered
    await expect(retitle(session as ReturnType<typeof enterNotebookComposer>, 'Docked')).resolves.toMatchObject({
      status: 'applied',
    });
    expect(scene.state.title).toBe('Docked');

    session.exit();
    expect(sidebarPresentation()).toBe('docked');
  });

  it("brings back the user's floating layout after a session they did not re-lay out", async () => {
    setTestFlags({ ...COMPOSER_FLAGS, 'grafana.extensionSidebarFloating': true });
    setExtensionSidebarPresentation('floating');
    onRoute();
    const session = await composerApi.enter(NOTEBOOK);

    session.exit();

    expect(sidebarPresentation()).toBe('floating');
  });

  it("keeps the user's mid-session dock after the notebook session ends", async () => {
    setTestFlags({ ...COMPOSER_FLAGS, 'grafana.extensionSidebarFloating': true });
    setExtensionSidebarPresentation('floating');
    onRoute();
    const session = await composerApi.enter(NOTEBOOK);
    setExtensionSidebarPresentation('docked');

    session.exit();

    expect(sidebarPresentation()).toBe('docked');
  });

  it('ends the notebook session when the sidebar closes', async () => {
    const scene = onRoute();
    const session = await composerApi.enter(NOTEBOOK);

    notifyExtensionSidebarClosed();

    expect(session.signal.aborted).toBe(true);
    expect(scene.state.isComposing).toBe(false);
  });

  it('goes back to docked when the notebook page goes away mid-session', async () => {
    const scene = onRoute();
    await composerApi.enter(NOTEBOOK);

    leave(scene);

    expect(sidebarPresentation()).toBe('docked');
  });
});

describe('writing', () => {
  it('saves Pointer edits and Assistant edits together on exit with shared Undo and Redo', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    const urlSync = new NotebookSceneUrlSync(scene);
    const body = scene.state.body;
    const cell = body.contentCells()[0];
    const name = cell.state.elementName;

    scene.setComposerEditing(true);
    session.setPointerEditing?.(true);
    expect(urlSync.getUrlState().edit).toBeUndefined();
    body.setCellContent(cell, { kind: 'Markdown', spec: { text: 'Manual note' } });
    session.setPointerEditing?.(false);
    expect(scene.getComposerSession()).toBe(session);
    await expect(retitle(session, 'Assistant title')).resolves.toMatchObject({ status: 'applied' });

    session.setPointerEditing?.(true);
    scene.editHistory.undo();
    scene.editHistory.undo();
    expect(scene.state.title).not.toBe('Assistant title');
    expect(scene.state.body.contentCells()[0].state.content).not.toMatchObject({ spec: { text: 'Manual note' } });
    scene.editHistory.redo();
    scene.editHistory.redo();
    scene.state.$timeRange.setState({ from: 'now-3h' });
    expect(updateNotebook).not.toHaveBeenCalled();

    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    expect(jest.mocked(updateNotebook).mock.calls[0][1]).toMatchObject({
      title: 'Assistant title',
      timeSettings: { from: 'now-3h' },
      elements: { [name]: { spec: { content: { spec: { text: 'Manual note' } } } } },
    });
    expect(scene.state.isEditing).toBe(true);
  });

  it('refuses an Assistant write when the user kept typing after the snapshot', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    scene.setComposerEditing(true);
    session.setPointerEditing?.(true);
    const body = scene.state.body;
    const cell = body.contentCells()[0];
    body.setCellContent(cell, { kind: 'Markdown', spec: { text: 'Manual' } });
    const { spec, revision } = await session.readSpec();

    body.setCellContent(cell, { kind: 'Markdown', spec: { text: 'Manual edit' } });

    await expect(session.applySpec(spec, { signal: live(), baseRevision: revision })).resolves.toMatchObject({
      status: 'stale',
    });
    expect(cell.state.content).toMatchObject({ spec: { text: 'Manual edit' } });
  });

  it('switches a Viewing notebook to Editing after the first write and keeps the mode through Undo and Redo', async () => {
    const scene = onRoute();
    const original = scene.state.title;
    const session = enterNotebookComposer(scene);

    await expect(retitle(session, 'First')).resolves.toMatchObject({ status: 'applied' });
    expect(scene.state.composerEditing).toBe(true);
    expect(scene.state.isEditing).toBeFalsy();
    expect(scene.getComposerSession()).toBe(session);

    session.setPointerEditing?.(true);
    expect(scene.state.isEditing).toBe(true);
    await expect(retitle(session, 'Second')).resolves.toMatchObject({ status: 'applied' });
    expect(scene.editHistory.undo()).toBe(true);
    expect(scene.state.title).toBe('First');
    expect(scene.editHistory.undo()).toBe(true);
    expect(scene.state.title).toBe(original);
    expect(scene.state.composerEditing).toBe(true);
    expect(scene.state.isEditing).toBe(true);

    expect(scene.editHistory.redo()).toBe(true);
    expect(scene.editHistory.redo()).toBe(true);
    expect(scene.state.title).toBe('Second');
    expect(updateNotebook).not.toHaveBeenCalled();

    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    expect(updateNotebook).toHaveBeenCalledWith('nb-1', expect.objectContaining({ title: 'Second' }), undefined);
    expect(scene.state.isEditing).toBe(true);
  });

  it('honors a return to Viewing for the rest of the session', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    session.setPointerEditing?.(true);
    await retitle(session, 'First');
    expect(scene.state.isEditing).toBe(true);

    scene.setComposerEditing(false);
    await retitle(session, 'Second');
    expect(scene.state.composerEditing).toBe(false);
    expect(scene.state.isEditing).toBe(false);
    expect(scene.editHistory.undo()).toBe(true);
    expect(scene.editHistory.redo()).toBe(true);
    expect(scene.state.composerEditing).toBe(false);

    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(scene.state.isEditing).toBe(false);

    const nextSession = enterNotebookComposer(scene);
    await retitle(nextSession, 'Third');
    expect(scene.state.composerEditing).toBe(true);
  });

  it('honors a switch to Viewing before the first write when selection started in Editing', async () => {
    const scene = onRoute();
    scene.onEnterEditMode();
    const session = enterNotebookComposer(scene);
    scene.setComposerEditing(false);

    await expect(retitle(session, 'Assistant title')).resolves.toMatchObject({ status: 'applied' });
    session.setPointerEditing?.(true);

    expect(scene.state.composerEditing).toBe(false);
    expect(scene.state.isEditing).toBe(false);
  });

  it('refuses a write prepared against an older revision of the edit history, changing nothing', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    const applied = await retitle(session, 'Assistant');
    const { spec } = await session.readSpec();
    const revision = applied.status === 'applied' ? applied.revision : -1;

    // A native undo is a change to the document Assistant has not read.
    scene.editHistory.undo();
    const original = scene.state.title;
    const stale = await session.applySpec(
      { ...spec, title: 'From an old read' },
      { signal: live(), baseRevision: revision }
    );

    expect(stale).toMatchObject({ status: 'stale' });
    expect(scene.state.title).toBe(original);
    await expect(session.readSpec()).resolves.toMatchObject({ revision: revision + 1 });
  });

  it('does not count state changes outside the edit history, such as a time range or a query refresh', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    const { spec, revision } = await session.readSpec();

    scene.state.$timeRange.setState({ from: 'now-1h' });
    scene.forceRender();

    await expect(
      session.applySpec({ ...spec, title: 'Still current' }, { signal: live(), baseRevision: revision })
    ).resolves.toMatchObject({ status: 'applied' });
  });

  it('gates after the async prepare: a write whose session ended meanwhile changes nothing', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    const { spec, revision } = await session.readSpec();

    const pending = session.applySpec({ ...spec, title: 'Too late' }, { signal: live(), baseRevision: revision });
    session.exit();

    await expect(pending).resolves.toMatchObject({ status: 'closed' });
    expect(scene.state.title).not.toBe('Too late');
  });

  it('refuses an aborted request and an invalid spec', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    const { spec, revision } = await session.readSpec();
    const controller = new AbortController();
    controller.abort();

    await expect(
      session.applySpec({ ...spec, title: 'Stopped' }, { signal: controller.signal, baseRevision: revision })
    ).resolves.toMatchObject({ status: 'aborted' });
    await expect(
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- deliberately not a spec
      session.applySpec({ title: 3 } as unknown as typeof spec, { signal: live(), baseRevision: revision })
    ).resolves.toMatchObject({ status: 'invalid' });
    expect(scene.state.composerEditing).toBe(false);
    expect(scene.editHistory.undo()).toBe(false);
  });

  it('keeps the mutation API from writing around the session', async () => {
    const scene = onRoute();
    enterNotebookComposer(scene);
    const spec = { ...transformNotebookSceneToSaveModel(scene), title: 'Around Composer' };

    const result = await new NotebookMutationClient(scene).execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec } });

    expect(result.success).toBe(false);
    expect(scene.state.title).not.toBe('Around Composer');
    expect(scene.state.isEditing).toBeFalsy();
  });

  it('reads the revision a second Composer edit was based on when the viewed time range differs', async () => {
    const scene = onRoute();
    const client = new NotebookMutationClient(scene);
    const session = enterNotebookComposer(scene);
    scene.state.$timeRange.setState({ from: 'now-1h' });
    const { spec, revision } = await session.readSpec();
    const intro = markdownCell('## Incident handoff');
    const first = await session.applySpec(
      { ...spec, elements: { ...spec.elements, intro } },
      { signal: live(), baseRevision: revision }
    );
    if (first.status !== 'applied') {
      throw new Error(`Expected first Composer edit to apply, got ${first.status}`);
    }

    expect(scene.state.$timeRange.state.from).toBe('now-1h');
    expect(first.appliedSpec.timeSettings.from).toBe('now-6h');
    // Assistant checks the last applied spec against this command before sending the next edit.
    const current = await client.execute({ type: 'GET_NOTEBOOK_SPEC', payload: {} });
    expect(current.success).toBe(true);
    expect(current.data).toEqual({ spec: first.appliedSpec });

    const query = codeCell('rate(http_requests_total[5m])');
    const second = await session.applySpec(
      { ...first.appliedSpec, elements: { ...first.appliedSpec.elements, query } },
      { signal: live(), baseRevision: first.revision }
    );
    expect(second).toMatchObject({ status: 'applied', appliedSpec: { elements: { intro, query } } });
  });

  it('rejects a mutation that was awaiting the server when Composer opened', async () => {
    const scene = onRoute();
    scene.autosave.setState({ savedResourceVersion: '1' });
    const conflictCheckStarted = createDeferred<void>();
    const serverVersion = createDeferred<string>();
    jest.mocked(readNotebookResourceVersion).mockImplementationOnce(() => {
      conflictCheckStarted.resolve();
      return serverVersion.promise;
    });

    const mutation = new NotebookMutationClient(scene).execute({
      type: 'APPLY_NOTEBOOK_SPEC',
      payload: { spec: notebookSpec({ title: 'Earlier mutation' }) },
    });
    await conflictCheckStarted.promise;
    const session = enterNotebookComposer(scene);
    await retitle(session, 'Composer edit');
    serverVersion.resolve('1');

    await expect(mutation).resolves.toEqual({
      success: false,
      error: 'Composer is open on this notebook. Edit it through the Composer session.',
      changes: [],
    });
    expect(scene.getComposerSession()).toBe(session);
    expect(scene.state.title).toBe('Composer edit');
    expect(updateNotebook).not.toHaveBeenCalled();

    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    expect(updateNotebook).toHaveBeenCalledWith('nb-1', expect.objectContaining({ title: 'Composer edit' }), '1');
  });
});

describe('saving', () => {
  it('holds every save back during the session and saves exactly once on exit', async () => {
    jest.useFakeTimers();
    const scene = onRoute();
    const session = enterNotebookComposer(scene);

    await retitle(session, 'One');
    await retitle(session, 'Two');
    jest.advanceTimersByTime(PAST_AUTOSAVE_MS);
    await Promise.resolve();

    expect(updateNotebook).not.toHaveBeenCalled();
    expect(scene.autosave.state.status).toBe('pending');

    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    await expect(session.closed).resolves.toEqual({ save: { status: 'saved' } });
    jest.advanceTimersByTime(PAST_AUTOSAVE_MS);

    expect(updateNotebook).toHaveBeenCalledTimes(1);
    expect(jest.mocked(updateNotebook).mock.calls[0][1]).toMatchObject({ title: 'Two' });
    expect(scene.state.isComposing).toBe(false);
  });

  it('stays in Viewing with nothing to save after a read-only request', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    await session.readSpec();
    session.setPointerEditing?.(true);
    expect(scene.state.composerEditing).toBe(false);
    expect(scene.state.isEditing).toBeFalsy();

    await expect(session.exit()).resolves.toEqual({ save: { status: 'unchanged' } });
    expect(updateNotebook).not.toHaveBeenCalled();
  });

  it('keeps the current range, history and Viewing after a no-op based on the saved range', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    const { spec, revision } = await session.readSpec();
    scene.state.$timeRange.setState({ from: 'now-1h' });

    await expect(session.applySpec(spec, { signal: live(), baseRevision: revision })).resolves.toMatchObject({
      status: 'applied',
      revision,
    });
    expect(scene.state.composerEditing).toBe(false);
    expect(scene.state.$timeRange.state.from).toBe('now-1h');
    expect(scene.editHistory.undo()).toBe(false);

    await expect(session.exit()).resolves.toEqual({ save: { status: 'unchanged' } });
    expect(updateNotebook).not.toHaveBeenCalled();
  });

  it('reports no save when the user undoes the only Composer edit before leaving', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);

    await retitle(session, 'Temporary title');
    scene.editHistory.undo();

    await expect(session.exit()).resolves.toEqual({ save: { status: 'unchanged' } });
    expect(updateNotebook).not.toHaveBeenCalled();
  });

  it.each(['freshly loaded', 'previously saved'])(
    'keeps a view-only time range out of an edit after a no-op Composer apply on a %s notebook',
    async (state) => {
      const scene = onRoute();
      if (state === 'previously saved') {
        const firstSession = enterNotebookComposer(scene);
        await retitle(firstSession, 'First saved edit');
        await expect(firstSession.exit()).resolves.toEqual({ save: { status: 'saved' } });
        scene.onExitEditMode();
        jest.mocked(updateNotebook).mockClear();
      }

      const session = enterNotebookComposer(scene);
      const { spec, revision } = await session.readSpec();
      await expect(session.applySpec(spec, { signal: live(), baseRevision: revision })).resolves.toMatchObject({
        status: 'applied',
        revision,
      });
      expect(scene.state.composerEditing).toBe(false);
      scene.state.$timeRange.setState({ from: 'now-1h' });

      scene.onEnterEditMode();
      await expect(session.closed).resolves.toEqual({ save: { status: 'unchanged' } });
      scene.onTitleChange('Edited title');
      await scene.autosave.awaitPendingSave();

      expect(updateNotebook).toHaveBeenCalledTimes(1);
      expect(jest.mocked(updateNotebook).mock.calls[0][1]).toMatchObject({
        title: 'Edited title',
        timeSettings: { from: 'now-6h' },
      });
    }
  );

  it('keeps the reader’s viewport without saving it when Assistant changes only the title', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    scene.state.$timeRange.setState({ from: 'now-1h' });

    const { spec, revision } = await session.readSpec();
    expect(spec.timeSettings.from).toBe('now-6h');
    await expect(
      session.applySpec({ ...spec, title: 'Assistant title' }, { signal: live(), baseRevision: revision })
    ).resolves.toMatchObject({ status: 'applied', appliedSpec: { timeSettings: { from: 'now-6h' } } });
    expect(scene.state.$timeRange.state.from).toBe('now-1h');

    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    expect(updateNotebook).toHaveBeenCalledWith(
      'nb-1',
      expect.objectContaining({ title: 'Assistant title', timeSettings: expect.objectContaining({ from: 'now-6h' }) }),
      undefined
    );
  });

  it('excludes later Viewing changes to a panel look and cell range from the Assistant save', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    const { spec, revision } = await session.readSpec();
    const initial = spec.elements['latency-panel'];
    if (initial.kind !== 'Panel') {
      throw new Error('Expected the fixture to contain a panel');
    }
    initial.spec.vizConfig.spec.fieldConfig.defaults.unit = 'bytes';
    initial.spec.data.spec.queryOptions.timeFrom = '2h';
    await expect(session.applySpec(spec, { signal: live(), baseRevision: revision })).resolves.toMatchObject({
      status: 'applied',
    });
    scene.setComposerEditing(false);
    const cell = scene.state.body.contentCells()[1];
    const panel = cell.state.body!;

    panel.setState({ fieldConfig: { ...panel.state.fieldConfig, defaults: { unit: 'seconds' } } });
    scene.state.body.setCellTimeRange(cell, { from: 'now-24h', to: 'now' });
    expect(cell.state.$timeRange?.state.from).toBe('now-24h');

    const current = await session.readSpec();
    const currentPanel = current.spec.elements['latency-panel'];
    if (currentPanel.kind !== 'Panel') {
      throw new Error('Expected a panel in the Assistant snapshot');
    }
    expect(currentPanel.spec.data.spec.queryOptions).not.toHaveProperty('timeTo');
    await expect(
      session.applySpec(current.spec, { signal: live(), baseRevision: current.revision })
    ).resolves.toMatchObject({ status: 'applied', revision: current.revision });

    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    const element = jest.mocked(updateNotebook).mock.calls[0][1].elements['latency-panel'];
    if (element.kind !== 'Panel') {
      throw new Error('Expected a panel in the saved notebook');
    }
    expect(element.spec.vizConfig.spec.fieldConfig.defaults.unit).toBe('bytes');
    expect(element.spec.data.spec.queryOptions.timeFrom).toBe('2h');
    expect(element.spec.data.spec.queryOptions.timeTo).toBeUndefined();
  });

  it('saves the Pointer edits when later reader changes are discarded', async () => {
    jest.useFakeTimers();
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    const cell = scene.state.body.contentCells()[1];
    const panel = cell.state.body!;
    cleanups.unshift(panel.activate());
    await jest.advanceTimersByTimeAsync(0);

    session.setPointerEditing?.(true);
    scene.setComposerEditing(true);
    panel.setState({ fieldConfig: { ...panel.state.fieldConfig, defaults: { unit: 'bytes' } } });
    scene.state.body.setCellTimeRange(cell, { from: 'now-2h', to: 'now' });
    scene.state.$timeRange.setState({ from: 'now-3h' });

    scene.setComposerEditing(false);
    panel.setState({ fieldConfig: { ...panel.state.fieldConfig, defaults: { unit: 'seconds' } } });
    scene.state.body.setCellTimeRange(cell, { from: 'now-24h', to: 'now' });
    scene.state.$timeRange.setState({ from: 'now-45m' });
    expect(scene.autosave.viewOnlyVizChanges()).toEqual(['latency-panel']);

    const { revision } = await session.readSpec();
    const readerSpec = transformNotebookSceneToSaveModel(scene);
    await expect(
      session.applySpec(
        {
          ...readerSpec,
          title: 'New title',
          timeSettings: {
            ...readerSpec.timeSettings,
            from: 'now-3h',
          },
        },
        { signal: live(), baseRevision: revision, viewOnlyChanges: 'discard' }
      )
    ).resolves.toMatchObject({ status: 'applied' });

    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    const saved = jest.mocked(updateNotebook).mock.calls[0][1];
    expect(saved.timeSettings.from).toBe('now-3h');
    expect(saved.elements['latency-panel']).toMatchObject({
      spec: { vizConfig: { spec: { fieldConfig: { defaults: { unit: 'bytes' } } } } },
    });
  });

  it('saves the authored panel and cell ranges after switching from Pointer editing to Viewing', async () => {
    jest.useFakeTimers();
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    const cell = scene.state.body.contentCells()[1];
    const panel = cell.state.body!;
    cleanups.unshift(panel.activate());
    await jest.advanceTimersByTimeAsync(0);

    session.setPointerEditing?.(true);
    scene.setComposerEditing(true);
    panel.setState({ fieldConfig: { ...panel.state.fieldConfig, defaults: { unit: 'bytes' } } });
    scene.state.body.setCellTimeRange(cell, { from: 'now-2h', to: 'now' });
    scene.state.$timeRange.setState({ from: 'now-3h' });

    scene.setComposerEditing(false);
    panel.setState({ fieldConfig: { ...panel.state.fieldConfig, defaults: { unit: 'seconds' } } });
    scene.state.body.setCellTimeRange(cell, { from: 'now-24h', to: 'now' });
    scene.state.$timeRange.setState({ from: 'now-45m' });

    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    const saved = jest.mocked(updateNotebook).mock.calls[0][1];
    expect(saved.timeSettings.from).toBe('now-3h');
    expect(saved.elements['latency-panel']).toMatchObject({
      spec: {
        data: { spec: { queryOptions: { timeFrom: 'now-2h', timeTo: 'now' } } },
        vizConfig: { spec: { fieldConfig: { defaults: { unit: 'bytes' } } } },
      },
    });
  });

  it('does not turn a no-op into a save of the reader’s temporary panel look', async () => {
    jest.useFakeTimers();
    const scene = onRoute();
    const panel = scene.state.body.contentCells()[1].state.body!;
    cleanups.unshift(panel.activate());
    await jest.advanceTimersByTimeAsync(0);

    const session = enterNotebookComposer(scene);
    panel.setState({ fieldConfig: { ...panel.state.fieldConfig, defaults: { unit: 'seconds' } } });
    const { spec, revision } = await session.readSpec();
    await expect(session.applySpec(spec, { signal: live(), baseRevision: revision })).resolves.toMatchObject({
      status: 'applied',
      revision,
    });
    expect(scene.state.composerEditing).toBe(false);
    expect(panel.state.fieldConfig.defaults.unit).toBe('seconds');
    await expect(session.exit()).resolves.toEqual({ save: { status: 'unchanged' } });
    expect(updateNotebook).not.toHaveBeenCalled();
  });

  it('applies an explicit Assistant panel edit when the reader changed that same panel', async () => {
    jest.useFakeTimers();
    const scene = onRoute();
    const panel = scene.state.body.contentCells()[1].state.body!;
    cleanups.unshift(panel.activate());
    await jest.advanceTimersByTimeAsync(0);

    const session = enterNotebookComposer(scene);
    panel.setState({ fieldConfig: { ...panel.state.fieldConfig, defaults: { unit: 'seconds' } } });
    expect(scene.autosave.viewOnlyVizChanges()).toEqual(['latency-panel']);

    const { spec, revision } = await session.readSpec();
    const element = spec.elements['latency-panel'];
    if (element.kind !== 'Panel') {
      throw new Error('Expected the fixture to contain a panel');
    }
    element.spec.vizConfig.spec.fieldConfig.defaults.unit = 'bytes';

    await expect(session.applySpec(spec, { signal: live(), baseRevision: revision })).resolves.toMatchObject({
      status: 'applied',
      appliedSpec: {
        elements: {
          'latency-panel': { spec: { vizConfig: { spec: { fieldConfig: { defaults: { unit: 'bytes' } } } } } },
        },
      },
    });
    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    expect(jest.mocked(updateNotebook).mock.calls[0][1].elements['latency-panel']).toMatchObject({
      spec: { vizConfig: { spec: { fieldConfig: { defaults: { unit: 'bytes' } } } } },
    });
  });

  it('saves a Pointer refresh edit without adopting the range selected in Viewing', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    session.setPointerEditing?.(true);
    scene.setComposerEditing(true);
    scene.state.$timeRange.setState({ from: 'now-3h' });

    scene.setComposerEditing(false);
    scene.state.$timeRange.setState({ from: 'now-45m' });
    scene.setComposerEditing(true);
    scene.state.refreshPicker.setState({ refresh: '30s' });

    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    expect(jest.mocked(updateNotebook).mock.calls[0][1].timeSettings).toMatchObject({
      from: 'now-3h',
      autoRefresh: '30s',
    });
  });

  it.each(['now-6h', 'now-2h'])(
    'saves the applied %s time range when the reader changes their view before exiting Composer',
    async (appliedRange) => {
      const scene = onRoute();
      const session = enterNotebookComposer(scene);
      const { spec, revision } = await session.readSpec();
      await expect(
        session.applySpec(
          { ...spec, title: 'Assistant edit', timeSettings: { ...spec.timeSettings, from: appliedRange } },
          { signal: live(), baseRevision: revision }
        )
      ).resolves.toMatchObject({ status: 'applied' });
      expect(updateNotebook).not.toHaveBeenCalled();

      scene.state.$timeRange.setState({ from: 'now-1h' });
      await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });

      expect(updateNotebook).toHaveBeenCalledTimes(1);
      expect(jest.mocked(updateNotebook).mock.calls[0][1]).toMatchObject({
        title: 'Assistant edit',
        timeSettings: { from: appliedRange },
      });
    }
  );

  it('does not save an undone Composer time change or the view-only range it restored', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    scene.state.$timeRange.setState({ from: 'now-1h' });
    const { spec, revision } = await session.readSpec();
    await expect(
      session.applySpec(
        { ...spec, timeSettings: { ...spec.timeSettings, from: 'now-2h' } },
        { signal: live(), baseRevision: revision }
      )
    ).resolves.toMatchObject({ status: 'applied' });

    expect(scene.editHistory.undo()).toBe(true);
    expect(scene.state.$timeRange.state.from).toBe('now-1h');
    await expect(session.exit()).resolves.toEqual({ save: { status: 'unchanged' } });
    expect(updateNotebook).not.toHaveBeenCalled();
  });

  it('restores the authored time range on redo after more view-only changes', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    const { spec, revision } = await session.readSpec();
    await session.applySpec(
      { ...spec, timeSettings: { ...spec.timeSettings, from: 'now-2h' } },
      { signal: live(), baseRevision: revision }
    );

    scene.state.$timeRange.setState({ from: 'now-45m' });
    expect(scene.editHistory.undo()).toBe(true);
    scene.state.$timeRange.setState({ from: 'now-30m' });
    expect(scene.editHistory.redo()).toBe(true);

    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    expect(jest.mocked(updateNotebook).mock.calls[0][1].timeSettings.from).toBe('now-2h');
  });

  it('keeps the previous authored time range when Undo runs while that range is being saved', async () => {
    const scene = onRoute();
    const firstSave = createDeferred<Awaited<ReturnType<typeof updateNotebook>>>();
    jest.mocked(updateNotebook).mockReturnValueOnce(firstSave.promise);
    scene.onEnterEditMode();
    scene.state.$timeRange.setState({ from: 'now-4h' });
    scene.autosave.flush();

    const session = enterNotebookComposer(scene);
    scene.state.$timeRange.setState({ from: 'now-1h' });
    const { spec, revision } = await session.readSpec();
    await session.applySpec(
      { ...spec, timeSettings: { ...spec.timeSettings, from: 'now-2h' } },
      { signal: live(), baseRevision: revision }
    );
    expect(scene.editHistory.undo()).toBe(true);

    firstSave.resolve({ generation: 2, resourceVersion: '2' });
    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    expect(jest.mocked(updateNotebook).mock.calls[0][1].timeSettings.from).toBe('now-4h');
  });

  it('keeps the applied panel settings when a failed Composer save is retried after entering Edit', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    const { spec, revision } = await session.readSpec();
    const panel = spec.elements['latency-panel'];
    if (panel.kind !== 'Panel') {
      throw new Error('Expected the fixture to contain a panel');
    }
    panel.spec.vizConfig.spec.fieldConfig.defaults.unit = 'bytes';
    panel.spec.data.spec.queryOptions = { timeFrom: 'now-2h', timeTo: 'now' };
    await expect(session.applySpec(spec, { signal: live(), baseRevision: revision })).resolves.toMatchObject({
      status: 'applied',
    });
    jest.mocked(updateNotebook).mockRejectedValueOnce(new Error('The server is down'));
    await expect(session.exit()).resolves.toMatchObject({ save: { status: 'save_failed' } });

    scene.onEnterEditMode();
    await expect(session.retrySave?.()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(2);
    expect(jest.mocked(updateNotebook).mock.calls[1][1].elements['latency-panel']).toMatchObject({
      spec: {
        data: { spec: { queryOptions: { timeFrom: 'now-2h', timeTo: 'now' } } },
        vizConfig: { spec: { fieldConfig: { defaults: { unit: 'bytes' } } } },
      },
    });
  });

  it('preserves an id assigned to a new cell by the save that was already running on entry', async () => {
    jest.useFakeTimers();
    const scene = onRoute();
    const firstSave = createDeferred<Awaited<ReturnType<typeof updateNotebook>>>();
    jest.mocked(updateNotebook).mockReturnValueOnce(firstSave.promise);
    scene.onEnterEditMode();
    const added = scene.state.body.insertCellAfter(scene.state.body.contentCells()[0], {
      kind: 'Markdown',
      spec: { text: 'New cell' },
    });
    const anchor = added?.state.elementName;
    expect(anchor).toBeDefined();
    scene.autosave.flush();
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    const written = jest.mocked(updateNotebook).mock.calls[0][1];
    const assignedId = '00000000-0000-4000-8000-0000000000f1';
    expect(written.layout.spec.cells.find((item) => item.spec.element.name === anchor)?.spec.id).toBeUndefined();

    const apply = composerApi.enter(NOTEBOOK, { presentation: 'none' }).then(async () => {
      const session = scene.getComposerSession();
      if (!session) {
        throw new Error('Expected to enter Notebook Composer');
      }
      await retitle(session, 'Composer title');
      return session;
    });
    await jest.advanceTimersByTimeAsync(0);
    firstSave.resolve({
      generation: 2,
      resourceVersion: '2',
      cells: written.layout.spec.cells.map(({ spec }) => ({
        element: spec.element.name,
        id: spec.element.name === anchor ? assignedId : spec.id,
      })),
    });
    const session = await apply;
    await session.exit();

    expect(updateNotebook).toHaveBeenCalledTimes(2);
    const [last] = jest.mocked(updateNotebook).mock.calls.slice(-1);
    expect(last[1].layout.spec.cells.find((item) => item.spec.element.name === anchor)?.spec.id).toBe(assignedId);
  });

  it('holds a queued save back when the earlier edit-mode write finishes during Composer', async () => {
    const scene = onRoute();
    const firstSave = createDeferred<Awaited<ReturnType<typeof updateNotebook>>>();
    jest.mocked(updateNotebook).mockReturnValueOnce(firstSave.promise);
    scene.onEnterEditMode();
    scene.onTitleChange('Started saving');
    scene.autosave.flush();
    scene.onTitleChange('Queued while saving');
    const session = enterNotebookComposer(scene);
    await retitle(session, 'Edited by Composer');

    firstSave.resolve({ generation: 2, resourceVersion: '2' });
    await scene.autosave.awaitInFlightSave();

    expect(updateNotebook).toHaveBeenCalledTimes(1);
    expect(scene.autosave.state.status).toBe('pending');
    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(jest.mocked(updateNotebook).mock.calls[1][1].title).toBe('Edited by Composer');
  });

  it('preserves Composer time settings when Edit is selected with a save in flight', async () => {
    const scene = onRoute();
    const firstSave = createDeferred<Awaited<ReturnType<typeof updateNotebook>>>();
    jest.mocked(updateNotebook).mockReturnValueOnce(firstSave.promise);
    scene.onEnterEditMode();
    scene.onTitleChange('Started saving');
    scene.autosave.flush();
    const session = enterNotebookComposer(scene);
    const { spec, revision } = await session.readSpec();
    await session.applySpec(
      { ...spec, timeSettings: { ...spec.timeSettings, from: 'now-2h' } },
      { signal: live(), baseRevision: revision }
    );

    scene.state.$timeRange.setState({ from: 'now-1h' });
    scene.onEnterEditMode();
    firstSave.resolve({ generation: 2, resourceVersion: '2' });

    await expect(session.closed).resolves.toEqual({ save: { status: 'saved' } });
    expect(jest.mocked(updateNotebook).mock.calls[1][1].timeSettings.from).toBe('now-2h');
  });

  it('reports a failed save with its error, and saves on retry', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    await retitle(session, 'Unsaved');
    jest.mocked(updateNotebook).mockRejectedValueOnce(new Error('The server is down'));

    await expect(session.exit()).resolves.toEqual({
      save: { status: 'save_failed', message: 'The server is down' },
    });
    expect(scene.autosave.state.status).toBe('error');

    scene.onExitEditMode();
    scene.state.$timeRange.setState({ from: 'now-1h' });
    await expect(session.retrySave?.()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(2);
    expect(jest.mocked(updateNotebook).mock.calls[1][1].timeSettings.from).toBe('now-6h');
  });

  it('clears a failed save when a later Composer edit restores the saved notebook', async () => {
    const scene = onRoute();
    const originalTitle = scene.state.title;
    const firstSession = enterNotebookComposer(scene);
    await retitle(firstSession, 'Unsaved title');
    jest.mocked(updateNotebook).mockRejectedValueOnce(new Error('The server is down'));
    await expect(firstSession.exit()).resolves.toMatchObject({ save: { status: 'save_failed' } });
    expect(needsConfirmBeforeLeaving(scene)).toBe(true);

    const currentSession = enterNotebookComposer(scene);
    await retitle(currentSession, originalTitle);

    expect(needsConfirmBeforeLeaving(scene)).toBe(false);
    expect(scene.autosave.state.errorMessage).toBeUndefined();
    await expect(currentSession.exit()).resolves.toEqual({ save: { status: 'unchanged' } });
    await expect(firstSession.retrySave?.()).resolves.toEqual({ save: { status: 'unchanged' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
  });

  it('keeps the current session unsaved when a previous session retries', async () => {
    const scene = onRoute();
    const firstSession = enterNotebookComposer(scene);
    await retitle(firstSession, 'First edit');
    jest.mocked(updateNotebook).mockRejectedValueOnce(new Error('The server is down'));
    await expect(firstSession.exit()).resolves.toMatchObject({ save: { status: 'save_failed' } });

    const currentSession = enterNotebookComposer(scene);
    await retitle(currentSession, 'Second edit');
    await expect(firstSession.retrySave?.()).resolves.toEqual({ save: { status: 'unchanged' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);

    await expect(currentSession.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(2);
    expect(jest.mocked(updateNotebook).mock.calls[1][1].title).toBe('Second edit');
  });

  it('reports a conflict and raises the notebook conflict prompt, which retrySave leaves to it', async () => {
    const scene = onRoute();
    const prompts: ShowConfirmModalEvent[] = [];
    const subscription = appEvents.subscribe(ShowConfirmModalEvent, (event) => prompts.push(event));
    cleanups.push(() => subscription.unsubscribe());
    const session = enterNotebookComposer(scene);
    await retitle(session, 'Mine');
    jest.mocked(updateNotebook).mockRejectedValueOnce(new NotebookConflictError('conflict'));

    const result = await session.exit();

    expect(result).toEqual({ save: { status: 'conflict', message: 'Someone else saved this notebook first.' } });
    expect(prompts).toHaveLength(1);
    expect(prompts[0].payload.yesText).toBe('Save and overwrite');
    await expect(session.retrySave?.()).resolves.toEqual(result);
    expect(updateNotebook).toHaveBeenCalledTimes(1);
  });

  it('writes held-back edits when the page goes hidden, the last thing a closing tab sees', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    await retitle(session, 'Before the tab closed');
    const visibility = jest.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');

    document.dispatchEvent(new Event('visibilitychange'));
    visibility.mockRestore();

    expect(updateNotebook).toHaveBeenCalledTimes(1);
    expect(scene.state.isComposing).toBe(true);
    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
  });

  it('retries a failed hidden-page save when Composer exits', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    await retitle(session, 'Unsaved after hiding');
    jest.mocked(updateNotebook).mockRejectedValueOnce(new Error('The server is down'));
    const visibility = jest.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');

    document.dispatchEvent(new Event('visibilitychange'));
    await scene.autosave.awaitInFlightSave();
    visibility.mockRestore();

    expect(scene.autosave.state.status).toBe('error');
    await expect(session.exit()).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(2);
  });

  it('ends Composer when the route leaves a notebook that is still mounted in a canvas', async () => {
    const scene = mounted();
    const unregister = setRouteNotebook(scene);
    const session = enterNotebookComposer(scene);
    await retitle(session, 'Before the route unmounted');

    unregister();

    expect(scene.isActive).toBe(true);
    await expect(session.closed).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
  });

  it('leaves Composer before cells are added from another surface', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);

    scene.enterEditModeForDocumentWrite(NOTEBOOK_EDIT_SESSION_SOURCE.ADD_TO_NOTEBOOK);

    await expect(session.closed).resolves.toEqual({ save: { status: 'unchanged' } });
    expect(scene.state.isEditing).toBe(true);
  });

  it('keeps Composer open when the user cancels the prompt to enter edit mode', () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    const prompts: ShowConfirmModalEvent[] = [];
    const subscription = appEvents.subscribe(ShowConfirmModalEvent, (event) => prompts.push(event));
    cleanups.push(() => subscription.unsubscribe());
    jest.spyOn(scene.autosave, 'viewOnlyVizChanges').mockReturnValue(['panel']);

    scene.onEnterEditMode();
    prompts[0].payload.onDismiss?.();

    expect(session.signal.aborted).toBe(false);
    expect(scene.state.isComposing).toBe(true);
  });

  it('saves when the page navigates away mid-session, and reports it through `closed`', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    await retitle(session, 'Before leaving');

    leave(scene);

    expect(session.signal.aborted).toBe(true);
    await expect(session.closed).resolves.toEqual({ save: { status: 'saved' } });
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    expect(jest.mocked(updateNotebook).mock.calls[0][1]).toMatchObject({ title: 'Before leaving' });
  });

  it('saves when its toggle is turned off mid-session', async () => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    await retitle(session, 'Before flag-off');

    setTestFlags({ [NOTEBOOKS_FLAG]: true });

    await expect(session.closed).resolves.toEqual({ save: { status: 'saved' } });
    expect(scene.state.isComposing).toBe(false);
    expect(updateNotebook).toHaveBeenCalledTimes(1);
  });

  it.each([false, true])('saves a held-back edit when switching to Editing (Pointer on: %s)', async (pointer) => {
    const scene = onRoute();
    const session = enterNotebookComposer(scene);
    await retitle(session, 'Then by hand');
    scene.setComposerEditing(pointer);
    session.setPointerEditing?.(pointer);

    scene.onEnterEditMode();

    expect(scene.state.isEditing).toBe(true);
    expect(scene.state.isComposing).toBe(false);
    await expect(session.closed).resolves.toEqual({ save: { status: 'saved' } });
  });
});
