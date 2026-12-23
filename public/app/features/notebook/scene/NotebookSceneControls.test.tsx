import { testWithStarsUser } from 'test/helpers/testWithStarsUser';
import { getGrafanaContextMock } from 'test/mocks/getGrafanaContextMock';
import { act, getWrapper, render, screen } from 'test/test-utils';

import { getPanelPlugin } from '@grafana/data/test';
import { selectors } from '@grafana/e2e-selectors';
import { config, setBackendSrv, setPluginImportUtils } from '@grafana/runtime';
import { SceneRefreshPicker, SceneTimePicker, SceneTimeRange } from '@grafana/scenes';
import { setupMockServer } from '@grafana/test-utils/server';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { KioskMode } from 'app/types/dashboard';

import { NotebookEmbeddedHost } from './NotebookEmbeddedContext';
import { NotebookScene } from './NotebookScene';
import { NotebookSceneControls } from './NotebookSceneControls';
import { NotebookCellItem } from './layout-notebook/NotebookCellItem';
import { NotebookLayoutManager } from './layout-notebook/NotebookLayoutManager';

const VISUAL_REFRESH_FLAG = 'grafana.visualDesignRefresh';

setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: () => undefined,
});

function buildScene() {
  return new NotebookScene({
    title: 'My notebook',
    uid: 'nb1',
    body: new NotebookLayoutManager({
      cells: [
        new NotebookCellItem({
          elementName: 'md1',
          source: 'user',
          content: { kind: 'Markdown', spec: { text: 'Hello' } },
        }),
      ],
    }),
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
    timePicker: new SceneTimePicker({}),
    refreshPicker: new SceneRefreshPicker({}),
  });
}

const deactivators: Array<() => void> = [];
function activate(scene: NotebookScene) {
  deactivators.push(scene.activate());
}

describe('NotebookSceneControls', () => {
  beforeEach(() => {
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  });

  afterEach(() => {
    act(() => {
      deactivators.splice(0).forEach((deactivate) => deactivate());
    });
    jest.restoreAllMocks();
  });

  it('shows the time controls', () => {
    const scene = buildScene();
    activate(scene);

    render(<NotebookSceneControls model={scene} stickyOffset={0} />);

    expect(screen.getByRole('button', { name: /Time range selected/ })).toBeInTheDocument();
  });

  it('offers the history controls only in edit mode', async () => {
    const scene = buildScene();
    activate(scene);
    render(<NotebookSceneControls model={scene} stickyOffset={0} />);

    expect(screen.queryByRole('button', { name: /Undo/ })).not.toBeInTheDocument();

    act(() => scene.onEnterEditMode());

    expect(await screen.findByRole('button', { name: 'Undo' })).toBeInTheDocument();
  });

  it('reports a save outside edit mode, where the assistant writes', () => {
    const scene = buildScene();
    activate(scene);
    render(<NotebookSceneControls model={scene} stickyOffset={0} />);

    expect(screen.queryByText('Save failed')).not.toBeInTheDocument();

    act(() => scene.autosave.setState({ status: 'error', errorMessage: 'The notebook was changed by someone else.' }));

    expect(scene.state.isEditing).toBeUndefined();
    expect(screen.getByText('Save failed')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
  });

  it('hides save status, the edit toggle and history controls when kiosk mode is full', () => {
    const scene = buildScene();
    activate(scene);
    act(() => scene.onEnterEditMode());
    act(() => scene.autosave.setState({ status: 'error', errorMessage: 'The notebook was changed by someone else.' }));

    const context = getGrafanaContextMock();
    context.chrome.update({ kioskMode: KioskMode.Full });
    const wrapper = getWrapper({ renderWithRouter: true, grafanaContext: context });
    render(<NotebookSceneControls model={scene} stickyOffset={0} />, { wrapper });

    expect(screen.queryByText('Save failed')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument();
    expect(screen.queryByText('Edit')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Time range selected/ })).toBeInTheDocument();
  });

  describe('the star button', () => {
    // The star button reads the stars through the app's own backend service.
    setBackendSrv(backendSrv);
    setupMockServer();
    testWithStarsUser();

    // In edit mode the undo and redo buttons join the row, and must not come between the star and the picker
    it.each([
      { mode: 'view', isEditing: false, leftmost: 'Mark "My notebook" as favorite' },
      { mode: 'edit', isEditing: true, leftmost: 'Undo' },
    ])('comes right before the time range picker in $mode mode', async ({ isEditing, leftmost }) => {
      const scene = buildScene();
      activate(scene);
      if (isEditing) {
        act(() => scene.onEnterEditMode());
      }

      render(<NotebookSceneControls model={scene} stickyOffset={0} />);

      const star = await screen.findByRole('button', { name: 'Mark "My notebook" as favorite' });
      const buttons = screen.getAllByRole('button');
      // Moving backwards is the first button of the time range picker
      expect(buttons[buttons.indexOf(star) + 1]).toBe(
        screen.getByTestId(selectors.components.TimePicker.moveBackwardButton)
      );
      expect(buttons[0]).toHaveAccessibleName(leftmost);
    });

    // Starring would fail for them, and a placeholder would hold the place of a button that never comes
    it.each([
      { desc: 'a notebook that exists', uid: 'nb1' },
      { desc: 'a notebook not created yet', uid: undefined },
    ])('is left out of $desc for a user who has no stars', ({ uid }) => {
      jest.replaceProperty(contextSrv, 'isSignedIn', false);
      const scene = buildScene();
      scene.setState({ uid });
      activate(scene);

      render(<NotebookSceneControls model={scene} stickyOffset={0} />);

      expect(screen.getByRole('button', { name: /Time range selected/ })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /as favorite/ })).not.toBeInTheDocument();
    });

    it('is left out when embedded', () => {
      const scene = buildScene();
      activate(scene);

      render(
        <NotebookEmbeddedHost>
          <NotebookSceneControls model={scene} stickyOffset={0} />
        </NotebookEmbeddedHost>
      );

      expect(screen.getByRole('button', { name: /^Notebook mode:/ })).toBeInTheDocument();
      expect(screen.queryByTestId(selectors.components.NavToolbar.markAsFavorite)).not.toBeInTheDocument();
    });

    it('is left out when kiosk mode is full', () => {
      const scene = buildScene();
      activate(scene);
      const context = getGrafanaContextMock();
      context.chrome.update({ kioskMode: KioskMode.Full });

      render(<NotebookSceneControls model={scene} stickyOffset={0} />, {
        wrapper: getWrapper({ renderWithRouter: true, grafanaContext: context }),
      });

      expect(screen.getByRole('button', { name: /Time range selected/ })).toBeInTheDocument();
      expect(screen.queryByTestId(selectors.components.NavToolbar.markAsFavorite)).not.toBeInTheDocument();
    });
  });

  describe('sticky background', () => {
    afterEach(async () => {
      await act(async () => {
        setTestFlags({});
      });
    });

    function controlsRow() {
      return screen.getByTestId(selectors.pages.Notebooks.Item.controls);
    }

    it('matches the page background on the /notebooks route', async () => {
      await act(async () => {
        setTestFlags({ [VISUAL_REFRESH_FLAG]: true });
      });
      const scene = buildScene();
      activate(scene);

      render(<NotebookSceneControls model={scene} stickyOffset={0} />);

      expect(controlsRow()).toHaveStyle({ background: config.theme2.colors.background.page });
    });

    it('falls back to the canvas background when embedded with no host override', async () => {
      await act(async () => {
        setTestFlags({ [VISUAL_REFRESH_FLAG]: true });
      });
      const scene = buildScene();
      activate(scene);

      render(
        <NotebookEmbeddedHost>
          <NotebookSceneControls model={scene} stickyOffset={0} />
        </NotebookEmbeddedHost>
      );

      expect(controlsRow()).toHaveStyle({ background: config.theme2.colors.background.canvas });
    });

    it('uses the host-supplied background when embedded with an override', () => {
      const scene = buildScene();
      activate(scene);

      render(
        <NotebookEmbeddedHost controlsBackground="rebeccapurple">
          <NotebookSceneControls model={scene} stickyOffset={0} />
        </NotebookEmbeddedHost>
      );

      expect(controlsRow()).toHaveStyle({ background: 'rebeccapurple' });
    });
  });
});
