import { act, waitFor } from '@testing-library/react';

import { config, locationService } from '@grafana/runtime';
import { AdHocFiltersVariable, sceneGraph } from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/unstable';
import {
  getEffectiveExtensionSidebarPresentation,
  resetExtensionSidebarPresentationForTests,
} from 'app/core/components/AppChrome/ExtensionSidebar/extensionSidebarLayout';
import { KeybindingSet } from 'app/core/services/KeybindingSet';
import { AnnoKeyManagerKind, ManagerKind } from 'app/features/apiserver/types';
import { setDashboardMutationClientForTests } from 'app/features/plugins/components/restrictedGrafanaApis/dashboardMutation/dashboardMutationApi';
import { type DashboardMeta } from 'app/types/dashboard';

import { applyDashboardSpec } from '../actions/dashboard/applyDashboardSpec';
import { DashboardMutationClient } from '../mutation-api/DashboardMutationClient';
import { buildPanelEditScene } from '../panel-edit/PanelEditor';
import { type DashboardScene } from '../scene/DashboardScene';
import { canManuallyEditDashboard, getDashboardMode, getPickerMode } from '../scene/dashboardModes';
import { isFullDashboardEditing } from '../scene/types/dashboard';
import { transformSaveModelToScene } from '../serialization/transformSaveModelToScene';
import { transformSceneToSaveModel } from '../serialization/transformSceneToSaveModel';
import { getDashboardResourceText } from '../sidebar/codePaneUtils';
import { ViewPanelSidePane } from '../solo/ViewPanelSidePane';
import { findVizPanelByKey } from '../utils/findVizPanel';
import { DashboardInteractions } from '../utils/interactions';
import { resolveMultiValueOperatorsOnActivate } from '../utils/resolveMultiValueOperatorsOnActivate';

import { ComposerSession } from './ComposerSession';
import { canEnterComposer } from './composerAccess';
import {
  addComposerEnterRequestListener,
  getPendingComposerEnterTarget,
  requestComposerEnter,
  resetComposerEnterRequestsForTests,
} from './composerEntryRequests';

// The Assistant's sidebar: the plugin that may float.
const sidebarPresentation = () => getEffectiveExtensionSidebarPresentation('grafana-assistant-app');

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
  // Ad hoc variables look their data source up after the scene is built (#133913).
  getDataSourceInstanceSettings: jest.fn().mockResolvedValue({ meta: { multiValueFilterOperators: true } }),
}));

jest.mock('../saving/createDetectChangesWorker', () => ({
  createWorker: () => ({ postMessage: jest.fn(), terminate: jest.fn(), onmessage: null }),
}));

const COMPOSER_FLAGS = {
  dashboardNewLayouts: true,
  'grafana.dashboardPreviewMode': true,
  'grafana.dashboardComposer': true,
};

let deactivate = () => {};

beforeEach(() => {
  setTestFlags(COMPOSER_FLAGS);
  locationService.replace('/d/composer-test');
});

afterEach(() => {
  resetExtensionSidebarPresentationForTests();
  deactivate();
  deactivate = () => {};
  setTestFlags({});
  jest.restoreAllMocks();
});

function setup(meta: DashboardMeta = { canEdit: true, canSave: true }) {
  const scene = transformSaveModelToScene({
    dashboard: {
      title: 'Original title',
      uid: 'composer-test',
      version: 1,
      schemaVersion: 39,
      panels: [
        {
          id: 1,
          type: 'text',
          title: 'Notes',
          gridPos: { x: 0, y: 0, w: 12, h: 8 },
          options: { mode: 'markdown', content: 'Keep this text' },
          fieldConfig: { defaults: {}, overrides: [] },
        },
      ],
      annotations: {
        list: [
          {
            builtIn: 1,
            iconColor: 'rgba(0, 211, 255, 1)',
            enable: false,
            hide: true,
            name: 'Annotations & Alerts',
            type: 'dashboard',
            datasource: { uid: '-- Grafana --', type: 'grafana' },
          },
        ],
      },
    },
    meta,
  });
  deactivate = scene.activate();
  return scene;
}

/** Enters Composer over Editing, where it writes, unless `from` says Viewing. */
function enter(scene: DashboardScene, from: 'view' | 'edit' = 'edit') {
  if (from === 'edit') {
    scene.setDashboardMode('edit');
  }
  return ComposerSession.enter(scene);
}

async function retitled(session: ComposerSession, title: string) {
  const { spec, revision } = await session.readSpec();
  return { spec: { ...spec, title }, revision };
}

const live = () => new AbortController().signal;

describe('entering and leaving Composer', () => {
  it('hides manual editing over the underlying edit session', () => {
    const scene = setup();
    expect(canEnterComposer(scene)).toEqual({ ok: true });

    const session = enter(scene);

    expect(getDashboardMode(scene.state)).toBe('composer');
    expect(scene.state.isEditing).toBe(true);
    expect(isFullDashboardEditing(scene.state)).toBe(false);
    expect(canManuallyEditDashboard(scene.state)).toBe(false);
    expect(scene.prepareEditAction()).toBe(false);
    expect(scene.getComposerSession()).toBe(session);
    expect(session.target).toEqual({ resource: 'dashboard', uid: 'composer-test' });
    expect(session).not.toHaveProperty('dashboardUid');
    // The session leaves the extension sidebar to whoever entered it.
    expect(sidebarPresentation()).toBe('docked');
    expect(canEnterComposer(scene)).toEqual({ ok: false, reason: 'unsupported' });
  });

  it.each([
    ['the Composer flag is off', { ...COMPOSER_FLAGS, 'grafana.dashboardComposer': false }],
    ['modes are off', { ...COMPOSER_FLAGS, 'grafana.dashboardPreviewMode': false }],
  ])('is unsupported when %s', (_, flags) => {
    const scene = setup();
    setTestFlags(flags);
    expect(canEnterComposer(scene)).toEqual({ ok: false, reason: 'unsupported' });
    expect(() => enter(scene, 'view')).toThrow('unsupported');
    expect(getDashboardMode(scene.state)).toBe('view');
  });

  it('tells a consumer that presses reach the dashboard while no pick is pending', () => {
    const session = enter(setup());

    expect(session.passthrough).toBe(true);
  });

  it('requires edit permission and an active dashboard', () => {
    const scene = setup();
    scene.setState({ meta: { canEdit: false, canSave: false } });
    expect(canEnterComposer(scene)).toEqual({ ok: false, reason: 'no_permission' });
    expect(canEnterComposer(null)).toEqual({ ok: false, reason: 'no_document' });
  });

  it('lets an editor apply Composer edits to a managed dashboard that cannot be edited, as local changes', async () => {
    const scene = setup({
      canEdit: true,
      canSave: true,
      k8s: { annotations: { [AnnoKeyManagerKind]: ManagerKind.Plugin } },
    });
    expect(scene.managedResourceCannotBeEdited()).toBe(true);

    const session = enter(scene, 'view');
    const { spec, revision } = await session.readSpec();
    const outcome = await session.applySpec({ ...spec, tags: ['local'] }, { signal: live(), baseRevision: revision });

    expect(outcome.status).toBe('applied');
    expect(scene.state.isDirty).toBe(true);
    expect(scene.getSaveAsModel({ title: 'Copy' })).toMatchObject({ tags: ['local'] });
    expect(scene.managedResourceCannotBeEdited()).toBe(true);
  });

  it('applies Composer edits for a viewer to the local scene only: a copy has them, the dashboard stays locked', async () => {
    jest.replaceProperty(config, 'viewersCanEdit', true);
    const scene = setup({
      canEdit: false,
      canSave: false,
      k8s: { annotations: { [AnnoKeyManagerKind]: ManagerKind.Plugin } },
    });

    const session = enter(scene, 'view');
    const { spec, revision } = await session.readSpec();
    const outcome = await session.applySpec({ ...spec, tags: ['local'] }, { signal: live(), baseRevision: revision });

    expect(outcome.status).toBe('applied');
    expect(scene.getSaveAsModel({ title: 'Copy' })).toMatchObject({ tags: ['local'] });
    expect(scene.state.meta).toMatchObject({ canEdit: false, canSave: false });
    expect(scene.managedResourceCannotBeEdited()).toBe(true);
  });

  it('starts no edit session over Viewing until Assistant edits, which switches it to Editing', async () => {
    const scene = setup();
    const sessionStarted = jest.spyOn(DashboardInteractions, 'editSessionStarted');
    try {
      const session = enter(scene, 'view');
      expect(getDashboardMode(scene.state)).toBe('composer');
      expect(getPickerMode(scene.state)).toBe('view');
      expect(scene.state.isEditing).toBeFalsy();
      expect(sessionStarted).not.toHaveBeenCalled();
      expect(session.canWrite).toBe(false);

      const { spec, revision } = await retitled(session, 'Assistant edit');
      const outcome = await session.applySpec(spec, { signal: live(), baseRevision: revision });

      expect(outcome.status).toBe('applied');
      expect(scene.state.title).toBe('Assistant edit');
      expect(getDashboardMode(scene.state)).toBe('composer');
      expect(getPickerMode(scene.state)).toBe('edit');
      expect(session.canWrite).toBe(true);
      expect(sessionStarted).toHaveBeenCalledWith(expect.objectContaining({ source: 'assistant' }));
    } finally {
      sessionStarted.mockRestore();
    }
  });

  it('switches to Editing for an Assistant edit through the generic Mutation API too', async () => {
    const scene = setup();
    enter(scene, 'view');
    const spec = JSON.parse(getDashboardResourceText(scene)).spec;
    spec.title = 'Assistant mutation';

    const result = await new DashboardMutationClient(scene).execute(
      { type: 'APPLY_SPEC', payload: { spec } },
      'grafana-assistant-app'
    );

    expect(result.success).toBe(true);
    expect(scene.state.title).toBe('Assistant mutation');
    expect(getDashboardMode(scene.state)).toBe('composer');
    expect(getPickerMode(scene.state)).toBe('edit');
  });

  it('starts a user edit session when switched to Editing, and writes from then on', async () => {
    const scene = setup();
    const sessionStarted = jest.spyOn(DashboardInteractions, 'editSessionStarted');
    try {
      const session = enter(scene, 'view');
      const changes: boolean[] = [];
      session.onCanWriteChange((canWrite) => changes.push(canWrite));

      scene.setComposerEditing(true);

      expect(getDashboardMode(scene.state)).toBe('composer');
      expect(getPickerMode(scene.state)).toBe('edit');
      expect(scene.state.isEditing).toBe(true);
      expect(sessionStarted).toHaveBeenCalledWith(expect.objectContaining({ source: 'user' }));
      expect(isFullDashboardEditing(scene.state)).toBe(false);
      expect(session.canWrite).toBe(true);
      expect(changes).toEqual([true]);

      // With nothing unsaved, switching back to Viewing needs no prompt.
      scene.setComposerEditing(false);
      expect(getPickerMode(scene.state)).toBe('view');
      expect(session.canWrite).toBe(false);
      expect(changes).toEqual([true, false]);
      expect(session.signal.aborted).toBe(false);

      scene.setComposerEditing(true);
      const { spec, revision } = await retitled(session, 'Over Editing');
      expect((await session.applySpec(spec, { signal: live(), baseRevision: revision })).status).toBe('applied');
      expect(scene.state.title).toBe('Over Editing');
    } finally {
      sessionStarted.mockRestore();
    }
  });

  it('turns dashboard keybindings off while active and back on after exit', () => {
    const scene = setup();
    const removeAll = jest.spyOn(KeybindingSet.prototype, 'removeAll');
    const addBinding = jest.spyOn(KeybindingSet.prototype, 'addBinding');
    try {
      const session = enter(scene, 'view');
      expect(removeAll).toHaveBeenCalledTimes(1);
      addBinding.mockClear();
      session.exit();
      expect(addBinding).toHaveBeenCalled();
    } finally {
      removeAll.mockRestore();
      addBinding.mockRestore();
    }
  });

  it('refuses to enter Composer through the generic mode switch', () => {
    const scene = setup();
    expect(scene.setDashboardMode('composer', 'restore')).toBe(false);
    expect(getDashboardMode(scene.state)).toBe('view');
  });

  it('exits without saving or discarding and aborts the session signal', async () => {
    const scene = setup();
    const session = enter(scene);
    const { spec, revision } = await retitled(session, 'Composer title');
    await session.applySpec(spec, { signal: live(), baseRevision: revision });

    session.exit();

    expect(session.signal.aborted).toBe(true);
    expect(getDashboardMode(scene.state)).toBe('edit');
    expect(scene.state.isDirty).toBe(true);
    expect(scene.state.title).toBe('Composer title');
    expect(scene.getComposerSession()).toBeUndefined();
    expect(sidebarPresentation()).toBe('docked');
  });

  it('leaves the dashboard clean when an edit is restored to the saved spec before exit', async () => {
    const scene = setup();
    // A loaded dashboard's saved version is fully populated; the sparse fixture JSON is not, and v1 only
    // writes `preload` once it is set.
    scene.setState({ preload: false });
    scene.setInitialSaveModel(transformSceneToSaveModel(scene));
    const session = enter(scene);
    const { spec: saved, revision } = await session.readSpec();
    const edited = await session.applySpec({ ...saved, title: 'Edited' }, { signal: live(), baseRevision: revision });
    expect(edited.status).toBe('applied');
    expect(scene.state.isDirty).toBe(true);

    const restored = await session.applySpec(saved, {
      signal: live(),
      baseRevision: edited.status === 'applied' ? edited.revision : -1,
    });
    expect(restored.status).toBe('applied');
    expect(scene.state.title).toBe('Original title');
    expect(scene.state.isDirty).toBe(false);

    session.exit();
    expect(getDashboardMode(scene.state)).toBe('edit');
    expect(scene.state.isDirty).toBe(false);
  });

  it('returns to Viewing when it is over Viewing, with no edit session', () => {
    const scene = setup();
    enter(scene, 'view').exit();
    expect(getDashboardMode(scene.state)).toBe('view');
    expect(scene.state.isEditing).toBeFalsy();
  });

  it('returns to Editing when it was switched to Editing', () => {
    const scene = setup();
    const session = enter(scene, 'view');
    scene.setComposerEditing(true);
    session.exit();
    expect(getDashboardMode(scene.state)).toBe('edit');
  });

  // With Composer on, an Assistant edit from Viewing opens in Editing, not Agent editing.
  it('opens an Assistant edit from Viewing in Editing, which Composer writes over', () => {
    const scene = setup();
    scene.onEnterEditMode('assistant');
    expect(getDashboardMode(scene.state)).toBe('edit');

    const session = ComposerSession.enter(scene);

    expect(scene.canComposerWrite()).toBe(true);
    expect(getPickerMode(scene.state)).toBe('edit');
    session.exit();
    expect(getDashboardMode(scene.state)).toBe('edit');
  });

  it('aborts when the scene deactivates and does not come back in Composer', () => {
    const scene = setup();
    const session = enter(scene);
    deactivate();
    deactivate = () => {};
    expect(session.signal.aborted).toBe(true);
    expect(getDashboardMode(scene.state)).not.toBe('composer');
  });

  it('drops a request to enter Composer that Assistant has not taken yet when the scene deactivates', () => {
    setup();
    addComposerEnterRequestListener(jest.fn());
    requestComposerEnter({ resource: 'dashboard', uid: 'composer-test' }, { float: true });
    expect(sidebarPresentation()).toBe('floating');

    deactivate();
    deactivate = () => {};

    expect(getPendingComposerEnterTarget()).toBeUndefined();
    expect(sidebarPresentation()).toBe('docked');
    resetComposerEnterRequestsForTests();
  });

  it('aborts when the Composer flag is turned off and keeps unsaved edits', async () => {
    const scene = setup();
    const session = enter(scene);
    const { spec, revision } = await retitled(session, 'Kept');
    await session.applySpec(spec, { signal: live(), baseRevision: revision });

    await act(async () => setTestFlags({ ...COMPOSER_FLAGS, 'grafana.dashboardComposer': false }));

    expect(session.signal.aborted).toBe(true);
    expect(getDashboardMode(scene.state)).not.toBe('composer');
    expect(scene.state.title).toBe('Kept');
  });

  it.each([
    ['openFullEditor', (scene: DashboardScene) => scene.openFullEditor()],
    ['the mode picker', (scene: DashboardScene) => scene.setDashboardMode('edit', 'picker')],
    ['an edit panel URL', (scene: DashboardScene) => scene.urlSync?.updateFromUrl({ editPanel: '1' })],
  ])('leaves Composer before a manual edit entry point: %s', async (_, open) => {
    const scene = setup();
    const session = enter(scene);
    const { spec, revision } = await retitled(session, 'Before manual edit');
    await session.applySpec(spec, { signal: live(), baseRevision: revision });

    open(scene);

    expect(session.signal.aborted).toBe(true);
    expect(getDashboardMode(scene.state)).toBe('edit');
    expect(scene.state.title).toBe('Before manual edit');
    expect(scene.state.isDirty).toBe(true);
  });

  it('closes when the edit session is discarded', () => {
    const scene = setup();
    const session = enter(scene);
    scene.exitEditMode({ skipConfirm: true });
    expect(session.signal.aborted).toBe(true);
  });
});

describe('over an expanded panel', () => {
  it.each(['view', 'edit'] as const)('keeps the View panel pane the panel opened, over %s and after exit', (from) => {
    const scene = setup();
    scene.setState({ viewPanel: 'panel-1' });
    if (from === 'edit') {
      scene.setDashboardMode('edit');
    }
    const pane = new ViewPanelSidePane({ panelRef: findVizPanelByKey(scene, 'panel-1')!.getRef() });
    scene.state.sidebar.openPane(pane);
    // Compared by identity: the panel view reads fan-out and toggles from this instance, not from a copy.
    const paneIsOpen = () => scene.state.sidebar.state.openPane === pane;

    const session = ComposerSession.enter(scene);
    expect(getDashboardMode(scene.state)).toBe('composer');
    expect(paneIsOpen()).toBe(true);

    session.exit();
    expect(getDashboardMode(scene.state)).toBe(from);
    expect(paneIsOpen()).toBe(true);
  });

  it('keeps the View panel pane of a panel expanded in Composer over the pane open before it, on exit to Editing', () => {
    const scene = setup();
    scene.setDashboardMode('edit');
    scene.state.sidebar.openElementSettings(scene);
    const session = ComposerSession.enter(scene);

    scene.setState({ viewPanel: 'panel-1' });
    const pane = new ViewPanelSidePane({ panelRef: findVizPanelByKey(scene, 'panel-1')!.getRef() });
    scene.state.sidebar.openPane(pane);
    session.exit();

    expect(getDashboardMode(scene.state)).toBe('edit');
    expect(scene.state.sidebar.state.openPane?.getId()).toBe('view-panel-pane');
    expect(scene.state.sidebar.state.openPane === pane).toBe(true);
  });
});

describe('why a session ended', () => {
  it.each([
    ['the plugin', (_scene: DashboardScene, session: ComposerSession) => session.exit(), 'plugin_exit'],
    ['the mode picker', (scene: DashboardScene) => scene.setDashboardMode('view', 'picker'), 'mode_change'],
    ['openFullEditor', (scene: DashboardScene) => scene.openFullEditor(), 'manual_edit'],
    [
      'discarding the edit session',
      (scene: DashboardScene) => scene.exitEditMode({ skipConfirm: true }),
      'mode_change',
    ],
  ])('names %s on the aborted signal', (_name, leave, reason) => {
    const scene = setup();
    const session = enter(scene);

    leave(scene, session);

    expect(session.signal.aborted).toBe(true);
    expect(session.signal.reason).toBe(reason);
  });

  it('names the scene deactivating as navigation', () => {
    const scene = setup();
    const session = enter(scene);

    deactivate();
    deactivate = () => {};

    expect(session.signal.reason).toBe('navigation');
  });

  it('names the Composer flag turning off', async () => {
    const scene = setup();
    const session = enter(scene);

    await act(async () => setTestFlags({ ...COMPOSER_FLAGS, 'grafana.dashboardComposer': false }));

    expect(session.signal.reason).toBe('flag_off');
  });

  it('reports the first reason named, as the path that started the exit', () => {
    const scene = setup();
    const session = enter(scene);

    session.noteExitReason('manual_edit');
    session.exit('sidebar_closed');

    expect(session.signal.reason).toBe('manual_edit');
  });
});

describe('edit periods that used Composer', () => {
  const tracked = () => jest.spyOn(DashboardInteractions, 'editPeriodEnded');

  it('marks a period Composer was entered over', () => {
    const ended = tracked();
    try {
      const scene = setup();
      const session = enter(scene);
      session.exit();

      scene.exitEditMode({ skipConfirm: true });

      expect(ended).toHaveBeenCalledWith(expect.objectContaining({ composer_used: true }));
    } finally {
      ended.mockRestore();
    }
  });

  it.each([
    ['the user', (scene: DashboardScene) => scene.setComposerEditing(true)],
    ['Assistant', (scene: DashboardScene) => scene.startComposerEditingForAssistant()],
  ])('marks the period %s started by switching Composer from Viewing to Editing', (_name, switchToEditing) => {
    const ended = tracked();
    try {
      const scene = setup();
      const session = enter(scene, 'view');
      switchToEditing(scene);
      session.exit();

      scene.exitEditMode({ skipConfirm: true });

      expect(ended).toHaveBeenCalledWith(expect.objectContaining({ composer_used: true }));
    } finally {
      ended.mockRestore();
    }
  });

  it('marks a period that starts while Composer stays open after a save', async () => {
    const ended = tracked();
    try {
      const scene = setup();
      const session = enter(scene);
      const saved = await retitled(session, 'Saved');
      await session.applySpec(saved.spec, { signal: live(), baseRevision: saved.revision });
      // A save ends the period; Composer stays open over Editing.
      await scene.saveCompleted(scene.getSaveModel(), {
        slug: 'slug',
        uid: 'composer-test',
        url: 'url',
        version: 2,
        status: 'success',
      });

      const next = await retitled(session, 'After save');
      await session.applySpec(next.spec, { signal: live(), baseRevision: next.revision });
      session.exit();
      scene.exitEditMode({ skipConfirm: true });

      expect(ended).toHaveBeenCalledTimes(1);
      expect(ended).toHaveBeenCalledWith(expect.objectContaining({ composer_used: true }));
    } finally {
      ended.mockRestore();
    }
  });

  it('leaves a period Composer never touched unmarked', () => {
    const ended = tracked();
    try {
      const scene = setup();
      scene.setDashboardMode('edit');

      scene.exitEditMode({ skipConfirm: true });

      expect(ended).toHaveBeenCalledWith(expect.objectContaining({ composer_used: false }));
    } finally {
      ended.mockRestore();
    }
  });

  it('leaves the next period unmarked when Composer was used only in the one before', () => {
    const ended = tracked();
    try {
      const scene = setup();
      enter(scene).exit();
      scene.exitEditMode({ skipConfirm: true });
      ended.mockClear();

      scene.setDashboardMode('edit');
      scene.exitEditMode({ skipConfirm: true });

      expect(ended).toHaveBeenCalledWith(expect.objectContaining({ composer_used: false }));
    } finally {
      ended.mockRestore();
    }
  });
});

describe('checked apply', () => {
  it('applies inside the edit session, bumps the revision and supports native undo after exit', async () => {
    const scene = setup();
    scene.setDashboardMode('edit');
    const session = enter(scene);
    const { spec, revision } = await retitled(session, 'Applied');

    const outcome = await session.applySpec(spec, { signal: live(), baseRevision: revision });

    expect(outcome).toMatchObject({ status: 'applied', revision: revision + 1 });
    expect(outcome.status === 'applied' && outcome.appliedSpec.title).toBe('Applied');
    expect(scene.state.title).toBe('Applied');
    expect(scene.state.isDirty).toBe(true);
    expect(scene.state.sidebar.state.undoStack).toHaveLength(1);
    expect((await session.readSpec()).revision).toBe(revision + 1);

    session.exit();
    scene.state.sidebar.undoAction();
    expect(scene.state.title).toBe('Original title');
  });

  it('counts edits from other sources, so a write prepared before them is stale', async () => {
    const scene = setup();
    const session = enter(scene);
    const { spec, revision } = await retitled(session, 'Mine');

    // Another writer changes the dashboard (here the generic Mutation API) after the read.
    const other = JSON.parse(getDashboardResourceText(scene)).spec;
    other.title = 'Theirs';
    await new DashboardMutationClient(scene).execute(
      { type: 'APPLY_SPEC', payload: { spec: other } },
      'grafana-assistant-app'
    );

    const outcome = await session.applySpec(spec, { signal: live(), baseRevision: revision });
    expect(outcome.status).toBe('stale');
    expect(scene.state.title).toBe('Theirs');
  });

  // A rebuilt ad hoc variable resolves its data source when it activates, outside the write. The result must
  // not count as a change, or every write would make the next one stale.
  it('keeps its revision through the lookups a rebuilt spec finishes later', async () => {
    const scene = setup();
    const session = enter(scene);
    const { spec, revision } = await session.readSpec();
    const withAdhoc = {
      ...spec,
      variables: [
        ...spec.variables,
        {
          kind: 'AdhocVariable' as const,
          group: 'prometheus',
          datasource: { name: 'gdev-prometheus' },
          spec: {
            name: 'filters',
            baseFilters: [],
            filters: [],
            defaultKeys: [],
            hide: 'dontHide' as const,
            skipUrlSync: false,
            allowCustomValue: true,
          },
        },
      ],
    };

    const applied = await session.applySpec(withAdhoc, { signal: live(), baseRevision: revision });
    expect(applied).toMatchObject({ status: 'applied', revision: revision + 1 });
    const filters = sceneGraph.lookupVariable('filters', scene);
    if (filters instanceof AdHocFiltersVariable) {
      // What the variable runs when its filter control mounts.
      resolveMultiValueOperatorsOnActivate(filters);
    }
    // Let the data source lookup land.
    await act(async () => {});

    expect(sceneGraph.lookupVariable('filters', scene)?.state).toMatchObject({ supportsMultiValueOperators: true });
    expect((await session.readSpec()).revision).toBe(revision + 1);
    const next = await session.applySpec(
      { ...withAdhoc, title: 'Next' },
      { signal: live(), baseRevision: revision + 1 }
    );
    expect(next.status).toBe('applied');
  });

  it('refuses a second write from the same base revision', async () => {
    const scene = setup();
    const session = enter(scene);
    const { spec, revision } = await retitled(session, 'First');
    expect((await session.applySpec(spec, { signal: live(), baseRevision: revision })).status).toBe('applied');

    const outcome = await session.applySpec({ ...spec, title: 'Second' }, { signal: live(), baseRevision: revision });
    expect(outcome.status).toBe('stale');
    expect(scene.state.title).toBe('First');
  });

  it.each([
    [
      'aborted',
      'an aborted signal',
      (_scene: DashboardScene, _session: ComposerSession) => {
        const controller = new AbortController();
        controller.abort();
        return controller.signal;
      },
    ],
    [
      'closed',
      'a closed session',
      (_scene: DashboardScene, session: ComposerSession) => {
        session.exit();
        return live();
      },
    ],
    [
      'denied',
      'lost edit permission',
      (scene: DashboardScene) => {
        scene.setState({ meta: { ...scene.state.meta, canEdit: false } });
        return live();
      },
    ],
    [
      'closed',
      'the Composer flag turned off',
      () => {
        setTestFlags({ ...COMPOSER_FLAGS, 'grafana.dashboardComposer': false });
        return live();
      },
    ],
  ] as const)('returns %s and writes nothing on %s', async (status, _, arrange) => {
    const scene = setup();
    const session = enter(scene);
    const { spec, revision } = await retitled(session, 'Refused');
    const undoDepth = scene.state.sidebar.state.undoStack.length;

    const signal = arrange(scene, session);
    const outcome = await session.applySpec(spec, { signal, baseRevision: revision });

    expect(outcome.status).toBe(status);
    expect(scene.state.title).toBe('Original title');
    expect(scene.state.sidebar.state.undoStack).toHaveLength(undoDepth);
  });

  it('returns invalid for a spec that fails validation and writes nothing', async () => {
    const scene = setup();
    const session = enter(scene);
    const { revision } = await session.readSpec();
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- deliberately invalid input
    const outcome = await session.applySpec({ title: 42 } as never, { signal: live(), baseRevision: revision });
    expect(outcome.status).toBe('invalid');
    expect(scene.state.title).toBe('Original title');
  });

  it('writes to its own scene even when another document is newer on the mutation stack', async () => {
    const scene = setup();
    const session = enter(scene);
    const other = transformSaveModelToScene({
      dashboard: { title: 'Other', uid: 'other', version: 1, schemaVersion: 39, panels: [] },
      meta: { canEdit: true, canSave: true },
    });
    setDashboardMutationClientForTests(new DashboardMutationClient(other));
    try {
      const { spec, revision } = await retitled(session, 'Bound');
      expect((await session.applySpec(spec, { signal: live(), baseRevision: revision })).status).toBe('applied');
      expect(scene.state.title).toBe('Bound');
      expect(other.state.title).toBe('Other');
    } finally {
      setDashboardMutationClientForTests(null);
    }
  });
});

describe('duplicating and removing panels by hand', () => {
  const panelKeys = (scene: DashboardScene) => scene.state.body.getVizPanels().map((panel) => panel.state.key);
  const undoDescriptions = (scene: DashboardScene) =>
    scene.state.sidebar.state.undoStack.map((action) => action.description);

  it('duplicates and removes a panel over Editing, as edits native undo reverts after Composer', () => {
    const scene = setup();
    const session = enter(scene);
    const [panel] = scene.state.body.getVizPanels();

    scene.duplicatePanel(panel);
    scene.removePanel(panel);

    expect(panelKeys(scene)).toEqual(['panel-2']);
    expect(undoDescriptions(scene)).toEqual(['Duplicate panel', 'Remove Panel']);

    session.exit();
    scene.state.sidebar.undoAction();
    scene.state.sidebar.undoAction();
    expect(panelKeys(scene)).toEqual(['panel-1']);
  });

  it('refuses them over Viewing, even with the edit session kept from Editing', () => {
    const scene = setup();
    enter(scene);
    scene.setComposerEditing(false);
    const [panel] = scene.state.body.getVizPanels();

    scene.duplicatePanel(panel);
    scene.removePanel(panel);

    expect(scene.state.isEditing).toBe(true);
    expect(panelKeys(scene)).toEqual(['panel-1']);
    expect(undoDescriptions(scene)).toEqual([]);
  });

  it('refuses them while Assistant runs a turn, and takes them again after it', () => {
    const scene = setup();
    const session = enter(scene);
    const [panel] = scene.state.body.getVizPanels();

    session.setWorking(true);
    scene.duplicatePanel(panel);
    expect(panelKeys(scene)).toEqual(['panel-1']);

    session.setWorking(false);
    scene.duplicatePanel(panel);
    expect(panelKeys(scene)).toEqual(['panel-1', 'panel-2']);
  });

  it('still refuses every other edit made by hand', () => {
    const scene = setup();
    enter(scene);

    expect(scene.prepareEditAction({ actionId: 'panel.duplicate' })).toBe(true);
    expect(scene.prepareEditAction({ actionId: 'panel.remove' })).toBe(true);
    expect(scene.prepareEditAction({ actionId: 'panel.add' })).toBe(false);
    expect(scene.prepareEditAction({ actionId: 'panel.move' })).toBe(false);
    expect(scene.prepareEditAction({ actionId: 'row.remove' })).toBe(false);
  });

  it('makes an Assistant write read before the removal stale', async () => {
    const scene = setup();
    const session = enter(scene);
    const { spec, revision } = await retitled(session, 'Assistant edit');

    scene.removePanel(scene.state.body.getVizPanels()[0]);
    const outcome = await session.applySpec(spec, { signal: live(), baseRevision: revision });

    expect(outcome.status).toBe('stale');
    expect(scene.state.title).toBe('Original title');
    expect(panelKeys(scene)).toEqual([]);
  });
});

describe('picking', () => {
  it('resolves a panel pick by its v2 panel id', async () => {
    const scene = setup();
    const session = enter(scene);
    const pick = session.pickElement(live());
    expect(session.getOverlayState().picking).toBe(true);

    session.completePick(session.resolveElementPick('panel-1'));

    await expect(pick).resolves.toEqual({
      ref: { kind: 'panel', panelId: 1 },
      label: 'Notes',
      tabPath: [],
      point: { x: 0, y: 0 },
    });
    expect(session.getOverlayState().picking).toBe(false);
    expect(session.findElementRoot({ kind: 'panel', panelId: 1 })).toBeNull();
  });

  it('cancels a pick on pause, on the caller signal and on exit, and refuses picks while paused', async () => {
    const scene = setup();
    const session = enter(scene);

    const paused = session.pickElement(live());
    session.setPaused(true);
    await expect(paused).resolves.toBeNull();
    await expect(session.pickElement(live())).resolves.toBeNull();
    session.setPaused(false);

    const controller = new AbortController();
    const aborted = session.pickElement(controller.signal);
    controller.abort();
    await expect(aborted).resolves.toBeNull();

    const exited = session.pickElement(live());
    session.exit();
    await expect(exited).resolves.toBeNull();
  });

  it('keeps picking while working, and reports a turn running whether paused or working', async () => {
    const scene = setup();
    const session = enter(scene);

    const pick = session.pickElement(live());
    session.setWorking(true);
    expect(session.getOverlayState().picking).toBe(true);
    expect(session.assistantWorking).toBe(true);
    session.completePick(null);
    await expect(pick).resolves.toBeNull();

    session.setWorking(false);
    expect(session.assistantWorking).toBe(false);
    session.setPaused(true);
    expect(session.assistantWorking).toBe(true);
  });

  it('keeps the highlight target for the overlay', () => {
    const scene = setup();
    const session = enter(scene);
    session.highlight({ kind: 'panel', panelId: 1 });
    expect(session.getOverlayState().highlight).toEqual({ kind: 'panel', panelId: 1 });
    expect(session.listElements()).toEqual([]);
  });
});

it('keeps generic plugin writes out while Composer is active', async () => {
  const scene = setup();
  enter(scene);
  const spec = JSON.parse(getDashboardResourceText(scene)).spec;
  spec.title = 'Plugin write';
  const result = await new DashboardMutationClient(scene).execute(
    { type: 'APPLY_SPEC', payload: { spec } },
    'another-app'
  );
  expect(result.success).toBe(false);
  expect(scene.state.title).toBe('Original title');
});

it('applyDashboardSpec preserves Composer mode across the swap and its undo', () => {
  const scene = setup();
  const session = enter(scene);
  const spec = JSON.parse(getDashboardResourceText(scene)).spec;
  scene.withAssistantWrite(() =>
    applyDashboardSpec({ scene, spec: { ...spec, title: 'Swapped' }, description: 'test', scope: 'test' })
  );
  expect(getDashboardMode(scene.state)).toBe('composer');
  expect(session.signal.aborted).toBe(false);
});

describe('sessions with an optional tool', () => {
  const PLAN_PREVIEW = {
    phase: 'preview',
    planId: 'plan-1',
    planTitle: 'Plan',
    onBuild: () => {},
    onDismiss: () => {},
  } as const;

  /** Enters a session that starts with no tool, over Editing unless `from` says Viewing. */
  function enterWithoutTool(scene: DashboardScene, from: 'view' | 'edit' = 'edit') {
    if (from === 'edit') {
      scene.setDashboardMode('edit');
    }
    return ComposerSession.enter(scene, { optionalTool: true });
  }

  it('starts with no tool and leaves the dashboard as it is without Composer', () => {
    const scene = setup();
    const session = enterWithoutTool(scene);

    expect(session.tool).toBeNull();
    expect(session.tools).toEqual(['select', 'screenshot', 'text', 'remove']);
    expect(getDashboardMode(scene.state)).toBe('edit');
    expect(isFullDashboardEditing(scene.state)).toBe(true);
    expect(canManuallyEditDashboard(scene.state)).toBe(true);
    expect(scene.prepareEditAction()).toBe(true);
    expect(scene.getComposerSession()).toBe(session);
    // One session at a time.
    expect(canEnterComposer(scene)).toEqual({ ok: false, reason: 'unsupported' });
  });

  it('keeps a tool on a session entered without the option', () => {
    const session = enter(setup());

    expect(session.tool).toBe('select');
    session.setTool(null);
    expect(session.tool).toBe('select');
  });

  it('enters Composer when a tool is selected and leaves it when the tool is cleared, staying open', () => {
    const scene = setup();
    const session = enterWithoutTool(scene);
    const tools: Array<string | null> = [];
    session.onToolChange((tool) => tools.push(tool));

    session.setTool('select');
    expect(getDashboardMode(scene.state)).toBe('composer');
    expect(getPickerMode(scene.state)).toBe('edit');
    expect(canManuallyEditDashboard(scene.state)).toBe(false);

    session.setTool('text');
    expect(getDashboardMode(scene.state)).toBe('composer');

    session.setTool(null);
    expect(getDashboardMode(scene.state)).toBe('edit');
    expect(canManuallyEditDashboard(scene.state)).toBe(true);
    expect(session.signal.aborted).toBe(false);
    expect(scene.getComposerSession()).toBe(session);
    expect(tools).toEqual(['select', 'text', null]);
  });

  it('enters Composer over Viewing and goes back to Viewing, with no edit session', () => {
    const scene = setup();
    const session = enterWithoutTool(scene, 'view');

    session.setTool('select');
    expect(getDashboardMode(scene.state)).toBe('composer');
    expect(getPickerMode(scene.state)).toBe('view');

    session.setTool(null);
    expect(getDashboardMode(scene.state)).toBe('view');
    expect(scene.state.isEditing).toBeFalsy();
  });

  it('keeps dashboard keybindings with no tool and turns them off while a tool is selected', () => {
    const scene = setup();
    const removeAll = jest.spyOn(KeybindingSet.prototype, 'removeAll');
    const addBinding = jest.spyOn(KeybindingSet.prototype, 'addBinding');
    try {
      const session = enterWithoutTool(scene, 'view');
      expect(removeAll).not.toHaveBeenCalled();

      session.setTool('select');
      expect(removeAll).toHaveBeenCalledTimes(1);

      addBinding.mockClear();
      session.setTool(null);
      expect(addBinding).toHaveBeenCalled();
    } finally {
      removeAll.mockRestore();
      addBinding.mockRestore();
    }
  });

  it('stays out of Composer once the tool is cleared', async () => {
    const scene = setup();
    const session = enterWithoutTool(scene);
    session.setTool('select');

    session.setTool(null);
    await Promise.resolve();

    expect(getDashboardMode(scene.state)).toBe('edit');
    expect(session.tool).toBeNull();
  });

  it('keeps the tool through Discard and goes back into Composer over Viewing', async () => {
    const scene = setup();
    const session = enterWithoutTool(scene);
    const tools: Array<string | null> = [];
    session.onToolChange((tool) => tools.push(tool));
    session.setTool('text');

    scene.exitEditMode({ skipConfirm: true });
    await Promise.resolve();

    expect(getDashboardMode(scene.state)).toBe('composer');
    expect(getPickerMode(scene.state)).toBe('view');
    expect(session.tool).toBe('text');
    expect(tools).toEqual(['text']);
    expect(scene.getComposerSession()).toBe(session);
  });

  it.each<[string, (scene: DashboardScene) => void, (scene: DashboardScene) => void]>([
    [
      'the panel editor',
      (scene) => scene.urlSync?.updateFromUrl({ editPanel: '1' }),
      (scene) => scene.urlSync?.updateFromUrl({ editPanel: null }),
    ],
    [
      'settings',
      (scene) => scene.urlSync?.updateFromUrl({ editview: 'settings' }),
      (scene) => scene.urlSync?.updateFromUrl({ editview: null }),
    ],
  ])('keeps the tool while %s is open and goes back into Composer once it closes', async (_name, open, close) => {
    const scene = setup();
    const session = enterWithoutTool(scene);
    const tools: Array<string | null> = [];
    session.onToolChange((tool) => tools.push(tool));
    session.setTool('select');
    const removeAll = jest.spyOn(KeybindingSet.prototype, 'removeAll');

    open(scene);
    await Promise.resolve();

    // Out of Composer meanwhile, also while a lazy editor is still loading.
    expect(getDashboardMode(scene.state)).toBe('edit');
    expect(session.tool).toBe('select');
    await waitFor(() => expect(Boolean(scene.state.editPanel || scene.state.editview)).toBe(true));
    expect(getDashboardMode(scene.state)).toBe('edit');
    removeAll.mockClear();

    close(scene);
    await Promise.resolve();

    expect(getDashboardMode(scene.state)).toBe('composer');
    expect(getPickerMode(scene.state)).toBe('edit');
    expect(removeAll).toHaveBeenCalled();
    expect(session.tool).toBe('select');
    expect(tools).toEqual(['select']);
    expect(session.signal.aborted).toBe(false);
    expect(scene.getComposerSession()).toBe(session);
  });

  it('keeps a waiting pick through the panel editor', async () => {
    const scene = setup();
    const session = enterWithoutTool(scene);
    session.setTool('select');
    const resolved = jest.fn();
    void session.pickElement(live()).then(resolved);

    scene.urlSync?.updateFromUrl({ editPanel: '1' });
    await waitFor(() => expect(scene.state.editPanel).toBeDefined());
    scene.urlSync?.updateFromUrl({ editPanel: null });
    await Promise.resolve();

    expect(getDashboardMode(scene.state)).toBe('composer');
    expect(session.getOverlayState().picking).toBe(true);
    expect(resolved).not.toHaveBeenCalled();
  });

  it('does not go back into Composer for a session that ended outside it', async () => {
    const scene = setup();
    const session = enterWithoutTool(scene);
    session.setTool('select');
    scene.setState({ viewPanel: 'panel-1' });

    session.exit();
    scene.setState({ viewPanel: undefined });
    await Promise.resolve();

    expect(getDashboardMode(scene.state)).toBe('edit');
    expect(scene.getComposerSession()).toBeUndefined();
  });

  it('clears the tool when the dashboard cannot go back into Composer', async () => {
    const scene = setup();
    const session = enterWithoutTool(scene);
    const tools: Array<string | null> = [];
    session.onToolChange((tool) => tools.push(tool));
    session.setTool('select');
    scene.urlSync?.updateFromUrl({ editview: 'settings' });
    await waitFor(() => expect(scene.state.editview).toBeDefined());
    jest.spyOn(scene.state.layoutOrchestrator, 'isDragging').mockReturnValue(true);

    scene.urlSync?.updateFromUrl({ editview: null });
    await Promise.resolve();

    expect(getDashboardMode(scene.state)).toBe('edit');
    expect(session.tool).toBeNull();
    expect(tools).toEqual(['select', null]);
    expect(scene.getComposerSession()).toBe(session);
  });

  it('selects and clears a tool over an expanded panel, which stays expanded with its pane open', () => {
    const scene = setup();
    const session = enterWithoutTool(scene, 'view');
    scene.setState({ viewPanel: 'panel-1' });
    const pane = new ViewPanelSidePane({ panelRef: findVizPanelByKey(scene, 'panel-1')!.getRef() });
    scene.state.sidebar.openPane(pane);

    session.setTool('select');
    expect(getDashboardMode(scene.state)).toBe('composer');
    expect(session.tool).toBe('select');
    expect(scene.state.viewPanel).toBe('panel-1');
    expect(scene.state.sidebar.state.openPane).toBe(pane);

    session.setTool(null);
    expect(getDashboardMode(scene.state)).toBe('view');
    expect(scene.state.viewPanel).toBe('panel-1');
    expect(scene.state.sidebar.state.openPane).toBe(pane);
    expect(session.signal.aborted).toBe(false);
  });

  it('keeps the tool when a panel is expanded from the dashboard', () => {
    const scene = setup();
    const session = enterWithoutTool(scene);
    session.setTool('select');

    scene.setState({ viewPanel: 'panel-1' });

    expect(getDashboardMode(scene.state)).toBe('composer');
    expect(session.tool).toBe('select');
  });

  it('keeps no tool when the dashboard cannot enter Composer now', () => {
    const scene = setup();
    const session = enterWithoutTool(scene);
    jest.spyOn(scene.state.layoutOrchestrator, 'isDragging').mockReturnValue(true);

    session.setTool('select');

    expect(session.tool).toBeNull();
    expect(getDashboardMode(scene.state)).toBe('edit');
  });

  it('picks nothing with no tool, and cancels a pending pick when the tool is cleared', async () => {
    const session = enterWithoutTool(setup());
    await expect(session.pickElement(live())).resolves.toBeNull();

    session.setTool('select');
    const pending = session.pickElement(live());
    expect(session.getOverlayState().picking).toBe(true);

    session.setTool(null);
    await expect(pending).resolves.toBeNull();
    expect(session.getOverlayState().picking).toBe(false);
  });

  it('opens Editing for an Assistant edit over Viewing and keeps no tool', async () => {
    const scene = setup();
    const session = enterWithoutTool(scene, 'view');
    const changes: boolean[] = [];
    session.onCanWriteChange((canWrite) => changes.push(canWrite));
    expect(session.canWrite).toBe(false);

    const { spec, revision } = await retitled(session, 'Without a tool');
    const outcome = await session.applySpec(spec, { signal: live(), baseRevision: revision });

    expect(outcome.status).toBe('applied');
    expect(scene.state.title).toBe('Without a tool');
    expect(getDashboardMode(scene.state)).toBe('edit');
    expect(session.canWrite).toBe(true);
    expect(changes).toEqual([true]);
    expect(session.tool).toBeNull();
  });

  it('refuses a write prepared before another edit made outside Composer', async () => {
    const scene = setup();
    const session = enterWithoutTool(scene);
    const { spec, revision } = await retitled(session, 'Mine');

    const other = JSON.parse(getDashboardResourceText(scene)).spec;
    other.title = 'Theirs';
    await new DashboardMutationClient(scene).execute(
      { type: 'APPLY_SPEC', payload: { spec: other } },
      'grafana-assistant-app'
    );

    const outcome = await session.applySpec(spec, { signal: live(), baseRevision: revision });
    expect(outcome.status).toBe('stale');
    expect(scene.state.title).toBe('Theirs');
  });

  it.each([
    [
      'leaving Editing',
      (scene: DashboardScene) => scene.exitEditMode({ skipConfirm: true, restoreInitialState: true }),
    ],
    ['staying in Editing', (scene: DashboardScene) => scene.discardChangesAndKeepEditing()],
  ])('refuses a write read before a discard %s', async (_, discard) => {
    const scene = setup();
    const session = enterWithoutTool(scene);
    const first = await retitled(session, 'Through Composer');
    expect((await session.applySpec(first.spec, { signal: live(), baseRevision: first.revision })).status).toBe(
      'applied'
    );
    const { spec, revision } = await session.readSpec();

    discard(scene);
    expect(scene.state.title).toBe('Original title');

    const outcome = await session.applySpec(spec, { signal: live(), baseRevision: revision });
    expect(outcome.status).toBe('stale');
    expect(scene.state.title).toBe('Original title');
    expect(session.signal.aborted).toBe(false);
  });

  it.each<[string, 'view' | 'edit', (scene: DashboardScene) => void]>([
    [
      'the panel editor',
      'edit',
      (scene) => scene.setState({ editPanel: buildPanelEditScene(findVizPanelByKey(scene, 'panel-1')!) }),
    ],
    ['settings', 'edit', (scene) => scene.urlSync?.updateFromUrl({ editview: 'settings' })],
    ['a plan over Viewing', 'view', (scene) => scene.setState({ planning: PLAN_PREVIEW })],
    ['a plan over Editing', 'edit', (scene) => scene.setState({ planning: PLAN_PREVIEW })],
  ])('refuses an Assistant write while %s is open', async (_, from, open) => {
    const scene = setup();
    const session = enterWithoutTool(scene, from);
    open(scene);
    // Read after opening, so the write is refused for what is open and not as stale.
    const { spec, revision } = await retitled(session, 'Blocked');

    expect(session.canWrite).toBe(false);
    expect(scene.canComposerWrite()).toBe(false);
    const outcome = await session.applySpec(spec, { signal: live(), baseRevision: revision });

    expect(outcome.status).toBe('denied');
    expect(scene.state.title).toBe('Original title');
    expect(scene.getComposerSession()).toBe(session);
  });

  it('ends with exit, leaving Composer and the dashboard in the mode it is over', () => {
    const scene = setup();
    const session = enterWithoutTool(scene);
    session.setTool('select');

    session.exit();

    expect(session.signal.aborted).toBe(true);
    expect(session.signal.reason).toBe('plugin_exit');
    expect(getDashboardMode(scene.state)).toBe('edit');
    expect(scene.getComposerSession()).toBeUndefined();
    expect(canEnterComposer(scene)).toEqual({ ok: true });
  });

  it.each(['view', 'edit'] as const)(
    'leaves an Assistant write through the Mutation API over %s as it is without Composer, staying open',
    async (from) => {
      const write = async (scene: DashboardScene) => {
        const spec = JSON.parse(getDashboardResourceText(scene)).spec;
        spec.title = 'Assistant mutation';
        return new DashboardMutationClient(scene).execute(
          { type: 'APPLY_SPEC', payload: { spec } },
          'grafana-assistant-app'
        );
      };
      const plain = setup();
      if (from === 'edit') {
        plain.setDashboardMode('edit');
      }
      expect((await write(plain)).success).toBe(true);
      const withoutComposer = getDashboardMode(plain.state);
      deactivate();

      const scene = setup();
      const session = enterWithoutTool(scene, from);
      expect((await write(scene)).success).toBe(true);

      expect(scene.state.title).toBe('Assistant mutation');
      expect(getDashboardMode(scene.state)).toBe(withoutComposer);
      // Composer's flag is on in both, so an Assistant edit over Viewing opens Editing, not Agent editing.
      expect(withoutComposer).toBe('edit');
      expect(scene.getComposerSession()).toBe(session);
      expect(session.tool).toBeNull();
      expect(session.signal.aborted).toBe(false);
    }
  );

  it('ends when the scene deactivates, named as navigation', () => {
    const scene = setup();
    const session = enterWithoutTool(scene);

    deactivate();
    deactivate = () => {};

    expect(session.signal.reason).toBe('navigation');
    expect(scene.getComposerSession()).toBeUndefined();
  });

  it('marks an edit period as Composer use only once a tool is selected', () => {
    const ended = jest.spyOn(DashboardInteractions, 'editPeriodEnded');
    try {
      const scene = setup();
      const session = enterWithoutTool(scene);
      scene.exitEditMode({ skipConfirm: true });
      expect(ended).toHaveBeenLastCalledWith(expect.objectContaining({ composer_used: false }));

      scene.setDashboardMode('edit');
      session.setTool('select');
      session.setTool(null);
      scene.exitEditMode({ skipConfirm: true });
      expect(ended).toHaveBeenLastCalledWith(expect.objectContaining({ composer_used: true }));
    } finally {
      ended.mockRestore();
    }
  });
});
