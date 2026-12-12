import { act, render, screen, userEvent } from 'test/test-utils';

import { getPanelPlugin } from '@grafana/data/test';
import { config, setPluginImportUtils } from '@grafana/runtime';
import { SceneRefreshPicker, SceneTimePicker, SceneTimeRange } from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { appEvents } from 'app/core/app_events';
import {
  type ExtensionSidebarContextType,
  useExtensionSidebarContext,
} from 'app/core/components/AppChrome/ExtensionSidebar/ExtensionSidebarProvider';
import {
  getEffectiveExtensionSidebarPresentation,
  isExtensionSidebarFloatingOverridden,
  resetExtensionSidebarPresentationForTests,
  setExtensionSidebarPresentation,
} from 'app/core/components/AppChrome/ExtensionSidebar/extensionSidebarLayout';
import { getComponentIdFromComponentMeta } from 'app/core/components/AppChrome/ExtensionSidebar/extensionSidebarUtils';
import { contextSrv } from 'app/core/services/context_srv';
import {
  addComposerEnterRequestListener,
  getPendingComposerEnterTarget,
  getSupportedComposerResources,
  resetComposerEnterRequestsForTests,
  PENDING_REQUEST_TTL_MS,
  settleComposerEnterRequest,
} from 'app/features/dashboard-scene/composer/composerEntryRequests';
import { composerApi } from 'app/features/plugins/components/restrictedGrafanaApis/composer/composerApi';
import { OpenExtensionSidebarEvent } from 'app/types/events';

import { enterNotebookComposer } from '../composer/NotebookComposerDocument';
import { setRouteNotebook } from '../composer/notebookComposerAccess';
import { NOTEBOOKS_FLAG } from '../mutation-api/test-utils';

import { NotebookEditToggle } from './NotebookEditToggle';
import { NotebookEmbeddedHost } from './NotebookEmbeddedContext';
import { NotebookScene } from './NotebookScene';
import { NotebookCellItem } from './layout-notebook/NotebookCellItem';
import { NotebookLayoutManager } from './layout-notebook/NotebookLayoutManager';

// The Assistant's sidebar: the plugin that may float.
const sidebarPresentation = () => getEffectiveExtensionSidebarPresentation('grafana-assistant-app');

jest.mock('app/core/components/AppChrome/ExtensionSidebar/ExtensionSidebarProvider', () => ({
  ...jest.requireActual('app/core/components/AppChrome/ExtensionSidebar/ExtensionSidebarProvider'),
  useExtensionSidebarContext: jest.fn(),
}));

setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: () => undefined,
});

const ASSISTANT = 'grafana-assistant-app';
const TITLE = 'Grafana Assistant';
const TARGET = { resource: 'notebook', uid: 'nb-toggle' } as const;
const cleanups: Array<() => void> = [];

function sidebarContext(assistant: 'available' | 'missing', docked = false): ExtensionSidebarContextType {
  return {
    isOpen: docked,
    dockedComponentId: docked ? getComponentIdFromComponentMeta(ASSISTANT, TITLE) : undefined,
    setDockedComponentId: jest.fn(),
    availableComponents:
      assistant === 'available'
        ? new Map([[ASSISTANT, { addedComponents: [{ title: TITLE, targets: [], description: '' }], addedLinks: [] }]])
        : new Map(),
    extensionSidebarWidth: 300,
    setExtensionSidebarWidth: jest.fn(),
    extensionSidebarHeight: 280,
    setExtensionSidebarHeight: jest.fn(),
    floatingExtensionSidebarWidth: 480,
    setFloatingExtensionSidebarWidth: jest.fn(),
    floatingHeightOptions: null,
    floatingExtensionSidebarHeight: undefined,
    setFloatingExtensionSidebarHeight: jest.fn(),
    presentation: 'docked',
    dockSide: 'right',
    floatingHidden: false,
  };
}

/** Assistant listening for entry requests on dashboards and notebooks. */
let assistant: jest.Mock;
let stopAssistant = () => {};

beforeEach(() => {
  assistant = jest.fn();
  stopAssistant = addComposerEnterRequestListener(assistant, { resources: ['dashboard', 'notebook'] });
  cleanups.push(() => stopAssistant());
  setTestFlags({ [NOTEBOOKS_FLAG]: true, 'grafana.notebookComposer': true });
  jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  jest.mocked(useExtensionSidebarContext).mockReturnValue(sidebarContext('available'));
});

afterEach(() => {
  cleanups.splice(0).forEach((cleanup) => cleanup());
  resetComposerEnterRequestsForTests();
  resetExtensionSidebarPresentationForTests();
  jest.useRealTimers();
  jest.restoreAllMocks();
  setTestFlags({});
});

function notebook({ isDraft = false }: { isDraft?: boolean } = {}) {
  const scene = new NotebookScene({
    title: 'Toggle',
    uid: 'nb-toggle',
    isDraft,
    body: new NotebookLayoutManager({
      cells: [
        new NotebookCellItem({
          elementName: 'intro',
          source: 'user',
          content: { kind: 'Markdown', spec: { text: 'Hello' } },
        }),
      ],
    }),
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
    timePicker: new SceneTimePicker({}),
    refreshPicker: new SceneRefreshPicker({}),
  });
  cleanups.push(scene.activate());
  cleanups.push(setRouteNotebook(scene));
  return scene;
}

type ModeLabel = 'Viewing' | 'Editing';

const modeButton = (mode?: ModeLabel) =>
  screen.getByRole('button', { name: mode ? `Notebook mode: ${mode}` : /^Notebook mode:/ });
const modeOption = (mode: ModeLabel) => screen.queryByRole('menuitemradio', { name: new RegExp(`^${mode}`) });
const assistantButton = () => screen.queryByRole('button', { name: 'Select for Assistant' });
const toggleAssistant = (user: ReturnType<typeof userEvent.setup>) =>
  user.click(screen.getByRole('button', { name: 'Select for Assistant' }));

async function openModeMenu(user: ReturnType<typeof userEvent.setup>) {
  if (!screen.queryByRole('menu', { name: 'Notebook mode' })) {
    await user.click(modeButton());
  }
}

async function chooseMode(user: ReturnType<typeof userEvent.setup>, mode: ModeLabel) {
  await openModeMenu(user);
  await user.click(screen.getByRole('menuitemradio', { name: new RegExp(`^${mode}`) }));
}

describe('Assistant selection beside the notebook mode switch', () => {
  it('offers Assistant selection separately from Viewing and Editing', async () => {
    const { user } = render(<NotebookEditToggle notebook={notebook()} />);

    expect(assistantButton()).toHaveAttribute('aria-pressed', 'false');
    await openModeMenu(user);

    expect(screen.getAllByRole('menuitemradio').map((option) => option.textContent)).toEqual([
      'ViewingView and explore the notebook.',
      'EditingEdit text and panels.',
    ]);
  });

  it.each([
    ['its toggle is off', () => setTestFlags({ [NOTEBOOKS_FLAG]: true })],
    [
      'Assistant has not registered',
      () => jest.mocked(useExtensionSidebarContext).mockReturnValue(sidebarContext('missing')),
    ],
  ])('is left out while %s, leaving Viewing and Editing', async (_, arrange) => {
    arrange();
    const { user } = render(<NotebookEditToggle notebook={notebook()} />);
    expect(assistantButton()).not.toBeInTheDocument();
    await openModeMenu(user);

    expect(modeOption('Viewing')).toBeInTheDocument();
    expect(modeOption('Editing')).toBeInTheDocument();
  });

  it('follows the document types Assistant listens for', () => {
    // Assistant registered without options: dashboards only.
    stopAssistant();
    let stop = addComposerEnterRequestListener(jest.fn());
    render(<NotebookEditToggle notebook={notebook()} />);
    expect(assistantButton()).not.toBeInTheDocument();

    act(() => {
      stop();
      stop = addComposerEnterRequestListener(jest.fn(), { resources: ['dashboard', 'notebook'] });
    });
    expect(assistantButton()).toBeInTheDocument();

    // Registered again with a narrower list: the notebook option goes.
    act(() => {
      stop();
      stop = addComposerEnterRequestListener(jest.fn(), { resources: ['dashboard'] });
    });
    expect(assistantButton()).not.toBeInTheDocument();

    act(() => {
      stop();
      stop = addComposerEnterRequestListener(jest.fn(), { resources: ['notebook'] });
    });
    expect(assistantButton()).toBeInTheDocument();

    // Nothing listens.
    act(() => stop());
    expect(assistantButton()).not.toBeInTheDocument();
    expect(modeButton('Viewing')).toBeInTheDocument();
  });

  it('is left out on a fresh page before Assistant registers, where only dashboards are assumed', async () => {
    const original = {
      allow: config.bootData.settings.pluginRestrictedAPIsAllowList,
    };
    cleanups.push(() => {
      config.bootData.settings.pluginRestrictedAPIsAllowList = original.allow;
    });
    stopAssistant();
    resetComposerEnterRequestsForTests();
    setTestFlags({
      [NOTEBOOKS_FLAG]: true,
      'grafana.notebookComposer': true,
      dashboardNewLayouts: true,
      'grafana.dashboardPreviewMode': true,
      'grafana.dashboardComposer': true,
    });
    config.bootData.settings.pluginRestrictedAPIsAllowList = { composer: [ASSISTANT] };

    const { user } = render(<NotebookEditToggle notebook={notebook()} />);
    expect(getSupportedComposerResources()).toEqual(['dashboard']);
    expect(assistantButton()).not.toBeInTheDocument();
    await openModeMenu(user);
    expect(modeOption('Editing')).toBeInTheDocument();
  });

  it('is left out for an unsaved notebook', async () => {
    const { user } = render(<NotebookEditToggle notebook={notebook({ isDraft: true })} />);
    expect(assistantButton()).not.toBeInTheDocument();
    await openModeMenu(user);
    expect(modeOption('Editing')).toBeInTheDocument();
  });

  it('is left out where a host such as the Assistant canvas draws the notebook', async () => {
    const { user } = render(
      <NotebookEmbeddedHost>
        <NotebookEditToggle notebook={notebook()} />
      </NotebookEmbeddedHost>
    );
    expect(assistantButton()).not.toBeInTheDocument();
    await openModeMenu(user);
    expect(modeOption('Editing')).toBeInTheDocument();
  });

  it('opens a closed Assistant sidebar already floating and hands the request to Assistant', async () => {
    const originalPublish = appEvents.publish.bind(appEvents);
    const layoutWhenOpened: string[] = [];
    const publish = jest.spyOn(appEvents, 'publish').mockImplementation((event) => {
      if (event instanceof OpenExtensionSidebarEvent) {
        layoutWhenOpened.push(sidebarPresentation());
      }
      originalPublish(event);
    });
    const { user } = render(<NotebookEditToggle notebook={notebook()} />);

    await toggleAssistant(user);

    const opened = publish.mock.calls
      .map(([event]) => event)
      .filter((event) => event instanceof OpenExtensionSidebarEvent);
    expect(opened.map((event) => event.payload)).toEqual([{ pluginId: ASSISTANT, componentTitle: TITLE }]);
    // The request floats the sidebar before it opens (the floating flag is off here).
    expect(layoutWhenOpened).toEqual(['floating']);
    expect(assistant).toHaveBeenCalledWith(TARGET, { assistantEdit: false });
    expect(sidebarPresentation()).toBe('floating');
  });

  it('keeps the mode visible while opening and shows Assistant selection is active', async () => {
    const scene = notebook();
    const { user } = render(<NotebookEditToggle notebook={scene} />);

    await toggleAssistant(user);
    expect(modeButton('Viewing')).toBeInTheDocument();
    expect(assistantButton()).toHaveAttribute('aria-busy', 'true');
    expect(scene.state.isComposing).toBeFalsy();

    await act(async () => {
      await composerApi.enter(TARGET);
    });

    expect(scene.state.isComposing).toBe(true);
    expect(modeButton('Viewing')).toBeInTheDocument();
    expect(assistantButton()).toHaveAttribute('aria-pressed', 'true');
  });

  it('falls back to the mode the notebook is in when entering fails', async () => {
    const scene = notebook();
    const { user } = render(<NotebookEditToggle notebook={scene} />);
    await chooseMode(user, 'Editing');
    await toggleAssistant(user);
    expect(modeButton('Editing')).toBeInTheDocument();
    expect(assistantButton()).toHaveAttribute('aria-busy', 'true');

    act(() => settleComposerEnterRequest(TARGET.uid));

    expect(modeButton('Editing')).toBeInTheDocument();
    expect(scene.state.isEditing).toBe(true);
  });

  it('falls back to the previous mode when nobody takes the request within the expiry', async () => {
    jest.useFakeTimers();
    render(<NotebookEditToggle notebook={notebook()} />);
    const user = userEvent.setup({ advanceTimers: jest.advanceTimersByTime });

    await toggleAssistant(user);
    expect(assistantButton()).toHaveAttribute('aria-busy', 'true');
    expect(sidebarPresentation()).toBe('floating');
    act(() => jest.advanceTimersByTime(PENDING_REQUEST_TTL_MS + 1));

    expect(modeButton('Viewing')).toBeInTheDocument();
    expect(getPendingComposerEnterTarget()).toBeUndefined();
    expect(sidebarPresentation()).toBe('docked');
  });

  it('falls back at once, and docks the sidebar again, when Assistant declines the request', async () => {
    stopAssistant();
    const decline = jest.fn(() => false);
    stopAssistant = addComposerEnterRequestListener(decline, { resources: ['notebook'] });
    const { user } = render(<NotebookEditToggle notebook={notebook()} />);

    await toggleAssistant(user);

    expect(decline).toHaveBeenCalledWith(TARGET, { assistantEdit: false });
    expect(modeButton('Viewing')).toBeInTheDocument();
    expect(getPendingComposerEnterTarget()).toBeUndefined();
    expect(sidebarPresentation()).toBe('docked');
  });

  it('withdraws a waiting request when the user presses the Assistant button again', async () => {
    const { user } = render(<NotebookEditToggle notebook={notebook()} />);
    await toggleAssistant(user);
    await toggleAssistant(user);

    expect(modeButton('Viewing')).toBeInTheDocument();
    expect(getPendingComposerEnterTarget()).toBeUndefined();
  });

  it('still hands the request over, docked, when the user docks the sidebar while it waits', async () => {
    const { user } = render(<NotebookEditToggle notebook={notebook()} />);
    await toggleAssistant(user);

    setExtensionSidebarPresentation('docked');

    expect(sidebarPresentation()).toBe('docked');
    // What composerApi.enter reads to keep the session docked.
    expect(isExtensionSidebarFloatingOverridden()).toBe(false);
    expect(assistant).toHaveBeenCalledWith(TARGET, { assistantEdit: false });
    expect(getPendingComposerEnterTarget()).toEqual(TARGET);
  });

  it('asks a listening Assistant straight away, without entering Composer itself', async () => {
    jest.mocked(useExtensionSidebarContext).mockReturnValue(sidebarContext('available', true));
    const scene = notebook();
    const { user } = render(<NotebookEditToggle notebook={scene} />);
    await toggleAssistant(user);

    expect(assistant).toHaveBeenCalledTimes(1);
    expect(assistant).toHaveBeenCalledWith(TARGET, { assistantEdit: false });
    expect(scene.state.isComposing).toBeFalsy();
  });

  it('ends a request Assistant has not acted on when the notebook goes away', async () => {
    const scene = new NotebookScene({
      title: 'Leaving',
      uid: 'nb-toggle',
      body: new NotebookLayoutManager({ cells: [] }),
      $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
      timePicker: new SceneTimePicker({}),
      refreshPicker: new SceneRefreshPicker({}),
    });
    const deactivate = scene.activate();
    cleanups.push(setRouteNotebook(scene));
    const { user } = render(<NotebookEditToggle notebook={scene} />);
    await toggleAssistant(user);
    expect(sidebarPresentation()).toBe('floating');

    act(() => deactivate());

    expect(getPendingComposerEnterTarget()).toBeUndefined();
    expect(sidebarPresentation()).toBe('docked');
  });

  it('marks Assistant selection active when Assistant opens it itself', () => {
    const scene = notebook();
    render(<NotebookEditToggle notebook={scene} />);
    expect(modeButton('Viewing')).toBeInTheDocument();

    act(() => {
      enterNotebookComposer(scene);
    });

    expect(modeButton('Viewing')).toBeInTheDocument();
    expect(assistantButton()).toHaveAttribute('aria-pressed', 'true');
  });

  it.each([
    ['Viewing', false],
    ['Editing', true],
  ] as const)('keeps the session while changing modes and returns to %s on close', async (name, editing) => {
    const scene = notebook();
    const session = enterNotebookComposer(scene);
    const { user } = render(<NotebookEditToggle notebook={scene} />);
    await chooseMode(user, name);
    act(() => session.setPointerEditing?.(true));

    expect(session.signal.aborted).toBe(false);
    expect(scene.state.isComposing).toBe(true);
    expect(Boolean(scene.state.isEditing)).toBe(editing);
    expect(modeButton(name)).toBeInTheDocument();

    await toggleAssistant(user);

    expect(session.signal.aborted).toBe(true);
    expect(scene.state.isComposing).toBe(false);
    expect(Boolean(scene.state.isEditing)).toBe(editing);
    expect(modeButton(name)).toBeInTheDocument();
  });
});
