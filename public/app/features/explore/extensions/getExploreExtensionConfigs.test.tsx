import userEvent from '@testing-library/user-event';
import { render, screen } from 'test/test-utils';

import { PluginExtensionPoints } from '@grafana/data';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { contextSrv } from 'app/core/services/context_srv';
import { setMobileViewport } from 'app/features/dashboard-scene/utils/mobileViewportTestUtils';
import { ADD_PANEL_MODAL_WIDTH, addPanelToNotebookTitle } from 'app/features/notebook/addPanel/addPanelModal';
import { configureStore } from 'app/store/configureStore';
import { AccessControlAction } from 'app/types/accessControl';

import { initialExploreState } from '../state/main';
import { makeExplorePaneState } from '../state/utils';

import { quickAddFromExplore } from './AddToNotebook/quickAddFromExplore';
import { type PluginExtensionExploreContext } from './ToolbarExtensionPoint';
import { getExploreExtensionConfigs } from './getExploreExtensionConfigs';

jest.mock('app/core/services/context_srv');
jest.mock('./AddToNotebook/quickAddFromExplore', () => ({ quickAddFromExplore: jest.fn() }));

// Stood in for so the lazy import resolves without dragging the notebook picker and its API into
// this suite. What matters here is that the modal mounts it, pointed at the right pane.
jest.mock('./AddToNotebook/ExploreToNotebookPanel', () => ({
  ExploreToNotebookPanel: ({ exploreId }: { exploreId: string }) => <div>notebook picker for {exploreId}</div>,
}));

const contextSrvMock = jest.mocked(contextSrv);

describe('getExploreExtensionConfigs', () => {
  describe('configured items returned', () => {
    it('should return array with core extensions added in explore', () => {
      const extensions = getExploreExtensionConfigs();

      expect(extensions).toEqual([
        {
          title: 'Add to dashboard',
          description: 'Use the query and panel from explore and create/add it to a dashboard',
          targets: [PluginExtensionPoints.ExploreToolbarAction],
          icon: 'apps',
          configure: expect.any(Function),
          onClick: expect.any(Function),
          category: 'Dashboards',
        },
        {
          title: 'Add correlation',
          description: 'Create a correlation from this query',
          targets: [PluginExtensionPoints.ExploreToolbarAction],
          icon: 'link',
          configure: expect.any(Function),
          onClick: expect.any(Function),
        },
        {
          title: 'Add to notebook…',
          description: 'Add the query and panel from explore to a notebook',
          targets: [PluginExtensionPoints.ExploreToolbarAction],
          icon: 'gf-notebook',
          configure: expect.any(Function),
          onClick: expect.any(Function),
          category: 'Dashboards',
        },
        {
          title: 'Add to recent notebook',
          description: 'Add the query and panel from explore to the last notebook you added to',
          targets: [PluginExtensionPoints.ExploreToolbarAction],
          icon: 'gf-notebook',
          configure: expect.any(Function),
          onClick: expect.any(Function),
          category: 'Dashboards',
        },
      ]);
    });
  });

  describe('quick add to recent notebook extension', () => {
    const recentNotebook = { uid: 'nb1', title: 'Investigation', at: 100 };
    const context: PluginExtensionExploreContext = {
      exploreId: 'right',
      recentNotebook,
      targets: [],
      data: makeExplorePaneState().queryResponse,
      timeRange: { from: 'now-6h', to: 'now' },
      timeZone: 'utc',
      shouldShowAddCorrelation: false,
    };

    afterEach(() => {
      setTestFlags({});
      contextSrvMock.hasPermission.mockReset();
    });

    it('names the destination only when notebooks are enabled, writable, and recent', () => {
      const quickAdd = getExploreExtensionConfigs().find((extension) => extension.title === 'Add to recent notebook');
      contextSrvMock.hasPermission.mockReturnValue(true);

      setTestFlags({ [FlagKeys.DashboardNotebooks]: false });
      expect(quickAdd?.configure?.(context)).toBeUndefined();

      setTestFlags({ [FlagKeys.DashboardNotebooks]: true });
      expect(quickAdd?.configure?.(context)).toEqual({ title: 'Add to last notebook: Investigation' });

      contextSrvMock.hasPermission.mockReturnValue(false);
      expect(quickAdd?.configure?.(context)).toBeUndefined();

      contextSrvMock.hasPermission.mockReturnValue(true);
      expect(quickAdd?.configure?.({ ...context, recentNotebook: undefined })).toBeUndefined();
    });

    it('adds from the selected Explore pane and can fall back to the picker', async () => {
      const quickAdd = getExploreExtensionConfigs().find((extension) => extension.title === 'Add to recent notebook');
      const openModal = jest.fn();
      jest.mocked(quickAddFromExplore).mockImplementation(async (_exploreId, openPicker) => openPicker());

      await quickAdd?.onClick?.(undefined, {
        context,
        extensionPointId: PluginExtensionPoints.ExploreToolbarAction,
        openModal,
        openSidebar: jest.fn(),
        closeSidebar: jest.fn(),
        toggleSidebar: jest.fn(),
      });

      expect(quickAddFromExplore).toHaveBeenCalledWith('right', expect.any(Function), recentNotebook);
      expect(openModal).toHaveBeenCalledWith(
        expect.objectContaining({ title: addPanelToNotebookTitle(), width: ADD_PANEL_MODAL_WIDTH })
      );
    });
  });

  describe('configure function for "add to dashboard" extension', () => {
    afterEach(() => {
      contextSrvMock.hasPermission.mockRestore();
      setTestFlags({});
    });

    function addToDashboardExtension() {
      return getExploreExtensionConfigs().find((extension) => extension.title === 'Add to dashboard');
    }

    it('is hidden on mobile, even with permission', () => {
      contextSrvMock.hasPermission.mockReturnValue(true);
      setTestFlags({ 'grafana.mobileEditDeprecation': true });
      setMobileViewport();

      expect(addToDashboardExtension()?.configure?.(undefined)).toBeUndefined();
    });

    it('is hidden without permission, even when not blocked on mobile', () => {
      contextSrvMock.hasPermission.mockReturnValue(false);

      expect(addToDashboardExtension()?.configure?.(undefined)).toBeUndefined();
    });

    it('is shown with permission and not blocked on mobile', () => {
      contextSrvMock.hasPermission.mockReturnValue(true);

      expect(addToDashboardExtension()?.configure?.(undefined)).toEqual({});
    });
  });

  // Explore's toolbar renders the bare "Add to dashboard" button only while one link is configured
  // and an "Add" dropdown past that, so a notebook link that survived configure() with the feature
  // off would change the toolbar for everyone.
  describe('configure function for "add to notebook" extension', () => {
    afterEach(() => {
      contextSrvMock.hasPermission.mockRestore();
      setTestFlags({});
    });

    function notebookExtension() {
      return getExploreExtensionConfigs().find((extension) => extension.title === 'Add to notebook…');
    }

    function setNotebooksEnabled(enabled: boolean) {
      setTestFlags({ [FlagKeys.DashboardNotebooks]: enabled });
    }

    it('is hidden when notebooks are disabled, even with permission', () => {
      contextSrvMock.hasPermission.mockReturnValue(true);
      setNotebooksEnabled(false);

      expect(notebookExtension()?.configure?.(undefined)).toBeUndefined();
    });

    it('is hidden without permission, even with notebooks enabled', () => {
      contextSrvMock.hasPermission.mockReturnValue(false);
      setNotebooksEnabled(true);

      expect(notebookExtension()?.configure?.(undefined)).toBeUndefined();
    });

    it.each([
      { create: true, write: true, title: 'Add to new or existing notebook…' },
      { create: true, write: false, title: 'Add to new notebook…' },
      { create: false, write: true, title: 'Add to existing notebook…' },
    ])('uses "$title" for the available picker options', ({ create, write, title }) => {
      contextSrvMock.hasPermission.mockImplementation(
        (permission) =>
          (permission === AccessControlAction.NotebooksCreate && create) ||
          (permission === AccessControlAction.NotebooksWrite && write)
      );
      setNotebooksEnabled(true);

      expect(notebookExtension()?.configure?.(undefined)).toEqual({ title });
    });

    // The toolbar button is Explore's only way into the picker, and the pane it was clicked from is
    // the one whose queries get captured - a split view has two.
    it('opens the picker on the pane it was clicked from, in a modal wide enough for it', async () => {
      contextSrvMock.hasPermission.mockReturnValue(true);
      setNotebooksEnabled(true);
      const openModal = jest.fn();

      notebookExtension()?.onClick?.(undefined, {
        context: { exploreId: 'left' },
        extensionPointId: PluginExtensionPoints.ExploreToolbarAction,
        openModal,
        openSidebar: jest.fn(),
        closeSidebar: jest.fn(),
        toggleSidebar: jest.fn(),
      });

      expect(openModal).toHaveBeenCalledWith(
        expect.objectContaining({ title: addPanelToNotebookTitle(), width: ADD_PANEL_MODAL_WIDTH })
      );

      const ModalBody = openModal.mock.calls[0][0].body;
      render(<ModalBody onDismiss={jest.fn()} />);

      expect(await screen.findByText('notebook picker for left')).toBeInTheDocument();
    });
  });

  describe('configure function for "add to dashboard" extension', () => {
    afterEach(() => contextSrvMock.hasPermission.mockRestore());

    it('should return undefined if insufficient permissions', () => {
      contextSrvMock.hasPermission.mockReturnValue(false);

      const extensions = getExploreExtensionConfigs();
      const [extension] = extensions;

      expect(extension?.configure?.(undefined)).toBeUndefined();
    });

    it('should return empty object if sufficient permissions', () => {
      contextSrvMock.hasPermission.mockReturnValue(true);

      const extensions = getExploreExtensionConfigs();
      const [extension] = extensions;

      expect(extension?.configure?.(undefined)).toEqual({});
    });

    it('opens the dashboard form for the clicked pane and dismisses it', async () => {
      contextSrvMock.hasPermission.mockReturnValue(true);
      const openModal = jest.fn();
      const onDismiss = jest.fn();
      const [extension] = getExploreExtensionConfigs();
      const store = configureStore({
        explore: { ...initialExploreState, panes: { right: makeExplorePaneState() } },
      });

      extension.onClick?.(undefined, {
        context: { exploreId: 'right' },
        extensionPointId: PluginExtensionPoints.ExploreToolbarAction,
        openModal,
        openSidebar: jest.fn(),
        closeSidebar: jest.fn(),
        toggleSidebar: jest.fn(),
      });

      expect(openModal).toHaveBeenCalledWith(expect.objectContaining({ title: 'Add panel to dashboard' }));

      const ModalBody = openModal.mock.calls[0][0].body;
      render(<ModalBody onDismiss={onDismiss} />, { store });

      await userEvent.click(await screen.findByRole('button', { name: 'Cancel' }));
      expect(onDismiss).toHaveBeenCalledTimes(1);
    });
  });
});
