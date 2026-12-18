import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TestProvider } from 'test/helpers/TestProvider';

import { selectors } from '@grafana/e2e-selectors';
import { locationService } from '@grafana/runtime';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { resetExtensionSidebarPresentationForTests } from 'app/core/components/AppChrome/ExtensionSidebar/extensionSidebarLayout';
import { contextSrv } from 'app/core/services/context_srv';
import { AnnoKeyManagerKind, ManagerKind } from 'app/features/apiserver/types';
import { AccessControlAction } from 'app/types/accessControl';

import { ComposerSession } from '../composer/ComposerSession';
import { addComposerEnterRequestListener, resetComposerEnterRequestsForTests } from '../composer/composerEntryRequests';
import { SaveDashboardDrawer } from '../saving/SaveDashboardDrawer';
import { transformSaveModelToScene } from '../serialization/transformSaveModelToScene';

import { DashboardModePicker } from './DashboardModePicker';
import { type DashboardScene } from './DashboardScene';
import { getDashboardMode, getPickerMode } from './dashboardModes';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
}));

jest.mock('../saving/createDetectChangesWorker', () => ({
  createWorker: () => ({ postMessage: jest.fn(), terminate: jest.fn(), onmessage: null }),
}));

const FLAGS = { dashboardNewLayouts: true, 'grafana.dashboardPreviewMode': true, 'grafana.dashboardComposer': true };

let deactivate = () => {};
/** Assistant listening for entry requests, on dashboards only (registered without options). */
let assistant: jest.Mock;
let stopAssistant = () => {};

beforeEach(() => {
  assistant = jest.fn();
  stopAssistant = addComposerEnterRequestListener(assistant);
  setTestFlags(FLAGS);
  locationService.replace('/d/picker-test');
});

afterEach(() => {
  stopAssistant();
  deactivate();
  deactivate = () => {};
  resetComposerEnterRequestsForTests();
  resetExtensionSidebarPresentationForTests();
  setTestFlags({});
  jest.restoreAllMocks();
});

function renderPicker(configure?: (scene: DashboardScene) => void) {
  const scene = transformSaveModelToScene({
    dashboard: {
      title: 'Picker',
      uid: 'picker-test',
      version: 1,
      schemaVersion: 39,
      panels: [{ id: 1, type: 'text', title: 'Notes', gridPos: { x: 0, y: 0, w: 12, h: 8 } }],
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
    meta: { canEdit: true, canSave: true },
  });
  deactivate = scene.activate();
  configure?.(scene);
  render(
    <TestProvider>
      <DashboardModePicker dashboard={scene} />
    </TestProvider>
  );
  return { scene, user: userEvent.setup() };
}

async function openPicker(configure?: (scene: DashboardScene) => void) {
  const rendered = renderPicker(configure);
  await rendered.user.click(screen.getByRole('button', { name: /^Dashboard mode:/ }));
  return rendered;
}

const composerItem = () => screen.queryByRole('button', { name: 'Composer', hidden: true });

it('renders nothing when dashboard preview mode is off', () => {
  setTestFlags({ ...FLAGS, 'grafana.dashboardPreviewMode': false });
  renderPicker();
  expect(screen.queryByRole('button', { name: /^Dashboard mode:/ })).not.toBeInTheDocument();
});

it('when a panel is expanded, a tool turns Composer on and off without leaving panel view', () => {
  const { scene } = renderPicker((dashboard) => dashboard.urlSync?.updateFromUrl({ viewPanel: 'panel-1' }));
  let session: ComposerSession | undefined;
  act(() => {
    session = ComposerSession.enter(scene, { optionalTool: true });
  });
  expect(screen.queryByRole('button', { name: /^Dashboard mode:/ })).not.toBeInTheDocument();

  act(() => session?.setTool('select'));
  expect(getDashboardMode(scene.state)).toBe('composer');
  expect(scene.state.viewPanel).toBe('panel-1');
  expect(screen.getByRole('button', { name: 'Dashboard mode: Viewing' })).toBeInTheDocument();

  act(() => session?.setTool(null));
  expect(getDashboardMode(scene.state)).toBe('view');
  expect(scene.state.viewPanel).toBe('panel-1');
  expect(screen.queryByRole('button', { name: /^Dashboard mode:/ })).not.toBeInTheDocument();
});

it('when a panel is expanded, switches Composer to Editing from the mode dropdown shown while a tool is selected', async () => {
  const { scene, user } = renderPicker((dashboard) => dashboard.urlSync?.updateFromUrl({ viewPanel: 'panel-1' }));
  act(() => {
    ComposerSession.enter(scene, { optionalTool: true }).setTool('select');
  });

  await user.click(screen.getByRole('button', { name: 'Dashboard mode: Viewing' }));
  await user.click(screen.getByRole('menuitemradio', { name: /Editing/ }));

  expect(getDashboardMode(scene.state)).toBe('composer');
  expect(getPickerMode(scene.state)).toBe('edit');
  expect(scene.state.viewPanel).toBe('panel-1');
});

it('no longer lists Composer in the mode menu', async () => {
  await openPicker();
  expect(screen.getAllByRole('menuitemradio').map((item) => item.textContent)).toEqual([
    'ViewingView and explore the dashboard.',
    'EditingManually edit panels, layout, and settings.',
  ]);
});

// Assistant's tools bar turns Composer on and off.
it('offers no Composer button, in Composer or out of it', () => {
  const { scene } = renderPicker();
  expect(screen.getByRole('button', { name: 'Dashboard mode: Viewing' })).toBeInTheDocument();
  expect(composerItem()).not.toBeInTheDocument();

  act(() => {
    ComposerSession.enter(scene, { optionalTool: true }).setTool('select');
  });

  expect(getDashboardMode(scene.state)).toBe('composer');
  expect(composerItem()).not.toBeInTheDocument();
});

it('switches Viewing to Editing with no tool as it does without Composer, keeping the session', async () => {
  const { user, scene } = await openPicker((dashboard) => {
    ComposerSession.enter(dashboard, { optionalTool: true });
  });

  await user.click(screen.getByRole('menuitemradio', { name: /Editing/ }));

  expect(getDashboardMode(scene.state)).toBe('edit');
  expect(scene.getComposerSession()?.signal.aborted).toBe(false);
});

describe('the mode menu', () => {
  it('exposes e2e selectors for the picker button and the mode options', async () => {
    await openPicker();

    expect(screen.getByTestId(selectors.components.NavToolbar.editDashboard.modePickerButton)).toBe(
      screen.getByRole('button', { name: /^Dashboard mode:/, hidden: true })
    );
    expect(screen.getByTestId(selectors.components.NavToolbar.editDashboard.modeViewingOption)).toBe(
      screen.getByRole('menuitemradio', { name: /Viewing/ })
    );
    expect(screen.getByTestId(selectors.components.NavToolbar.editDashboard.modeEditingOption)).toBe(
      screen.getByRole('menuitemradio', { name: /Editing/ })
    );
  });

  it('switches Viewing to Editing while Composer is available, without asking Assistant', async () => {
    const { user, scene } = await openPicker();

    await user.click(screen.getByRole('menuitemradio', { name: /Editing/ }));

    expect(getDashboardMode(scene.state)).toBe('edit');
    expect(assistant).not.toHaveBeenCalled();
  });

  it('switches Viewing to Editing while Composer is off', async () => {
    setTestFlags({ ...FLAGS, 'grafana.dashboardComposer': false });
    const { user, scene } = await openPicker();

    await user.click(screen.getByRole('menuitemradio', { name: /Editing/ }));

    expect(getDashboardMode(scene.state)).toBe('edit');
  });

  it('switches Editing to Viewing', async () => {
    const { user, scene } = await openPicker((dashboard) => dashboard.setDashboardMode('edit', 'picker'));

    await user.click(screen.getByRole('menuitemradio', { name: /Viewing/ }));

    expect(getDashboardMode(scene.state)).toBe('view');
  });
});

describe('while Composer is active', () => {
  let session: ComposerSession;
  const enterComposer =
    (from: 'view' | 'edit', { dirty = false, paused = false } = {}) =>
    (scene: DashboardScene) => {
      if (from === 'edit') {
        scene.setDashboardMode('edit', 'picker');
      }
      session = ComposerSession.enter(scene);
      if (dirty) {
        scene.setState({ isDirty: true, title: 'Unsaved title' });
      }
      if (paused) {
        session.setPaused(true);
      }
    };
  const mainButton = (mode: string) => screen.getByRole('button', { name: `Dashboard mode: ${mode}`, hidden: true });

  it.each([
    ['view', 'Viewing', 'icon-eye'],
    ['edit', 'Editing', 'icon-pen'],
  ] as const)('over %s, shows the mode it is over', async (from, label, icon) => {
    await openPicker(enterComposer(from));
    const button = mainButton(label);
    expect(within(button).getByTestId(icon)).toBeInTheDocument();
    expect(screen.getByRole('menuitemradio', { name: new RegExp(label) })).toBeChecked();
    expect(screen.queryByTestId('icon-ai-sparkle')).not.toBeInTheDocument();
  });

  it('switches to Editing and stays in Composer', async () => {
    const { user, scene } = await openPicker(enterComposer('view'));

    await user.click(screen.getByRole('menuitemradio', { name: /Editing/ }));

    expect(getDashboardMode(scene.state)).toBe('composer');
    expect(scene.state.isEditing).toBe(true);
    expect(session.canWrite).toBe(true);
    expect(session.signal.aborted).toBe(false);
    expect(mainButton('Editing')).toBeInTheDocument();
  });

  it('switches to Viewing without a prompt when nothing is unsaved, and stays in Composer', async () => {
    const { user, scene } = await openPicker(enterComposer('edit'));

    await user.click(screen.getByRole('menuitemradio', { name: /Viewing/ }));

    expect(screen.queryByRole('dialog', { name: 'Unsaved changes' })).not.toBeInTheDocument();
    expect(getDashboardMode(scene.state)).toBe('composer');
    expect(session.canWrite).toBe(false);
    expect(session.signal.aborted).toBe(false);
    expect(mainButton('Viewing')).toBeInTheDocument();
  });

  describe('switching to Viewing with unsaved changes', () => {
    async function chooseViewing() {
      const opened = await openPicker(enterComposer('edit', { dirty: true }));
      await opened.user.click(screen.getByRole('menuitemradio', { name: /Viewing/ }));
      expect(await screen.findByRole('dialog', { name: 'Unsaved changes' })).toBeInTheDocument();
      return opened;
    }

    describe('on a managed dashboard that cannot be edited', () => {
      let originalPermissions: typeof contextSrv.user.permissions;

      beforeEach(() => {
        originalPermissions = contextSrv.user.permissions;
        contextSrv.user.permissions = { [AccessControlAction.FoldersCreate]: true };
      });

      afterEach(() => {
        contextSrv.user.permissions = originalPermissions;
      });

      async function chooseViewingOnManagedDashboard() {
        const opened = await openPicker((dashboard) => {
          dashboard.setState({
            meta: { ...dashboard.state.meta, k8s: { annotations: { [AnnoKeyManagerKind]: ManagerKind.Plugin } } },
          });
          enterComposer('edit', { dirty: true })(dashboard);
        });
        await opened.user.click(screen.getByRole('menuitemradio', { name: /Viewing/ }));
        expect(await screen.findByRole('dialog', { name: 'Unsaved changes' })).toBeInTheDocument();
        return opened;
      }

      it('keeps the edits and stays over Editing when the prompt is cancelled', async () => {
        const { user, scene } = await chooseViewingOnManagedDashboard();

        await user.click(screen.getByRole('button', { name: 'Cancel' }));

        expect(mainButton('Editing')).toBeInTheDocument();
        expect(scene.state.title).toBe('Unsaved title');
      });

      it('discards the edits and switches Composer to Viewing on Discard', async () => {
        const { user, scene } = await chooseViewingOnManagedDashboard();

        await user.click(screen.getByRole('button', { name: 'Discard' }));

        expect(getDashboardMode(scene.state)).toBe('composer');
        expect(session.canWrite).toBe(false);
        expect(scene.state.title).toBe('Picker');
        expect(scene.state.isDirty).toBe(false);
        expect(scene.managedResourceCannotBeEdited()).toBe(true);
      });

      it('offers a copy instead of a save over the original, and switches to Viewing once it is saved', async () => {
        const { user, scene } = await chooseViewingOnManagedDashboard();

        expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument();
        await user.click(screen.getByRole('button', { name: 'Save as copy' }));

        await waitFor(() => expect(scene.state.overlay).toBeInstanceOf(SaveDashboardDrawer));
        const drawer = scene.state.overlay as SaveDashboardDrawer;
        expect(drawer.state.saveAsCopy).toBe(true);
        expect(session.canWrite).toBe(true);

        act(() => drawer.state.onSaveSuccess?.());

        expect(session.canWrite).toBe(false);
        expect(mainButton('Viewing')).toBeInTheDocument();
      });

      it('offers no save when the user cannot create dashboards', async () => {
        contextSrv.user.permissions = {};
        await chooseViewingOnManagedDashboard();

        expect(screen.queryByRole('button', { name: 'Save as copy' })).not.toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument();
        expect(screen.getByRole('button', { name: 'Discard' })).toBeInTheDocument();
      });
    });

    it('stays in Composer over Editing with the changes when the prompt is cancelled', async () => {
      const { user, scene } = await chooseViewing();

      await user.click(screen.getByRole('button', { name: 'Cancel' }));

      expect(session.canWrite).toBe(true);
      expect(session.signal.aborted).toBe(false);
      expect(scene.state.title).toBe('Unsaved title');
    });

    it('discards the changes and switches Composer to Viewing on Discard', async () => {
      const { user, scene } = await chooseViewing();

      await user.click(screen.getByRole('button', { name: 'Discard' }));

      expect(getDashboardMode(scene.state)).toBe('composer');
      expect(session.canWrite).toBe(false);
      expect(session.signal.aborted).toBe(false);
      expect(scene.state.title).toBe('Picker');
      expect(scene.state.isDirty).toBe(false);
    });
  });

  describe('switching to Viewing while Assistant is running a turn', () => {
    async function chooseViewingMidTurn() {
      const opened = await openPicker(enterComposer('edit', { dirty: true, paused: true }));
      await opened.user.click(screen.getByRole('menuitemradio', { name: /Viewing/ }));
      expect(await screen.findByRole('dialog', { name: 'Switch to Viewing?' })).toBeInTheDocument();
      return opened;
    }

    it('keeps Composer writing when Keep working is chosen', async () => {
      const { user } = await chooseViewingMidTurn();

      await user.click(screen.getByRole('button', { name: 'Keep working' }));

      expect(session.canWrite).toBe(true);
      expect(session.signal.aborted).toBe(false);
    });

    it('stops Composer writing before asking to save or discard, keeping the session', async () => {
      const { user, scene } = await chooseViewingMidTurn();

      await user.click(screen.getByRole('button', { name: 'Stop and switch' }));

      // Assistant stops its turn once Composer can no longer write, whatever the save prompt then does.
      expect(session.canWrite).toBe(false);
      expect(await screen.findByRole('dialog', { name: 'Unsaved changes' })).toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: 'Discard' }));
      expect(getDashboardMode(scene.state)).toBe('composer');
      expect(scene.state.title).toBe('Picker');
      expect(session.signal.aborted).toBe(false);
    });
  });
});
