import { Route, Routes } from 'react-router-dom-v5-compat';
import { act, render, screen, userEvent, waitFor, within } from 'test/test-utils';

import { locationService, setPluginComponentHook } from '@grafana/runtime';
import { SceneRefreshPicker, SceneTimePicker, SceneTimeRange } from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { contextSrv } from 'app/core/services/context_srv';

import { NotebookAnalytics } from '../analytics/main';
import { getRouteNotebook } from '../composer/notebookComposerAccess';
import { NotebookScene } from '../scene/NotebookScene';
import { NotebookCellItem } from '../scene/layout-notebook/NotebookCellItem';
import { NotebookLayoutManager } from '../scene/layout-notebook/NotebookLayoutManager';
import { NOTEBOOK_NEW_URL } from '../urls';

import { getNotebookPageStateManager } from './NotebookPageStateManager';
import { NotebookScenePage } from './NotebookScenePage';

jest.mock('@fingerprintjs/fingerprintjs', () => ({
  load: async () => ({ get: async () => ({ visitorId: 'notebook-test' }) }),
}));

// The toolbar asks for IRM's exposed components, and usePluginComponent throws until the hook
// app.ts installs at startup is there. Answered with "no plugin".
setPluginComponentHook(() => ({ component: null, isLoading: false }));

// Partial rather than a whole-module replacement so `loaded` stays real: the tests that open an
// existing notebook run loadNotebook, which imports it from here.
jest.mock('../analytics/main', () => {
  const actual = jest.requireActual('../analytics/main');
  return { ...actual, NotebookAnalytics: { ...actual.NotebookAnalytics, newStarted: jest.fn() } };
});

// The route is registered unconditionally, so the page itself enforces this OpenFeature flag.
const NOTEBOOKS_FLAG = 'dashboard.notebooks';

describe('NotebookScenePage', () => {
  beforeEach(() => {
    jest.mocked(NotebookAnalytics.newStarted).mockClear();
  });

  afterEach(async () => {
    // Wrap in act() because both of these publish state while a component is still mounted:
    // setTestFlags fires OpenFeature events, and clearing the state manager drops its scene. The
    // manager is a module-level singleton, so a scene seeded by one test would otherwise still be
    // there for the next one.
    await act(async () => {
      getNotebookPageStateManager().clearState();
      setTestFlags({});
    });
  });

  it('renders the not-found page when the feature flag is off', async () => {
    setTestFlags({ [NOTEBOOKS_FLAG]: false });

    render(<NotebookScenePage />);

    expect(await screen.findByText('Page not found')).toBeInTheDocument();
  });

  it('renders the notebook page and loads when the feature flag is on', async () => {
    setTestFlags({ [NOTEBOOKS_FLAG]: true });

    render(<NotebookScenePage />);

    // With the flag on the page proceeds to load (its real loading container renders) rather
    // than short-circuiting to not-found.
    expect(await screen.findByTestId('notebook-scene-page')).toBeInTheDocument();
    expect(screen.queryByText('Page not found')).not.toBeInTheDocument();
  });

  // The toolbar's own test renders it in isolation, so nothing else here would notice if the page
  // stopped mounting it. Seeds a loaded scene straight into the state manager so the document
  // branch renders without an API round-trip.
  it('renders the toolbar once a notebook is loaded', async () => {
    setTestFlags({ [NOTEBOOKS_FLAG]: true });
    const stateManager = getNotebookPageStateManager();

    await act(async () => {
      stateManager.setState({
        isLoading: false,
        scene: new NotebookScene({
          title: 'Checkout latency investigation',
          uid: 'nb-1',
          body: new NotebookLayoutManager({ cells: [] }),
          $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
          timePicker: new SceneTimePicker({}),
          refreshPicker: new SceneRefreshPicker({}),
        }),
      });
      render(<NotebookScenePage />);
    });

    expect(await screen.findByRole('button', { name: 'Copy link' })).toBeInTheDocument();
  });

  it('registers the rendered notebook as the Composer target until the route unmounts', async () => {
    setTestFlags({ [NOTEBOOKS_FLAG]: true });
    const scene = new NotebookScene({
      title: 'Checkout latency investigation',
      uid: 'nb-1',
      body: new NotebookLayoutManager({ cells: [] }),
      $timeRange: new SceneTimeRange({}),
      timePicker: new SceneTimePicker({}),
      refreshPicker: new SceneRefreshPicker({}),
    });
    getNotebookPageStateManager().setState({ isLoading: false, scene });
    const { unmount } = render(<NotebookScenePage />);

    expect(await screen.findByRole('button', { name: 'Copy link' })).toBeInTheDocument();
    expect(getRouteNotebook()).toBe(scene);
    unmount();
    expect(getRouteNotebook()).toBeUndefined();
  });

  // The outline and the cell frames are separate components joined only by the frame's data
  // attribute, so this is the one place that would notice the two drifting apart. Several headings in
  // one cell, because landing on the cell's top would leave the later ones off-screen.
  it('scrolls to the selected heading, not just to the top of its cell', async () => {
    setTestFlags({ [NOTEBOOKS_FLAG]: true });
    const scrollIntoView = jest.spyOn(HTMLElement.prototype, 'scrollIntoView');
    const cell = (key: string, text: string) =>
      new NotebookCellItem({ key, elementName: key, source: 'user', content: { kind: 'Markdown', spec: { text } } });

    await act(async () => {
      getNotebookPageStateManager().setState({
        isLoading: false,
        scene: new NotebookScene({
          title: 'Checkout latency investigation',
          uid: 'nb-1',
          body: new NotebookLayoutManager({
            cells: [
              cell('overview', '# Overview'),
              cell('findings', '# Findings\n\nA long paragraph.\n\n## Root cause\n\nMore prose.\n\n## Follow-ups'),
            ],
          }),
          $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
          timePicker: new SceneTimePicker({}),
          refreshPicker: new SceneRefreshPicker({}),
        }),
      });
      render(<NotebookScenePage />);
    });

    await userEvent.click(await screen.findByRole('button', { name: 'Outline' }));
    const outline = screen.getByRole('tree', { name: 'Notebook outline' });
    await userEvent.click(within(outline).getByRole('button', { name: 'Expand Findings' }));
    await userEvent.click(within(outline).getByRole('button', { name: 'Follow-ups' }));

    expect(scrollIntoView).toHaveBeenCalledTimes(1);
    expect(scrollIntoView).toHaveBeenCalledWith({ block: 'start', behavior: 'smooth' });
    const target = scrollIntoView.mock.contexts[0];
    expect(target).toBeInstanceOf(HTMLHeadingElement);
    expect(target).toHaveTextContent('Follow-ups');
    expect(target.closest('[data-notebook-cell-key]')).toHaveAttribute('data-notebook-cell-key', 'findings');
    scrollIntoView.mockRestore();
  });

  // Nothing is mocked here: building a blank notebook needs no request, which is the point of it.
  describe('the blank new-notebook route', () => {
    afterEach(() => {
      jest.restoreAllMocks();
    });

    it('renders an empty notebook that has no resource behind it', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      setTestFlags({ [NOTEBOOKS_FLAG]: true });

      render(<NotebookScenePage />, { historyOptions: { initialEntries: [NOTEBOOK_NEW_URL] } });

      // The scene rendered, so this is the document rather than the loading or not-found branch.
      expect(await screen.findByRole('button', { name: /^Notebook mode:/ })).toBeInTheDocument();
      expect(getNotebookPageStateManager().state.scene?.state.uid).toBeUndefined();
      // Copying a link to a notebook and exporting one both need a notebook that exists, so the
      // actions are refused until the first save creates it. The bar itself is rendered anyway: it
      // used to be hidden, and then it appeared under whoever was typing and shifted the document.
      expect(screen.getByRole('button', { name: 'Copy link' })).toHaveAttribute('aria-disabled', 'true');
    });

    // Its first save creates the notebook, and from then on the url has to point at the real thing.
    it('points the url at the notebook once its first save created it', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      setTestFlags({ [NOTEBOOKS_FLAG]: true });

      render(<NotebookScenePage />, {
        historyOptions: { initialEntries: [`${NOTEBOOK_NEW_URL}?edit=true&from=now-3h&to=now`] },
      });
      await screen.findByRole('button', { name: /^Notebook mode:/ });

      // What autosave does when the create comes back.
      await act(async () => {
        getNotebookPageStateManager().state.scene!.setState({ uid: 'nb-new' });
      });

      await waitFor(() => expect(locationService.getLocation().pathname).toBe('/notebooks/nb-new'));
      // The params carry over: dropping from/to would have the time range resync from nothing and lose
      // the range on screen. The scene adds timezone of its own, so this checks the ones at risk.
      const search = new URLSearchParams(locationService.getLocation().search);
      expect(search.get('edit')).toBe('true');
      expect(search.get('from')).toBe('now-3h');
      expect(search.get('to')).toBe('now');
    });

    // Replace, not push: Back has to leave the notebook, not land on the blank route that made it.
    it('replaces the blank route in history rather than pushing past it', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      setTestFlags({ [NOTEBOOKS_FLAG]: true });

      render(<NotebookScenePage />, {
        historyOptions: { initialEntries: ['/notebooks', `${NOTEBOOK_NEW_URL}?edit=true`], initialIndex: 1 },
      });
      await screen.findByRole('button', { name: /^Notebook mode:/ });

      await act(async () => {
        getNotebookPageStateManager().state.scene!.setState({ uid: 'nb-new' });
      });
      await waitFor(() => expect(locationService.getLocation().pathname).toBe('/notebooks/nb-new'));

      await act(async () => {
        locationService.getHistory().goBack();
      });

      expect(locationService.getLocation().pathname).toBe('/notebooks');
    });

    it('reports a new notebook started from the notebooks list', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      setTestFlags({ [NOTEBOOKS_FLAG]: true });

      render(<NotebookScenePage />, { historyOptions: { initialEntries: [NOTEBOOK_NEW_URL] } });
      await screen.findByRole('button', { name: /^Notebook mode:/ });

      expect(jest.mocked(NotebookAnalytics.newStarted)).toHaveBeenCalledTimes(1);
      expect(jest.mocked(NotebookAnalytics.newStarted)).toHaveBeenCalledWith('notebook_list');
    });

    it('reports the command palette as the launcher and removes it from the saved URL', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      setTestFlags({ [NOTEBOOKS_FLAG]: true });

      render(<NotebookScenePage />, {
        historyOptions: { initialEntries: [`${NOTEBOOK_NEW_URL}?edit=true&notebookSource=command_palette`] },
      });
      await screen.findByRole('button', { name: /^Notebook mode:/ });

      expect(jest.mocked(NotebookAnalytics.newStarted)).toHaveBeenCalledWith('command_palette');

      await act(async () => {
        getNotebookPageStateManager().state.scene!.setState({ uid: 'nb-new' });
      });
      await waitFor(() => expect(locationService.getLocation().pathname).toBe('/notebooks/nb-new'));
      expect(new URLSearchParams(locationService.getLocation().search).has('notebookSource')).toBe(false);
    });

    it.each(['view', 'edit'])('starts a fresh notebook from an existing notebook in %s mode', async (mode) => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      setTestFlags({ [NOTEBOOKS_FLAG]: true });
      const stateManager = getNotebookPageStateManager();
      const existingScene = new NotebookScene({
        title: 'Existing notebook',
        uid: 'nb-existing',
        body: new NotebookLayoutManager({ cells: [] }),
        $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
        timePicker: new SceneTimePicker({}),
        refreshPicker: new SceneRefreshPicker({}),
      });
      jest.spyOn(stateManager, 'loadNotebook').mockImplementation(async () => {
        stateManager.setState({ scene: existingScene, isLoading: false });
      });

      render(
        <Routes>
          <Route path={NOTEBOOK_NEW_URL} element={<NotebookScenePage />} />
          <Route path="/notebooks/:uid" element={<NotebookScenePage />} />
        </Routes>,
        { historyOptions: { initialEntries: [`/notebooks/nb-existing${mode === 'edit' ? '?edit=true' : ''}`] } }
      );
      await screen.findByRole('button', { name: 'Copy link' });
      expect(stateManager.state.scene).toBe(existingScene);

      await act(async () => {
        locationService.push(`${NOTEBOOK_NEW_URL}?edit=true&notebookSource=command_palette`);
      });

      await waitFor(() => expect(locationService.getLocation().pathname).toBe(NOTEBOOK_NEW_URL));
      expect(stateManager.state.scene?.state.uid).toBeUndefined();
      expect(screen.getByRole('button', { name: 'Notebook mode: Editing' })).toBeInTheDocument();
      expect(NotebookAnalytics.newStarted).toHaveBeenCalledWith('command_palette');
    });

    // The flag gate is what makes this route real, and a page that renders not-found started nothing.
    it('reports nothing when the notebooks flag is off', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      setTestFlags({ [NOTEBOOKS_FLAG]: false });

      render(<NotebookScenePage />, { historyOptions: { initialEntries: [NOTEBOOK_NEW_URL] } });
      await screen.findByText('Page not found');

      expect(jest.mocked(NotebookAnalytics.newStarted)).not.toHaveBeenCalled();
    });

    it('opens in edit mode, since a blank notebook exists only to be written into', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      setTestFlags({ [NOTEBOOKS_FLAG]: true });

      render(<NotebookScenePage />, { historyOptions: { initialEntries: [`${NOTEBOOK_NEW_URL}?edit=true`] } });

      expect(await screen.findByRole('button', { name: 'Notebook mode: Editing' })).toBeInTheDocument();
    });
  });

  describe('edit mode from the url', () => {
    afterEach(() => {
      jest.restoreAllMocks();
    });

    function buildScene() {
      return new NotebookScene({
        title: 'Checkout latency investigation',
        uid: 'nb-1',
        body: new NotebookLayoutManager({ cells: [] }),
        $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
        timePicker: new SceneTimePicker({}),
        refreshPicker: new SceneRefreshPicker({}),
      });
    }

    async function renderLoaded(scene: NotebookScene, url: string) {
      setTestFlags({ [NOTEBOOKS_FLAG]: true });

      await act(async () => {
        getNotebookPageStateManager().setState({ isLoading: false, scene });
        render(<NotebookScenePage />, { historyOptions: { initialEntries: [url] } });
      });
    }

    it('opens in edit mode when the url says so, so the list Edit action lands there', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      const scene = buildScene();

      await renderLoaded(scene, '/notebooks/nb-1?edit=true');

      expect(scene.state.isEditing).toBe(true);
    });

    // Only the blank route starts a notebook. Opening one that already exists is a view.
    it('reports no new notebook started when an existing notebook opens', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      const scene = buildScene();

      await renderLoaded(scene, '/notebooks/nb-1');

      expect(jest.mocked(NotebookAnalytics.newStarted)).not.toHaveBeenCalled();
    });

    it('ignores the url for a user without edit permission', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);
      const scene = buildScene();

      await renderLoaded(scene, '/notebooks/nb-1?edit=true');

      expect(scene.state.isEditing).toBeFalsy();
    });

    it('stays in view mode without the param', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      const scene = buildScene();

      await renderLoaded(scene, '/notebooks/nb-1');

      expect(scene.state.isEditing).toBeFalsy();
    });

    // The page state manager caches scenes per uid, so reopening a notebook can hand back one left
    // in edit mode. The url is what decides the mode at load, so it has to be able to clear it.
    it('clears edit mode carried over on a cached scene', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      const scene = buildScene();
      scene.onEnterEditMode();

      await renderLoaded(scene, '/notebooks/nb-1');

      expect(scene.state.isEditing).toBe(false);
    });

    // Edit mode syncs through the scene, so the page has to mount UrlSyncContextProvider for every
    // notebook. It used to skip it when the time controls were hidden, on the grounds that such a
    // notebook had no url state — which stopped being true once edit mode moved onto the scene.
    describe('where the reader came from', () => {
      function renderRoute(url: string) {
        setTestFlags({ [NOTEBOOKS_FLAG]: true });
        const loadNotebook = jest.spyOn(getNotebookPageStateManager(), 'loadNotebook').mockResolvedValue();

        render(
          <Routes>
            <Route path="/notebooks/:uid" element={<NotebookScenePage />} />
          </Routes>,
          { historyOptions: { initialEntries: [url] } }
        );

        return loadNotebook;
      }

      afterEach(() => {
        jest.restoreAllMocks();
      });

      it('hands the source the link carried to the load', async () => {
        const loadNotebook = renderRoute('/notebooks/nb-1?source=notebook_list');

        await waitFor(() => expect(loadNotebook).toHaveBeenCalledWith('nb-1', 'notebook_list'));
      });

      it('loads as a direct visit when the link said nothing', async () => {
        const loadNotebook = renderRoute('/notebooks/nb-1');

        await waitFor(() => expect(loadNotebook).toHaveBeenCalledWith('nb-1', 'direct'));
      });

      // The param is only there to be read: a copied address bar must not carry it to somebody else.
      it('takes the param off the url, keeping the rest, once it has been read', async () => {
        jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
        const loadNotebook = renderRoute('/notebooks/nb-1?edit=true&source=explore');

        await waitFor(() => expect(loadNotebook).toHaveBeenCalledWith('nb-1', 'explore'));
        await waitFor(() => expect(locationService.getLocation().search).not.toContain('source'));
        expect(locationService.getLocation().search).toContain('edit=true');
      });

      // Removing the param changes the url, which must not load the notebook a second time as a direct visit.
      it('loads the notebook once, with the source the link carried', async () => {
        const loadNotebook = renderRoute('/notebooks/nb-1?source=notebook_list');

        await waitFor(() => expect(locationService.getLocation().search).not.toContain('source'));

        expect(loadNotebook).toHaveBeenCalledTimes(1);
        expect(loadNotebook).toHaveBeenCalledWith('nb-1', 'notebook_list');
      });
    });
  });
});
