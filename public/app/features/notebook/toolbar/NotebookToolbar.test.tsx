import { createMemoryHistory } from 'history';
import { act, fireEvent, render, screen, waitFor, within } from 'test/test-utils';

import { selectors } from '@grafana/e2e-selectors';
import {
  HistoryWrapper,
  config,
  locationService,
  onInteraction,
  setEchoSrv,
  setLocationService,
} from '@grafana/runtime';
import { SceneRefreshPicker, SceneTimePicker, SceneTimeRange, VizPanel } from '@grafana/scenes';
import { useDeleteNotebookMutation } from 'app/api/clients/dashboard/v2beta1';
import { AppNotificationList } from 'app/core/components/AppNotifications/AppNotificationList';
import { contextSrv } from 'app/core/services/context_srv';
import { Echo } from 'app/core/services/echo/Echo';

import { NotebookAnalytics } from '../analytics/main';
import { duplicateNotebook } from '../api/notebookResource';
import {
  STUB_ATTACH_TESTID,
  STUB_DECLARE_TESTID,
  notebookIncidents,
  stubAttachForm,
  stubDeclareForm,
} from '../incidents/testHelpers';
import { useNotebookIncidents } from '../incidents/useNotebookIncidents';
import { getNotebookPageStateManager } from '../pages/NotebookPageStateManager';
import { NotebookEmbeddedHost } from '../scene/NotebookEmbeddedContext';
import { NotebookScene } from '../scene/NotebookScene';
import { NotebookCellItem } from '../scene/layout-notebook/NotebookCellItem';
import { NotebookLayoutManager } from '../scene/layout-notebook/NotebookLayoutManager';

import { NotebookToolbar } from './NotebookToolbar';

jest.mock('app/api/clients/dashboard/v2beta1', () => ({
  useDeleteNotebookMutation: jest.fn(),
}));
jest.mock('../api/notebookResource', () => ({
  ...jest.requireActual('../api/notebookResource'),
  duplicateNotebook: jest.fn(),
}));

// Stubbed because the notebook header reads its tag options from a facet on this module, which calls
// injectEndpoints on the real client as it loads - and the mock above does not provide one. The list
// page and the row menu stub it for the same reason.
jest.mock('../list/notebookSearchApi', () => ({}));
// Partial mock: this spies on exported, linkCopied and incidentActionClicked only. Every other real call the scene makes
// (editSessionStarted on entering edit mode, deleted on confirming one) keeps working.
jest.mock('../analytics/main', () => ({
  NotebookAnalytics: {
    ...jest.requireActual('../analytics/main').NotebookAnalytics,
    exported: jest.fn(),
    linkCopied: jest.fn(),
    incidentActionClicked: jest.fn(),
  },
}));

// Stubbed so each test states whether IRM is there. The rules themselves are covered in
// useNotebookIncidents.test.
jest.mock('../incidents/useNotebookIncidents', () => ({
  ...jest.requireActual('../incidents/useNotebookIncidents'),
  useNotebookIncidents: jest.fn(),
}));

const mockUseDeleteNotebookMutation = jest.mocked(useDeleteNotebookMutation);
const mockUseNotebookIncidents = jest.mocked(useNotebookIncidents);
const mockLinkCopied = jest.mocked(NotebookAnalytics.linkCopied);
const mockExported = jest.mocked(NotebookAnalytics.exported);
const mockIncidentActionClicked = jest.mocked(NotebookAnalytics.incidentActionClicked);

/** Whether IRM's exposed incident components are there for the toolbar to render. */
function setIrmAvailable(available: boolean) {
  const stubs = available
    ? { AttachToIncidentForm: stubAttachForm().Stub, DeclareIncidentForm: stubDeclareForm().Stub }
    : {};
  mockUseNotebookIncidents.mockReturnValue(notebookIncidents(stubs));
}

/** A stack exposing only the attach component, which is a button rather than a menu item. */
function setAttachOnly() {
  mockUseNotebookIncidents.mockReturnValue(notebookIncidents({ AttachToIncidentForm: stubAttachForm().Stub }));
}

/** Stands in for the delete mutation hook, whose result is awaited through `.unwrap()`. */
function setupDelete(unwrap: () => Promise<unknown> = async () => ({})) {
  const trigger = jest.fn().mockReturnValue({ unwrap });
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- only the trigger and isLoading are used
  mockUseDeleteNotebookMutation.mockReturnValue([trigger, { isLoading: false }] as unknown as ReturnType<
    typeof useDeleteNotebookMutation
  >);

  return trigger;
}

/**
 * Carries a real panel cell, not an empty layout. The export is the first caller of
 * transformNotebookSceneToSaveModel in production, so a scene with no cells would exercise the menu
 * without ever exercising the serializer or vizPanelToSchemaV2's constraints behind it.
 */
function buildScene() {
  return new NotebookScene({
    title: 'Q2 latency regression',
    uid: 'nb1',
    body: new NotebookLayoutManager({
      cells: [
        new NotebookCellItem({
          elementName: 'latency-panel',
          source: 'user',
          body: new VizPanel({ key: 'panel-1', title: 'p95 latency', pluginId: 'timeseries' }),
        }),
      ],
    }),
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
    timePicker: new SceneTimePicker({}),
    refreshPicker: new SceneRefreshPicker({}),
  });
}

describe('NotebookToolbar', () => {
  const originalLocationService = locationService;
  const originalAppUrl = config.appUrl;
  const originalIsSecureContext = window.isSecureContext;

  beforeEach(() => {
    // Outside a secure context copyTextToClipboard falls back to document.execCommand, which jsdom
    // does not implement — the copy would fail silently and never reach the clipboard stub.
    Object.assign(window, { isSecureContext: true });
    config.appUrl = 'https://host/';
    // Every render mounts the delete hook, including the tests that never delete anything.
    setupDelete();
    jest.mocked(duplicateNotebook).mockReset();
    setIrmAvailable(false);
  });

  afterEach(() => {
    Object.assign(window, { isSecureContext: originalIsSecureContext });
    setLocationService(originalLocationService);
    config.appUrl = originalAppUrl;
  });

  /**
   * Renders, then installs a location service that carries an orgId, so the copied link has the
   * shape it has in production.
   *
   * The order matters: the test wrapper builds its own HistoryWrapper and calls setLocationService
   * while rendering, so anything installed beforehand is discarded. notebookShareUrl reads the
   * service when the button is clicked, not at render, so setting it afterwards is enough.
   */
  function setup() {
    const scene = buildScene();
    const rendered = render(
      <>
        <AppNotificationList />
        <NotebookToolbar uid="nb1" scene={scene} />
      </>
    );

    const history = new HistoryWrapper(createMemoryHistory({ initialEntries: ['/'] }));
    history.setOrgIdGetter(() => 3);
    setLocationService(history);

    return { ...rendered, scene, history };
  }

  it('confirms duplication after opening a copy of the latest saved notebook', async () => {
    const hasPermission = jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    setEchoSrv(new Echo());
    const createdEvent = jest.fn();
    const unsubscribe = onInteraction('grafana_notebook_created', createdEvent);
    jest.mocked(duplicateNotebook).mockResolvedValueOnce({ uid: 'nb-copy', url: '/notebooks/nb-copy', cellCount: 3 });
    const { user, scene, history } = setup();
    const awaitPendingSave = jest.spyOn(scene.autosave, 'awaitPendingSave');

    await user.click(screen.getByRole('button', { name: 'More actions' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Duplicate' }));

    await waitFor(() => expect(history.getLocation().pathname).toBe('/notebooks/nb-copy'));
    expect(history.getLocation().search).toBe('?edit=true&orgId=3');
    expect(await screen.findByText('Notebook duplicated')).toBeInTheDocument();
    expect(awaitPendingSave).toHaveBeenCalledTimes(1);
    expect(duplicateNotebook).toHaveBeenCalledWith('nb1');
    expect(awaitPendingSave.mock.invocationCallOrder[0]).toBeLessThan(
      jest.mocked(duplicateNotebook).mock.invocationCallOrder[0]
    );
    unsubscribe();
    expect(createdEvent.mock.calls).toEqual([
      [
        {
          notebookUid: 'nb-copy',
          source: 'notebook_toolbar',
          cellCount: 3,
          creation_method: 'duplicate',
          schema_version: 1,
        },
      ],
    ]);
    hasPermission.mockRestore();
  });

  it('stays on the source and emits no creation event when duplication fails', async () => {
    const hasPermission = jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    setEchoSrv(new Echo());
    const createdEvent = jest.fn();
    const unsubscribe = onInteraction('grafana_notebook_created', createdEvent);
    jest.mocked(duplicateNotebook).mockRejectedValueOnce(new Error('Could not create copy'));
    const { user, history } = setup();

    await user.click(screen.getByRole('button', { name: 'More actions' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Duplicate' }));

    expect(await screen.findByText('Failed to duplicate notebook')).toBeInTheDocument();
    expect(screen.queryByText('Notebook duplicated')).not.toBeInTheDocument();
    expect(history.getLocation().pathname).toBe('/');
    unsubscribe();
    expect(createdEvent).not.toHaveBeenCalled();
    hasPermission.mockRestore();
  });

  it('hides duplication without create permission', async () => {
    const hasPermission = jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);
    const { user } = setup();

    await user.click(screen.getByRole('button', { name: 'More actions' }));
    expect(screen.queryByRole('menuitem', { name: 'Duplicate' })).not.toBeInTheDocument();
    hasPermission.mockRestore();
  });

  it('copies an absolute link to the notebook, not the in-app path', async () => {
    const { user } = setup();

    await user.click(screen.getByRole('button', { name: 'Copy link' }));

    // Both halves matter for a pasted link: the origin, or it is useless outside the app, and the
    // orgId, or it opens whichever org the reader happens to be in.
    expect(await navigator.clipboard.readText()).toBe('https://host/notebooks/nb1?orgId=3');
    expect(mockLinkCopied).toHaveBeenCalledWith('nb1', 'notebook_toolbar');
  });

  // An app notification, not ClipboardButton's inline toast: this button calls copyTextToClipboard
  // directly rather than going through ClipboardButton.
  it('confirms the copy, so the single click does not look like it did nothing', async () => {
    const { user } = setup();

    await user.click(screen.getByRole('button', { name: 'Copy link' }));

    expect(await screen.findByText('Link copied to clipboard')).toBeInTheDocument();
  });

  it('reports a failed copy rather than claiming success', async () => {
    const { user } = setup();

    // After render: userEvent installs its own clipboard stub during setup, which would replace this.
    const writeText = jest.fn().mockRejectedValue(new Error('NotAllowedError'));
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true, writable: true });
    // This mock isn't cleared between tests in this file, so an earlier successful copy would
    // otherwise still be sitting in its call history.
    mockLinkCopied.mockClear();

    await user.click(screen.getByRole('button', { name: 'Copy link' }));

    expect(await screen.findByText('Failed to copy link')).toBeInTheDocument();
    expect(screen.queryByText('Link copied to clipboard')).not.toBeInTheDocument();
    expect(mockLinkCopied).not.toHaveBeenCalled();
  });

  // Drives the whole path the PR made live: scene -> transformNotebookSceneToSaveModel ->
  // vizPanelToSchemaV2 -> markdown. Asserting on the menu alone would pass with the serializer broken.
  it('copies markdown built from the scene, panel and all', async () => {
    const { user } = setup();

    await user.click(screen.getByRole('button', { name: 'More actions' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Copy as Markdown' }));

    const markdown = await navigator.clipboard.readText();
    expect(markdown).toContain('# Q2 latency regression');
    expect(markdown).toContain('### p95 latency');
    expect(markdown).toContain('_timeseries panel_');
    expect(mockExported).toHaveBeenCalledWith('nb1', 'clipboard', 'notebook_toolbar');
  });

  // Export's actions are flattened directly into the kebab rather than nested under their own
  // "Export" submenu, so they read as top-level menu items.
  it('offers the export actions from the more actions menu', async () => {
    const { user } = setup();

    await user.click(screen.getByRole('button', { name: 'More actions' }));

    expect(await screen.findByRole('menuitem', { name: 'Copy as Markdown' })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: 'Download as .md' })).toBeInTheDocument();
  });

  // NotebookView.tsx's embed component (grafana/notebook-view/v1) renders this same toolbar for a
  // notebook that exists, but its contract only promises the edit toggle — not copy/export/delete,
  // whose Delete would navigate the whole embedding host to /notebooks on success.
  it('hides copy link and the kebab when embedded, keeping only the edit toggle', () => {
    const hasPermission = jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);

    render(
      <NotebookEmbeddedHost>
        <NotebookToolbar uid="nb1" scene={buildScene()} />
      </NotebookEmbeddedHost>
    );

    expect(screen.queryByRole('button', { name: 'Copy link' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'More actions' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Notebook mode:/ })).toBeInTheDocument();

    hasPermission.mockRestore();
  });

  // A draft embed (NotebookView.tsx's DraftNotebookView) never gets a uid, so it renders this
  // branch for its whole session — same embedded contract as the real actions above.
  it('hides the disabled copy link and kebab placeholders when embedded with no uid yet', () => {
    const hasPermission = jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);

    render(
      <NotebookEmbeddedHost>
        <NotebookToolbar scene={buildScene()} />
      </NotebookEmbeddedHost>
    );

    expect(screen.queryByRole('button', { name: 'Copy link' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'More actions' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Notebook mode:/ })).toBeInTheDocument();

    hasPermission.mockRestore();
  });

  describe('Delete', () => {
    beforeEach(() => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    });

    afterEach(() => {
      jest.restoreAllMocks();
    });

    /**
     * Renders with a scene the test keeps a handle on, so its autosave can be watched, and installs a
     * location service afterwards so the navigation can be read off it.
     *
     * Installed after the render for the same reason as in `setup` above: the test wrapper installs
     * its own while rendering, and the toolbar reads the service when the delete is confirmed rather
     * than at render, so a later one still wins.
     */
    function setupWithScene(extra?: React.ReactNode) {
      const scene = buildScene();
      const rendered = render(
        <>
          {extra}
          <NotebookToolbar uid="nb1" scene={scene} />
        </>
      );

      const history = new HistoryWrapper(createMemoryHistory({ initialEntries: ['/notebooks/nb1'] }));
      setLocationService(history);

      return { ...rendered, scene, history };
    }

    async function confirmDelete(user: ReturnType<typeof render>['user']) {
      await user.click(screen.getByRole('button', { name: 'More actions' }));
      await user.click(await screen.findByRole('menuitem', { name: 'Delete' }));
      await user.click(await screen.findByRole('button', { name: 'Delete' }));
    }

    it('deletes the notebook and leaves the page it was on', async () => {
      const trigger = setupDelete();
      const { user, history } = setupWithScene();

      await confirmDelete(user);

      await waitFor(() => {
        expect(trigger).toHaveBeenCalledWith({ name: 'nb1' });
      });
      await waitFor(() => {
        expect(history.getLocation().pathname).toBe('/notebooks');
      });
    });

    // The whole reason abandon exists. Autosave's teardown flushes, so a save still pending when the
    // page navigates away would be written back to a notebook the server has just removed - and it
    // has to be given up *before* the request, not after it comes back.
    // Autosave's teardown flushes, so a save still pending when the page navigates away would be
    // written back to a notebook the server has just removed. Giving up has to happen before we
    // leave - but only once the delete has actually landed, which is what the next test covers.
    it('gives up on saving once the delete has landed, before leaving the page', async () => {
      const trigger = setupDelete();
      const { user, scene, history } = setupWithScene();
      const abandon = jest.spyOn(scene.autosave, 'abandon');

      await confirmDelete(user);

      await waitFor(() => {
        expect(abandon).toHaveBeenCalledTimes(1);
      });
      expect(abandon.mock.invocationCallOrder[0]).toBeGreaterThan(trigger.mock.invocationCallOrder[0]);
      await waitFor(() => {
        expect(history.getLocation().pathname).toBe('/notebooks');
      });
    });

    /**
     * `abandon` is one-way: it latches a flag that `schedule` and `saveNow` both return early on, and
     * nothing clears it. Called before the request, a failed delete left the notebook on screen with
     * saving silently dead for the rest of the session - and the status forced to `idle`, so the UI
     * did not even report unsaved changes.
     */
    it('leaves saving alone when the delete fails, so the notebook is still editable', async () => {
      setupDelete(async () => {
        throw new Error('403');
      });
      const { user, scene } = setupWithScene();
      // Activated and editing, so autosave is actually watching for changes — a scene the toolbar
      // merely renders has never started its subscription and would look untouched either way.
      // Wrapped in act: the toolbar now renders the edit toggle, which subscribes to this state.
      let deactivate: () => void = () => {};
      act(() => {
        deactivate = scene.activate();
        scene.onEnterEditMode();
      });

      await confirmDelete(user);
      await waitFor(() => expect(screen.getByRole('button', { name: 'More actions' })).toBeInTheDocument());

      // The effect, not the call: an edit made after the failure still registers as unsaved work.
      // Latched, `schedule` returns early and the status stays `idle`, so nothing would ever be
      // written again and the UI would not say so either.
      act(() => scene.setState({ title: 'Edited after the failed delete' }));
      await waitFor(() => expect(scene.autosave.state.status).toBe('pending'));

      act(() => deactivate());
    });

    // The state manager caches scenes by uid, so a stale entry would rebuild the deleted notebook
    // from cache the next time this uid was opened rather than reporting it gone.
    it('drops the deleted notebook from the scene cache', async () => {
      setupDelete();
      const stateManager = getNotebookPageStateManager();
      const removeSceneCache = jest.spyOn(stateManager, 'removeSceneCache');
      const { user, scene } = setupWithScene();
      // The eviction subscription is wired when a scene enters the cache, which setupWithScene's
      // plain buildScene() never does on its own.
      stateManager.setSceneCacheForTests('nb1', scene);

      await confirmDelete(user);

      await waitFor(() => {
        expect(removeSceneCache).toHaveBeenCalledWith('nb1');
      });
    });

    it('stays on the notebook and says so when the delete fails', async () => {
      setupDelete(async () => {
        throw new Error('403');
      });
      const { user, history } = setupWithScene(<AppNotificationList />);

      await confirmDelete(user);

      expect(await screen.findByText('Failed to delete notebook')).toBeInTheDocument();
      // Navigating away from a notebook that is still there would look like the delete worked.
      expect(history.getLocation().pathname).toBe('/notebooks/nb1');
    });

    // The kebab still holds Export regardless, so it never disappears on its own.
    it('offers no delete at all to a user who cannot delete dashboards', async () => {
      setupDelete();
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);

      const { user } = setupWithScene();
      await user.click(screen.getByRole('button', { name: 'More actions' }));

      // Export is unaffected, so this is the delete permission being read and not a blanket denial.
      expect(await screen.findByRole('menuitem', { name: 'Copy as Markdown' })).toBeInTheDocument();
      expect(screen.queryByRole('menuitem', { name: 'Delete' })).not.toBeInTheDocument();
    });
  });

  describe('incident actions', () => {
    // Grouped rather than sitting in the toolbar: most notebooks are not incident-related.
    it('groups them behind an IRM submenu rather than a toolbar button', async () => {
      setIrmAvailable(true);
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);

      const { user } = setup();

      expect(screen.queryByRole('button', { name: /Attach to incident/ })).not.toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: 'More actions' }));

      expect(await screen.findByRole('menuitem', { name: /^IRM/ })).toBeInTheDocument();
    });

    it('offers nothing incident-related on a stack without IRM', async () => {
      setIrmAvailable(false);
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);

      const { user } = setup();
      await user.click(screen.getByRole('button', { name: 'More actions' }));

      expect(screen.queryByRole('menuitem', { name: /^IRM/ })).not.toBeInTheDocument();
      expect(await screen.findByRole('menuitem', { name: 'Delete' })).toBeInTheDocument();
    });

    // This case had no way in when the menu was gated on declare alone.
    it('opens the overflow menu for a stack exposing only attach, without delete permission', async () => {
      setAttachOnly();
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);

      const { user } = setup();
      await user.click(screen.getByRole('button', { name: 'More actions' }));

      expect(await screen.findByRole('menuitem', { name: /^IRM/ })).toBeInTheDocument();
      expect(screen.queryByRole('menuitem', { name: 'Delete' })).not.toBeInTheDocument();
    });

    // The case the old attach-only test was really protecting: with neither IRM nor delete, the
    // kebab still has Export to show, so the trigger stays put rather than disappearing.
    it('offers only export in the overflow menu without IRM and without delete permission', async () => {
      setIrmAvailable(false);
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);

      const { user } = setup();
      await user.click(screen.getByRole('button', { name: 'More actions' }));

      expect(await screen.findByRole('menuitem', { name: 'Copy as Markdown' })).toBeInTheDocument();
      expect(screen.queryByRole('menuitem', { name: /^IRM/ })).not.toBeInTheDocument();
      expect(screen.queryByRole('menuitem', { name: 'Delete' })).not.toBeInTheDocument();
    });
    describe('analytics', () => {
      /**
       * Opens the IRM submenu and returns its item. Clicked with fireEvent: a pointer click leaves
       * the group on the way and unmounts the submenu in jsdom, see IrmMenuItem.test.
       */
      async function openIrmItem(user: ReturnType<typeof setup>['user'], name: string) {
        await user.click(screen.getByRole('button', { name: 'More actions' }));
        await screen.findByRole('menuitem', { name: /^IRM/ });
        // Focused rather than clicked: a click on the group would close the dropdown it sits in.
        act(() => screen.getByRole('menuitem', { name: /^IRM/ }).focus());
        await user.keyboard('{ArrowRight}');
        const submenu = within(await screen.findByTestId(selectors.components.Menu.SubMenu.container));
        return submenu.getByRole('menuitem', { name });
      }

      beforeEach(() => {
        setIrmAvailable(true);
        mockIncidentActionClicked.mockClear();
      });

      it('reports picking declare', async () => {
        const { user } = setup();

        fireEvent.click(await openIrmItem(user, 'Declare incident'));

        expect(await screen.findByTestId(STUB_DECLARE_TESTID)).toBeInTheDocument();
        expect(mockIncidentActionClicked).toHaveBeenCalledTimes(1);
        expect(mockIncidentActionClicked).toHaveBeenCalledWith('nb1', 'declare');
      });

      it('reports picking attach', async () => {
        const { user } = setup();

        fireEvent.click(await openIrmItem(user, 'Attach to incident'));

        expect(await screen.findByTestId(STUB_ATTACH_TESTID)).toBeInTheDocument();
        expect(mockIncidentActionClicked).toHaveBeenCalledTimes(1);
        expect(mockIncidentActionClicked).toHaveBeenCalledWith('nb1', 'attach');
      });

      // Opening the menu or the submenu is browsing, not picking an action.
      it('reports nothing for opening the menu alone', async () => {
        const { user } = setup();

        await openIrmItem(user, 'Declare incident');

        expect(mockIncidentActionClicked).not.toHaveBeenCalled();
      });
    });
  });

  /**
   * A notebook created by typing gets its uid part way through the first sentence. The bar has to be
   * there before that, or it appears under the writer and pushes the document down.
   */
  describe('before the notebook exists', () => {
    function setupUnsaved() {
      const scene = buildScene();
      scene.setState({ uid: undefined });
      return render(<NotebookToolbar uid={undefined} scene={scene} />);
    }

    it('still renders both actions, so nothing moves when the notebook is created', () => {
      setupUnsaved();

      expect(screen.getByRole('button', { name: 'Copy link' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'More actions' })).toBeInTheDocument();
    });

    // aria-disabled rather than the disabled attribute: Grafana's Button switches to it when there is
    // a tooltip, so that the reason is reachable on an element a pointer can still reach.
    it('disables them and says why', () => {
      setupUnsaved();

      expect(screen.getByRole('button', { name: 'Copy link' })).toHaveAttribute('aria-disabled', 'true');
      expect(screen.getByRole('button', { name: 'More actions' })).toHaveAttribute('aria-disabled', 'true');
    });

    it('opens no menu, since there is nothing to act on yet', async () => {
      const { user } = setupUnsaved();

      await user.click(screen.getByRole('button', { name: 'More actions' }));

      expect(screen.queryByRole('menuitem', { name: 'Copy as Markdown' })).not.toBeInTheDocument();
    });
  });
});
