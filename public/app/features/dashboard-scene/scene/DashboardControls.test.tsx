import { OpenFeatureProvider } from '@openfeature/react-sdk';
import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import React from 'react';
import { getGrafanaContextMock } from 'test/mocks/getGrafanaContextMock';

import { selectors } from '@grafana/e2e-selectors';
import { locationService, useScopes } from '@grafana/runtime';
import { FlagKeys, useFlagGrafanaScopesDashboardsMegaMenu } from '@grafana/runtime/internal';
import {
  CustomVariable,
  LocalValueVariable,
  SceneGridLayout,
  SceneRefreshPicker,
  SceneTimeRange,
  type SceneVariable,
  SceneVariableSet,
  ScopesVariable,
  TextBoxVariable,
  VizPanel,
} from '@grafana/scenes';
import { getTestFeatureFlagClient, setTestFlags } from '@grafana/test-utils/feature-flags';
import { GrafanaContext } from 'app/core/context/GrafanaContext';
import { contextSrv } from 'app/core/services/context_srv';
import { setMobileViewport } from 'app/features/dashboard-scene/utils/mobileViewportTestUtils';
import { playlistSrv } from 'app/features/playlist/PlaylistSrv';
import { KioskMode } from 'app/types/dashboard';

import { buildPanelEditScene } from '../panel-edit/PanelEditor';
import { LibraryPanelBehavior } from '../scene/LibraryPanelBehavior';
import { DashboardGridItem } from '../scene/layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from '../scene/layout-default/DefaultGridLayoutManager';
import { RowItem } from '../scene/layout-rows/RowItem';
import { RowsLayoutManager } from '../scene/layout-rows/RowsLayoutManager';
import { getDashboardSceneFor } from '../utils/utils';

import { DashboardAnnotationsDataLayer } from './DashboardAnnotationsDataLayer';
import { DashboardControls, type DashboardControlsState } from './DashboardControls';
import { DashboardDataLayerSet } from './DashboardDataLayerSet';
import { DashboardScene } from './DashboardScene';

jest.mock('app/core/services/context_srv', () => ({
  contextSrv: {
    hasEditPermissionInFolders: false,
  },
}));

jest.mock('../panel-edit/PanelEditControls', () => ({
  PanelEditControls: () => <div data-testid="mock-panel-edit-controls">Table view toggle</div>,
}));

jest.mock('app/features/playlist/PlaylistSrv', () => ({
  playlistSrv: {
    useState: jest.fn().mockReturnValue({ isPlaying: false }),
    state: { isPlaying: false },
    stop: jest.fn(),
  },
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceSrv: jest.fn(() => ({
    get: jest.fn().mockResolvedValue({ getTagKeysProvider: jest.fn() }),
    getList: jest.fn(),
    getInstanceSettings: jest.fn(),
    reload: jest.fn(),
    registerRuntimeDataSource: jest.fn(),
  })),
  useScopes: jest.fn(),
}));

jest.mock('app/features/scopes/ScopesContextProvider', () => ({
  ...jest.requireActual('app/features/scopes/ScopesContextProvider'),
  useScopesServices: jest.fn(() => ({ scopesDashboardsService: { toggleDrawer: jest.fn() } })),
}));

jest.mock('@grafana/runtime/internal', () => ({
  ...jest.requireActual('@grafana/runtime/internal'),
  useFlagGrafanaScopesDashboardsMegaMenu: jest.fn(),
}));

const mockUseScopes = jest.mocked(useScopes);
const mockUseFlagScopesDashboardsMegaMenu = jest.mocked(useFlagGrafanaScopesDashboardsMegaMenu);

function renderInGrafanaContext(child: React.ReactNode, kioskMode?: KioskMode) {
  const context = getGrafanaContextMock();
  if (kioskMode !== undefined) {
    context.chrome.update({ kioskMode: KioskMode.Full });
  }
  return {
    ...render(
      <OpenFeatureProvider client={getTestFeatureFlagClient()}>
        <GrafanaContext.Provider value={context}>{child}</GrafanaContext.Provider>
      </OpenFeatureProvider>
    ),
    context,
  };
}

describe('DashboardControls', () => {
  afterEach(() => {
    // Unmount before the flag reset, which would otherwise update the mounted OpenFeature hooks outside act().
    cleanup();
    setTestFlags({});
  });

  describe('Given a standard scene', () => {
    it('should initialize with default values', () => {
      const scene = buildTestScene();
      expect(scene.state.timePicker).toBeDefined();
      expect(scene.state.refreshPicker).toBeDefined();
    });

    describe('.hasControls()', () => {
      it('should return TRUE if any of the controls are available', () => {
        const scene = buildTestScene({
          hideTimeControls: false,
          hideVariableControls: false,
          hideLinksControls: false,
          hideDashboardControls: false,
        });

        // All controls visible
        expect(scene.hasControls()).toBeTruthy();

        // Hiding time controls
        scene.setState({
          hideTimeControls: true,
          hideVariableControls: false,
          hideLinksControls: false,
          hideDashboardControls: false,
        });
        expect(scene.hasControls()).toBeTruthy();

        // Hide variable controls as well
        scene.setState({
          hideTimeControls: true,
          hideVariableControls: true,
          hideLinksControls: false,
          hideDashboardControls: false,
        });
        expect(scene.hasControls()).toBeTruthy();

        // Hide link controls as well
        scene.setState({
          hideTimeControls: true,
          hideVariableControls: true,
          hideLinksControls: true,
          hideDashboardControls: false,
        });
        expect(scene.hasControls()).toBeTruthy();
      });

      it('should return FALSE if no controls are available', () => {
        const scene = buildTestScene({
          hideTimeControls: true,
          hideVariableControls: true,
          hideLinksControls: true,
          hideDashboardControls: true,
        });

        expect(scene.hasControls()).toBeFalsy();
      });
    });
  });

  describe('Component', () => {
    it.each([true, false])('renders compact tabs through Scenes when rollout is %s', async (enabled) => {
      setTestFlags({ 'grafana.responsiveTimePickerTabs': enabled });
      const previousWidth = window.innerWidth;
      window.innerWidth = 375;
      try {
        const scene = buildTestScene();
        renderInGrafanaContext(<scene.Component model={scene} />);
        const user = userEvent.setup();
        await user.click(screen.getByTestId(selectors.components.TimePicker.openButton));
        if (enabled) {
          expect(screen.getByRole('tab', { name: 'Relative' })).toHaveAttribute('aria-selected', 'true');
        } else {
          expect(screen.getByRole('button', { name: 'Absolute time range' })).toHaveAttribute('aria-expanded', 'false');
        }
      } finally {
        cleanup();
        window.innerWidth = previousWidth;
      }
    });

    it('should render', () => {
      const scene = buildTestScene();
      expect(() => {
        renderInGrafanaContext(<scene.Component model={scene} />);
      }).not.toThrow();
    });

    it('should render visible controls', async () => {
      const scene = buildTestScene({});
      const renderer = renderInGrafanaContext(<scene.Component model={scene} />);

      expect(await renderer.findByTestId(selectors.pages.Dashboard.Controls)).toBeInTheDocument();
      expect(await renderer.findByTestId(selectors.components.DashboardLinks.container)).toBeInTheDocument();
      expect(await renderer.findByTestId(selectors.components.TimePicker.openButton)).toBeInTheDocument();
      expect(await renderer.findByTestId(selectors.components.RefreshPicker.runButtonV2)).toBeInTheDocument();
      expect(await renderer.findByTestId(selectors.pages.Dashboard.SubMenu.submenuItem)).toBeInTheDocument();
    });

    it('should render with hidden controls', async () => {
      setTestFlags({ dashboardNewLayouts: false });
      const scene = buildTestScene({
        hideTimeControls: true,
        hideVariableControls: true,
        hideLinksControls: true,
        hideDashboardControls: true,
      });
      const renderer = renderInGrafanaContext(<scene.Component model={scene} />);

      expect(renderer.queryByTestId(selectors.pages.Dashboard.Controls)).not.toBeInTheDocument();
    });

    it('should not render an empty controls container in kiosk mode when controls are hidden', () => {
      setTestFlags({ dashboardNewLayouts: true });
      const scene = buildTestScene({
        hideTimeControls: true,
        hideVariableControls: true,
        hideLinksControls: true,
        hideDashboardControls: true,
      });

      renderInGrafanaContext(<scene.Component model={scene} />, KioskMode.Full);

      expect(screen.queryByTestId(selectors.pages.Dashboard.Controls)).not.toBeInTheDocument();
    });

    describe('hideControlsInKiosk', () => {
      it('hides all dashboard controls in kiosk mode while keeping refreshPicker active and hidden variables mounted', () => {
        const scopeVariable = new ScopesVariable({ enable: true });
        Object.defineProperty(scopeVariable, 'Component', {
          value: () => <div data-testid="hidden-scope-var">Scope</div>,
        });
        const controls = buildTestScene({ hideControlsInKiosk: true });
        getDashboardSceneFor(controls).setState({
          $variables: new SceneVariableSet({
            variables: [scopeVariable, new TextBoxVariable({ name: 'test', value: 'hello' })],
          }),
        });

        renderInGrafanaContext(<controls.Component model={controls} />, KioskMode.Full);

        expect(screen.getByTestId('hidden-scope-var')).toBeInTheDocument();
        expect(controls.state.refreshPicker.isActive).toBe(true);
        expect(screen.queryByTestId(selectors.pages.Dashboard.Controls)).not.toBeInTheDocument();
        expect(screen.queryByTestId(selectors.components.TimePicker.openButton)).not.toBeInTheDocument();
        expect(screen.queryByTestId(selectors.pages.Dashboard.SubMenu.submenuItem)).not.toBeInTheDocument();
        expect(screen.queryByTestId(selectors.components.DashboardLinks.container)).not.toBeInTheDocument();
      });

      it('keeps auto-refresh ticking once per interval while hidden and stops on unmount', () => {
        jest.useFakeTimers();
        try {
          const timeRange = new SceneTimeRange({ from: 'now-1h', to: 'now' });
          const onRefreshSpy = jest.spyOn(timeRange, 'onRefresh');
          const refreshPicker = new SceneRefreshPicker({ refresh: '5s', intervals: ['5s'] });
          const dashboard = new DashboardScene({
            uid: 'test-refresh',
            $timeRange: timeRange,
            controls: new DashboardControls({ hideControlsInKiosk: true, refreshPicker }),
          });
          const controls = dashboard.state.controls as DashboardControls;
          const { context, unmount } = renderInGrafanaContext(<controls.Component model={controls} />, KioskMode.Full);

          expect(refreshPicker.isActive).toBe(true);
          act(() => jest.advanceTimersByTime(10000));
          expect(onRefreshSpy).toHaveBeenCalledTimes(2);

          act(() => context.chrome.update({ kioskMode: undefined }));
          act(() => context.chrome.update({ kioskMode: KioskMode.Full }));
          act(() => jest.advanceTimersByTime(5000));
          expect(onRefreshSpy).toHaveBeenCalledTimes(3);

          unmount();
          expect(refreshPicker.isActive).toBe(false);
          act(() => jest.advanceTimersByTime(15000));
          expect(onRefreshSpy).toHaveBeenCalledTimes(3);
        } finally {
          jest.useRealTimers();
        }
      });

      it('activates the refresh picker as the setting is switched on and off mid-session', () => {
        const refreshPicker = new SceneRefreshPicker({ intervals: ['5s'] });
        const controls = new DashboardControls({ refreshPicker });
        const deactivate = controls.activate();
        controls.setState({ hideControlsInKiosk: true });
        expect(refreshPicker.isActive).toBe(true);
        controls.setState({ hideControlsInKiosk: false });
        expect(refreshPicker.isActive).toBe(false);
        deactivate();
      });

      it('restores controls on kiosk exit (including with viewPanel) and fails open for non-full or non-boolean states', async () => {
        const scene = buildTestScene({ hideControlsInKiosk: true });
        getDashboardSceneFor(scene).setState({ viewPanel: 'panel-1' });
        const { context } = renderInGrafanaContext(<scene.Component model={scene} />, KioskMode.Full);
        expect(screen.queryByTestId(selectors.pages.Dashboard.Controls)).not.toBeInTheDocument();

        act(() => context.chrome.update({ kioskMode: undefined }));
        expect(await screen.findByTestId(selectors.pages.Dashboard.Controls)).toBeInTheDocument();

        act(() => context.chrome.update({ kioskMode: 'tv' as unknown as KioskMode }));
        expect(screen.getByTestId(selectors.pages.Dashboard.Controls)).toBeInTheDocument();

        act(() => {
          scene.setState({ hideControlsInKiosk: 'true' as unknown as boolean });
          context.chrome.update({ kioskMode: KioskMode.Full });
        });
        expect(screen.getByTestId(selectors.pages.Dashboard.Controls)).toBeInTheDocument();
      });

      it('shows controls when entering panel edit mid-session in kiosk mode and hides them again on leave', () => {
        const panel = new VizPanel({ key: 'panel-1', pluginId: 'text' });
        new DashboardGridItem({ body: panel });
        const dashboard = new DashboardScene({
          uid: 'test-dashboard',
          controls: new DashboardControls({ hideControlsInKiosk: true }),
        });
        dashboard.activate();
        const controls = dashboard.state.controls as DashboardControls;

        renderInGrafanaContext(<controls.Component model={controls} />, KioskMode.Full);
        expect(screen.queryByTestId(selectors.pages.Dashboard.Controls)).not.toBeInTheDocument();

        act(() => dashboard.setState({ editPanel: buildPanelEditScene(panel) }));
        expect(screen.getByTestId(selectors.pages.Dashboard.Controls)).toBeInTheDocument();
        expect(screen.getByTestId('mock-panel-edit-controls')).toBeInTheDocument();

        act(() => dashboard.setState({ editPanel: undefined }));
        expect(screen.queryByTestId(selectors.pages.Dashboard.Controls)).not.toBeInTheDocument();
        expect(controls.state.refreshPicker.isActive).toBe(true);
      });
    });

    it('in edit mode, should render the "Add variable" button when hasControls returns false and time controls are hidden', async () => {
      setTestFlags({ dashboardNewLayouts: true });
      const controls = buildTestSceneWithEditable({
        editable: true,
        canEdit: true,
        isEditing: true,
      });
      controls.setState({ hideTimeControls: true });

      const renderer = renderInGrafanaContext(<controls.Component model={controls} />);

      expect(renderer.getByTestId(selectors.pages.Dashboard.Controls)).toBeInTheDocument();
      expect(renderer.queryByTestId(selectors.components.TimePicker.openButton)).not.toBeInTheDocument();
      expect(renderer.queryByTestId(selectors.components.RefreshPicker.runButtonV2)).not.toBeInTheDocument();
      expect(renderer.getByTestId(selectors.components.ControlsAddButton.triggerButton)).toBeInTheDocument();
    });

    it('should render Table view toggle in panel edit mode even when all other controls are hidden', () => {
      const panel = new VizPanel({ key: 'table-view-panel', pluginId: 'text' });
      new DashboardGridItem({ body: panel });

      const dashboard = new DashboardScene({
        uid: 'test-dashboard',
        controls: new DashboardControls({
          hideTimeControls: true,
          hideVariableControls: true,
          hideLinksControls: true,
          hideDashboardControls: true,
        }),
      });
      dashboard.setState({ editPanel: buildPanelEditScene(panel) });
      dashboard.activate();
      const controls = dashboard.state.controls as DashboardControls;

      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(screen.getByTestId('mock-panel-edit-controls')).toBeInTheDocument();
    });

    it('should render ScopesVariable Component even when hidden', () => {
      const scopeVariable = new ScopesVariable({
        enable: true,
      });

      const dashboard = new DashboardScene({
        uid: 'test-dashboard',
        $variables: new SceneVariableSet({
          variables: [scopeVariable],
        }),
        controls: new DashboardControls({
          hideTimeControls: true,
          hideVariableControls: true,
          hideLinksControls: true,
          hideDashboardControls: true,
        }),
      });

      dashboard.activate();

      const controls = dashboard.state.controls as DashboardControls;

      // Mock the Component getter - use 'as any' to bypass TypeScript's getter checking
      // Return a component function (not JSX directly) that renders our test element
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
      jest.spyOn(scopeVariable as any, 'Component', 'get').mockReturnValue(() => {
        return <div>Mocked Component</div>;
      });

      const renderer = renderInGrafanaContext(<controls.Component model={controls} />);

      // Verify UNSAFE_renderAsHidden is set (required for renderHiddenVariables to include it)
      expect(scopeVariable.UNSAFE_renderAsHidden).toBe(true);

      // Check that the mocked component is rendered - this proves renderHiddenVariables
      // accessed the Component getter and rendered it
      expect(renderer.getByText('Mocked Component')).toBeInTheDocument();

      jest.restoreAllMocks();
    });

    it('should show loading skeleton when default controls are loading', () => {
      const scene = buildTestScene();
      const dashboard = getDashboard(scene);
      dashboard.setState({ defaultVariablesLoading: true });

      const { container } = renderInGrafanaContext(<scene.Component model={scene} />);
      expect(container.querySelector('.react-loading-skeleton')).toBeInTheDocument();
    });

    it('should not show loading skeleton when default controls are done loading', () => {
      const scene = buildTestScene();
      const dashboard = getDashboard(scene);
      dashboard.setState({ defaultVariablesLoading: false, defaultLinksLoading: false });

      const { container } = renderInGrafanaContext(<scene.Component model={scene} />);
      expect(container.querySelector('.react-loading-skeleton')).not.toBeInTheDocument();
    });

    it.each([
      {
        title: 'should include only viewed panel ancestor section variables in panel view mode',
        sceneBuilder: buildPanelViewVariablesScene,
        expectedVisible: ['ancestorVar', 'dashboardVar', 'dupVar'],
        expectedHidden: ['otherSectionVar'],
      },
      {
        title: 'should include only edited panel ancestor section variables in panel edit mode',
        sceneBuilder: buildPanelEditVariablesScene,
        expectedVisible: ['ancestorVar', 'dashboardVar', 'dupVar'],
        expectedHidden: ['otherSectionVar'],
      },
      {
        title: 'should include edited panel ancestor section annotations in panel edit mode',
        sceneBuilder: () => buildPanelModeAnnotationsScene('edit'),
        expectedVisible: ['ancestorAnnotation'],
        expectedHidden: ['hiddenAnnotation', 'otherSectionAnnotation'],
      },
      {
        title: 'should include viewed panel ancestor section annotations in panel view mode',
        sceneBuilder: () => buildPanelModeAnnotationsScene('view'),
        expectedVisible: ['ancestorAnnotation'],
        expectedHidden: ['hiddenAnnotation', 'otherSectionAnnotation'],
      },
      {
        title: 'should hide repeat local section variables in panel edit mode',
        sceneBuilder: buildPanelEditSceneWithRepeatVariable,
        expectedVisible: ['repeatSource'],
        expectedUnique: ['repeatSource'],
      },
    ])('$title', async ({ sceneBuilder, expectedVisible, expectedHidden, expectedUnique }) => {
      await assertPanelEditVariableVisibility({
        sceneBuilder,
        expectedVisible,
        expectedHidden,
        expectedUnique,
      });
    });

    it('updates the viewed panel section annotation controls when the section annotations change', async () => {
      const { controls, ancestorSet } = buildPanelModeAnnotationsScene('view');
      renderInGrafanaContext(<controls.Component model={controls} />);
      expect(await screen.findByText('ancestorAnnotation')).toBeInTheDocument();

      act(() => ancestorSet.setState({ annotationLayers: [sectionAnnotation('addedAnnotation')] }));

      expect(await screen.findByText('addedAnnotation')).toBeInTheDocument();
      expect(screen.queryByText('ancestorAnnotation')).not.toBeInTheDocument();
    });

    it('still mounts ScopesVariable.Component when panel edit variables override is active', async () => {
      const scopeVariable = new ScopesVariable({ enable: true });

      jest
        .spyOn(scopeVariable as unknown as { Component: unknown }, 'Component', 'get')
        .mockReturnValue(() => <div data-testid="scopes-variable-mounted-for-sync">scopes-sync</div>);

      const { controls } = buildPanelEditControlsScene({
        uid: 'panel-edit-scopes-sync',
        editedPanelKey: 'edited-panel',
        rows: [
          new RowItem({
            title: 'Ancestor row',
            $variables: new SceneVariableSet({
              variables: [new TextBoxVariable({ name: 'ancestorVar', value: 'from-ancestor' })],
            }),
          }),
        ],
        dashboardVariables: [new TextBoxVariable({ name: 'dashboardVar', value: 'from-dashboard' }), scopeVariable],
      });

      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(await screen.findByTestId('scopes-variable-mounted-for-sync')).toBeInTheDocument();

      jest.restoreAllMocks();
    });
  });

  describe('UrlSync', () => {
    it('should return keys', () => {
      const scene = buildTestScene();
      // @ts-expect-error
      expect(scene._urlSync.getKeys()).toEqual([
        '_dash.hideTimePicker',
        '_dash.hideVariables',
        '_dash.hideLinks',
        '_dash.hideDashboardControls',
        '_dash.hidePlaylistNav',
      ]);
    });

    it('should not return url state for hide flags', () => {
      const scene = buildTestScene();
      expect(scene.getUrlState()).toEqual({});
      scene.setState({
        hideTimeControls: true,
        hideVariableControls: true,
        hideLinksControls: true,
        hideDashboardControls: true,
        hidePlaylistNav: true,
      });
      expect(scene.getUrlState()).toEqual({});
    });

    it('should update from url', () => {
      const scene = buildTestScene();
      scene.updateFromUrl({
        '_dash.hideTimePicker': 'true',
        '_dash.hideVariables': 'true',
        '_dash.hideLinks': 'true',
        '_dash.hideDashboardControls': 'true',
        '_dash.hidePlaylistNav': 'true',
      });
      expect(scene.state.hideTimeControls).toBeTruthy();
      expect(scene.state.hideVariableControls).toBeTruthy();
      expect(scene.state.hideLinksControls).toBeTruthy();
      expect(scene.state.hideDashboardControls).toBeTruthy();
      expect(scene.state.hidePlaylistNav).toBeTruthy();
      scene.updateFromUrl({
        '_dash.hideTimePicker': '',
        '_dash.hideVariables': '',
        '_dash.hideLinks': '',
        '_dash.hideDashboardControls': '',
        '_dash.hidePlaylistNav': '',
      });
      expect(scene.state.hideTimeControls).toBeTruthy();
      expect(scene.state.hideVariableControls).toBeTruthy();
      expect(scene.state.hideLinksControls).toBeTruthy();
      expect(scene.state.hideDashboardControls).toBeTruthy();
      expect(scene.state.hidePlaylistNav).toBeTruthy();
    });

    it('should not override state if no new state comes from url', () => {
      const scene = buildTestScene({
        hideTimeControls: true,
        hideVariableControls: true,
        hideLinksControls: true,
        hideDashboardControls: true,
        hidePlaylistNav: true,
      });
      scene.updateFromUrl({});
      expect(scene.state.hideTimeControls).toBeTruthy();
      expect(scene.state.hideVariableControls).toBeTruthy();
      expect(scene.state.hideLinksControls).toBeTruthy();
      expect(scene.state.hideDashboardControls).toBeTruthy();
      expect(scene.state.hidePlaylistNav).toBeTruthy();
    });

    it('should not call setState if no changes', () => {
      const scene = buildTestScene({
        hideTimeControls: true,
        hideVariableControls: true,
        hideLinksControls: true,
        hideDashboardControls: true,
        hidePlaylistNav: true,
      });
      const setState = jest.spyOn(scene, 'setState');

      scene.updateFromUrl({
        '_dash.hideTimePicker': 'true',
        '_dash.hideVariables': 'true',
        '_dash.hideLinks': 'true',
        '_dash.hideDashboardControls': 'true',
        '_dash.hidePlaylistNav': 'true',
      });

      expect(setState).toHaveBeenCalledTimes(0);
    });
  });

  describe('DashboardControlActions editable flag', () => {
    beforeEach(() => {
      setTestFlags({ dashboardNewLayouts: true });
      jest.mocked(playlistSrv.useState).mockReturnValue({ isPlaying: false });
    });

    afterEach(() => {
      jest.clearAllMocks();
    });

    it('should show EditDashboardSwitch when editable is true', async () => {
      const controls = buildTestSceneWithEditable({ editable: true, canEdit: true });
      renderInGrafanaContext(<controls.Component model={controls} />, undefined);

      expect(await screen.findByRole('button', { name: /edit/i })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /make editable/i })).not.toBeInTheDocument();
    });

    it('should not show EditDashboardSwitch or MakeDashboardEditableButton on mobile when mobileEditDeprecation is enabled', async () => {
      setTestFlags({ dashboardNewLayouts: true, 'grafana.mobileEditDeprecation': true });
      setMobileViewport();
      const controls = buildTestSceneWithEditable({ editable: true, canEdit: true });
      renderInGrafanaContext(<controls.Component model={controls} />, undefined);

      expect(screen.queryByRole('button', { name: /enter edit mode/i })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /make editable/i })).not.toBeInTheDocument();
    });

    it('should show MakeDashboardEditableButton when editable is false', async () => {
      const controls = buildTestSceneWithEditable({ editable: false, canEdit: false, canMakeEditable: true });
      renderInGrafanaContext(<controls.Component model={controls} />, undefined);

      expect(await screen.findByRole('button', { name: /make editable/i })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /^edit$/i })).not.toBeInTheDocument();
    });

    it('should not show MakeDashboardEditableButton on mobile when mobileEditDeprecation is enabled', async () => {
      setTestFlags({ dashboardNewLayouts: true, 'grafana.mobileEditDeprecation': true });
      setMobileViewport();
      const controls = buildTestSceneWithEditable({ editable: false, canEdit: false, canMakeEditable: true });
      renderInGrafanaContext(<controls.Component model={controls} />, undefined);

      expect(screen.queryByRole('button', { name: /make editable/i })).not.toBeInTheDocument();
    });

    it('should not show edit buttons when canEditDashboard returns false', async () => {
      const controls = buildTestSceneWithEditable({
        editable: true,
        canEdit: false,
        canMakeEditable: false,
        isSnapshot: true,
      });
      renderInGrafanaContext(<controls.Component model={controls} />, undefined);

      expect(screen.queryByRole('button', { name: /edit/i })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /make editable/i })).not.toBeInTheDocument();
    });

    it('should not show edit buttons when playlist is playing', async () => {
      jest.mocked(playlistSrv.useState).mockReturnValue({ isPlaying: true });

      const controls = buildTestSceneWithEditable({ editable: true, canEdit: true });
      renderInGrafanaContext(<controls.Component model={controls} />, undefined);

      expect(screen.queryByRole('button', { name: /^edit$/i })).not.toBeInTheDocument();
      expect(await screen.findByTestId(selectors.pages.Dashboard.DashNav.playlistControls.prev)).toBeInTheDocument();
      expect(await screen.findByTestId(selectors.pages.Dashboard.DashNav.playlistControls.stop)).toBeInTheDocument();
      expect(await screen.findByTestId(selectors.pages.Dashboard.DashNav.playlistControls.next)).toBeInTheDocument();
    });

    it('should not show EditDashboardSwitch when dashboard has no uid (new dashboard)', async () => {
      const controls = buildTestSceneWithEditable({ hasUid: false, editable: true, canEdit: true });

      renderInGrafanaContext(<controls.Component model={controls} />, undefined);

      expect(screen.queryByRole('button', { name: /edit/i })).not.toBeInTheDocument();
    });

    it('should not show Exit edit for a new dashboard in edit mode', () => {
      const controls = buildTestSceneWithEditable({ hasUid: false, editable: true, canEdit: true, isEditing: true });

      renderInGrafanaContext(<controls.Component model={controls} />, undefined);

      expect(screen.queryByTestId(selectors.components.NavToolbar.editDashboard.editButton)).not.toBeInTheDocument();
    });

    it('should show playlist nav buttons when hidePlaylistNav is undefined', async () => {
      jest.mocked(playlistSrv.useState).mockReturnValue({ isPlaying: true });

      const controls = buildTestSceneWithEditable({ editable: true, canEdit: true });
      renderInGrafanaContext(<controls.Component model={controls} />, undefined);

      expect(await screen.findByTestId(selectors.pages.Dashboard.DashNav.playlistControls.prev)).toBeInTheDocument();
      expect(await screen.findByTestId(selectors.pages.Dashboard.DashNav.playlistControls.stop)).toBeInTheDocument();
      expect(await screen.findByTestId(selectors.pages.Dashboard.DashNav.playlistControls.next)).toBeInTheDocument();
    });

    it('should hide playlist nav buttons when hidePlaylistNav is true', async () => {
      jest.mocked(playlistSrv.useState).mockReturnValue({ isPlaying: true });

      const controls = buildTestSceneWithEditable({ editable: true, canEdit: true });
      controls.setState({ hidePlaylistNav: true });
      renderInGrafanaContext(<controls.Component model={controls} />, undefined);

      expect(screen.queryByTestId(selectors.pages.Dashboard.DashNav.playlistControls.prev)).not.toBeInTheDocument();
      expect(await screen.findByTestId(selectors.pages.Dashboard.DashNav.playlistControls.stop)).toBeInTheDocument();
      expect(screen.queryByTestId(selectors.pages.Dashboard.DashNav.playlistControls.next)).not.toBeInTheDocument();
    });
  });

  describe('DashboardControlActions kiosk mode', () => {
    beforeEach(() => {
      jest.mocked(playlistSrv.useState).mockReturnValue({ isPlaying: false });
      setTestFlags({ dashboardNewLayouts: true });
    });

    afterEach(() => {
      jest.clearAllMocks();
    });

    it('should hide Edit and Share buttons in kiosk mode', async () => {
      const controls = buildTestSceneWithEditable({ editable: true, canEdit: true });
      renderInGrafanaContext(<controls.Component model={controls} />, KioskMode.Full);

      expect(screen.queryByTestId(selectors.components.NavToolbar.editDashboard.editButton)).not.toBeInTheDocument();
      expect(screen.queryByTestId(selectors.pages.Dashboard.DashNav.newShareButton.container)).not.toBeInTheDocument();
    });

    it('should show Edit and Share buttons when not in kiosk mode', async () => {
      const controls = buildTestSceneWithEditable({ editable: true, canEdit: true });
      renderInGrafanaContext(<controls.Component model={controls} />, undefined);

      expect(await screen.findByTestId(selectors.components.NavToolbar.editDashboard.editButton)).toBeInTheDocument();
    });

    // A draft has no uid until it's saved, but can be edited and saved like any new dashboard.
    it('should show Edit for a draft out of edit mode, not for another dashboard without a uid', async () => {
      const draft = buildTestSceneWithEditable({ hasUid: false, newDashboardUid: 'proposed-uid' });
      const { unmount } = renderInGrafanaContext(<draft.Component model={draft} />, undefined);
      expect(await screen.findByTestId(selectors.components.NavToolbar.editDashboard.editButton)).toBeInTheDocument();
      unmount();

      const unsaved = buildTestSceneWithEditable({ hasUid: false });
      renderInGrafanaContext(<unsaved.Component model={unsaved} />, undefined);
      expect(screen.queryByTestId(selectors.components.NavToolbar.editDashboard.editButton)).not.toBeInTheDocument();
    });
  });

  describe('DashboardControlActions save button visibility', () => {
    const mockedContextSrv = jest.mocked(contextSrv);

    beforeEach(() => {
      setTestFlags({ dashboardNewLayouts: true });
      jest.mocked(playlistSrv.useState).mockReturnValue({ isPlaying: false });
      mockedContextSrv.hasEditPermissionInFolders = false;
    });

    afterEach(() => {
      jest.clearAllMocks();
    });

    it('should show save button when user has canSave permission and is editing', async () => {
      const controls = buildTestSceneWithEditable({ canSave: true, canEdit: true, isEditing: true });
      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(await screen.findByTestId(selectors.components.NavToolbar.editDashboard.saveButton)).toBeInTheDocument();
    });

    it('should show save button when user has folder edit permission and is editing', async () => {
      mockedContextSrv.hasEditPermissionInFolders = true;
      const controls = buildTestSceneWithEditable({ canSave: false, canEdit: true, isEditing: true });
      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(await screen.findByText('Save as copy')).toBeInTheDocument();
    });

    it('should not show save button when user lacks both canSave and folder edit permission', () => {
      mockedContextSrv.hasEditPermissionInFolders = false;
      const controls = buildTestSceneWithEditable({ canSave: false, canEdit: true, isEditing: true });
      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(screen.queryByTestId(selectors.components.NavToolbar.editDashboard.saveButton)).not.toBeInTheDocument();
      expect(screen.queryByText('Save as copy')).not.toBeInTheDocument();
    });

    it('should not show save button in Viewing mode, even with unsaved changes', () => {
      setTestFlags({ dashboardNewLayouts: true, 'grafana.dashboardPreviewMode': true });
      const controls = buildTestSceneWithEditable({ canSave: true, canEdit: true, isEditing: true });
      getDashboard(controls).setState({ mode: 'view', isDirty: true });
      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(screen.queryByTestId(selectors.components.NavToolbar.editDashboard.saveButton)).not.toBeInTheDocument();
    });

    it.each([
      [false, 'not show'],
      [true, 'show'],
    ])('should %2$s save button when Composer is over %1$s Editing', (composerEditing) => {
      setTestFlags({ dashboardNewLayouts: true, 'grafana.dashboardPreviewMode': true });
      const controls = buildTestSceneWithEditable({ canSave: true, canEdit: true, isEditing: true });
      getDashboard(controls).setState({ mode: 'composer', composerEditing, isDirty: true });
      renderInGrafanaContext(<controls.Component model={controls} />);

      const save = screen.queryByTestId(selectors.components.NavToolbar.editDashboard.saveButton);
      expect(Boolean(save)).toBe(composerEditing);
    });
  });

  describe('Undo and redo', () => {
    const undoTestId = selectors.pages.Dashboard.EditHistory.undo;
    const redoTestId = selectors.pages.Dashboard.EditHistory.redo;

    beforeEach(() => {
      jest.mocked(playlistSrv.useState).mockReturnValue({ isPlaying: false });
      setTestFlags({ dashboardNewLayouts: true });
    });

    afterEach(() => {
      jest.clearAllMocks();
    });

    function editAction(description: string) {
      return {
        meta: { actionId: 'panel.move' as const },
        source: new VizPanel({ pluginId: 'text' }),
        description,
        perform: jest.fn(),
        undo: jest.fn(),
      };
    }

    it('renders undo and redo directly before the save button while editing', async () => {
      const controls = buildTestSceneWithEditable({ canSave: true, isEditing: true });
      renderInGrafanaContext(<controls.Component model={controls} />);

      const undo = await screen.findByTestId(undoTestId);
      const redo = screen.getByTestId(redoTestId);
      const save = screen.getByTestId(selectors.components.NavToolbar.editDashboard.saveButton);
      const timePicker = screen.getByTestId(selectors.components.TimePicker.openButton);

      expect(timePicker.compareDocumentPosition(undo) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      expect(undo.compareDocumentPosition(redo) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      expect(redo.parentElement?.nextElementSibling).toContainElement(save);
    });

    it('disables both buttons when there is nothing to undo or redo', async () => {
      const controls = buildTestSceneWithEditable({ isEditing: true });
      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(await screen.findByTestId(undoTestId)).toBeDisabled();
      expect(screen.getByTestId(redoTestId)).toBeDisabled();
    });

    it('names the action in the tooltip and undoes or redoes it on click', async () => {
      const controls = buildTestSceneWithEditable({ isEditing: true });
      const sidebar = getDashboard(controls).state.sidebar;
      const undoAction = jest.spyOn(sidebar, 'undoAction').mockImplementation(() => {});
      const redoAction = jest.spyOn(sidebar, 'redoAction').mockImplementation(() => {});
      sidebar.setState({ undoStack: [editAction('Move panel')], redoStack: [editAction('Remove panel')] });
      renderInGrafanaContext(<controls.Component model={controls} />);

      const undo = await screen.findByRole('button', { name: 'Undo' });
      const redo = screen.getByRole('button', { name: 'Redo' });

      await userEvent.hover(undo);
      expect(await screen.findByText('Undo: Move panel')).toBeInTheDocument();
      await userEvent.hover(redo);
      expect(await screen.findByText('Redo: Remove panel')).toBeInTheDocument();

      await userEvent.click(undo);
      await userEvent.click(redo);

      expect(undoAction).toHaveBeenCalledTimes(1);
      expect(redoAction).toHaveBeenCalledTimes(1);
    });

    it('keeps pointer presses from reaching the selection-clearing controls row', async () => {
      const controls = buildTestSceneWithEditable({ isEditing: true });
      const sidebar = getDashboard(controls).state.sidebar;
      jest.spyOn(sidebar, 'undoAction').mockImplementation(() => {});
      sidebar.setState({ undoStack: [editAction('Move panel')] });
      const clearSelection = jest.fn();
      renderInGrafanaContext(
        // eslint-disable-next-line jsx-a11y/no-static-element-interactions
        <div onPointerDown={clearSelection}>
          <controls.Component model={controls} />
        </div>
      );

      await userEvent.click(await screen.findByRole('button', { name: 'Undo' }));

      expect(clearSelection).not.toHaveBeenCalled();
    });

    it('still renders when the time controls are hidden', async () => {
      const controls = buildTestSceneWithEditable({ isEditing: true });
      controls.setState({ hideTimeControls: true });
      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(await screen.findByTestId(undoTestId)).toBeInTheDocument();
      expect(screen.queryByTestId(selectors.components.TimePicker.openButton)).not.toBeInTheDocument();
    });

    it('is hidden when the dashboard is not being edited', async () => {
      const controls = buildTestSceneWithEditable({ isEditing: false });
      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(await screen.findByTestId(selectors.components.TimePicker.openButton)).toBeInTheDocument();
      expect(screen.queryByTestId(undoTestId)).not.toBeInTheDocument();
    });

    it('is hidden in kiosk mode', async () => {
      const controls = buildTestSceneWithEditable({ isEditing: true });
      renderInGrafanaContext(<controls.Component model={controls} />, KioskMode.Full);

      expect(await screen.findByTestId(selectors.components.TimePicker.openButton)).toBeInTheDocument();
      expect(screen.queryByTestId(undoTestId)).not.toBeInTheDocument();
    });

    it('is hidden in panel edit', () => {
      const { controls, dashboard } = buildPanelEditControlsScene({
        uid: 'panel-edit-undo',
        editedPanelKey: 'edited-panel',
        rows: [new RowItem({ title: 'Row' })],
        dashboardVariables: [],
      });
      dashboard.setState({ isEditing: true });
      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.backToDashboardButton)
      ).toBeInTheDocument();
      expect(screen.queryByTestId(undoTestId)).not.toBeInTheDocument();
    });
  });

  describe('Panel edit buttons', () => {
    beforeEach(() => {
      jest.mocked(playlistSrv.useState).mockReturnValue({ isPlaying: false });
    });

    afterEach(() => {
      jest.clearAllMocks();
    });

    it('renders Discard and Back buttons when editing a regular panel', () => {
      const { controls } = buildPanelEditControlsScene({
        uid: 'panel-edit-buttons',
        editedPanelKey: 'edited-panel',
        rows: [new RowItem({ title: 'Row' })],
        dashboardVariables: [],
      });

      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.discardChangesButton)
      ).toBeInTheDocument();
      expect(
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.backToDashboardButton)
      ).toBeInTheDocument();
    });

    it('disables the Discard button until the edited panel is dirty', async () => {
      const { controls, editPanel } = buildPanelEditControlsScene({
        uid: 'panel-edit-dirty',
        editedPanelKey: 'edited-panel',
        rows: [new RowItem({ title: 'Row' })],
        dashboardVariables: [],
      });

      renderInGrafanaContext(<controls.Component model={controls} />);

      // @grafana/ui Button signals the disabled state via aria-disabled rather than the native attribute.
      expect(screen.getByTestId(selectors.components.NavToolbar.editDashboard.discardChangesButton)).toHaveAttribute(
        'aria-disabled',
        'true'
      );

      await act(async () => {
        editPanel.setState({ isDirty: true });
      });

      expect(screen.getByTestId(selectors.components.NavToolbar.editDashboard.discardChangesButton)).toHaveAttribute(
        'aria-disabled',
        'false'
      );
    });

    it('discards the panel changes via PanelEditor.onDiscard when Discard is clicked', async () => {
      const { controls, editPanel } = buildPanelEditControlsScene({
        uid: 'panel-edit-discard',
        editedPanelKey: 'edited-panel',
        rows: [new RowItem({ title: 'Row' })],
        dashboardVariables: [],
      });
      const discardSpy = jest.spyOn(editPanel, 'onDiscard').mockImplementation(() => {});

      renderInGrafanaContext(<controls.Component model={controls} />);

      await act(async () => {
        editPanel.setState({ isDirty: true });
      });
      await act(async () => {
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.discardChangesButton).click();
      });

      expect(discardSpy).toHaveBeenCalledTimes(1);
    });

    it('uses the shortened "Discard" label with the full tooltip', () => {
      const { controls } = buildPanelEditControlsScene({
        uid: 'panel-edit-discard-label',
        editedPanelKey: 'edited-panel',
        rows: [new RowItem({ title: 'Row' })],
        dashboardVariables: [],
      });

      renderInGrafanaContext(<controls.Component model={controls} />);

      const discardButton = screen.getByTestId(selectors.components.NavToolbar.editDashboard.discardChangesButton);
      expect(discardButton).toHaveTextContent('Discard');
      expect(discardButton).not.toHaveTextContent('Discard panel');
    });

    it('navigates back to the dashboard when Back is clicked', async () => {
      const partialSpy = jest.spyOn(locationService, 'partial').mockImplementation(() => {});
      const { controls } = buildPanelEditControlsScene({
        uid: 'panel-edit-back',
        editedPanelKey: 'edited-panel',
        rows: [new RowItem({ title: 'Row' })],
        dashboardVariables: [],
      });

      renderInGrafanaContext(<controls.Component model={controls} />);

      await act(async () => {
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.backToDashboardButton).click();
      });

      expect(partialSpy).toHaveBeenCalledWith({ viewPanel: null, editPanel: null });
    });

    it('wires the library panel Unlink and Save buttons to their handlers', async () => {
      const { dashboard, controls } = buildLibraryPanelEditControlsScene();
      const editPanel = dashboard.state.editPanel!;
      const unlinkSpy = jest.spyOn(editPanel, 'onUnlinkLibraryPanel').mockImplementation(() => {});
      const saveSpy = jest.spyOn(editPanel, 'onSaveLibraryPanel').mockImplementation(() => {});

      renderInGrafanaContext(<controls.Component model={controls} />);

      await act(async () => {
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.unlinkLibraryPanelButton).click();
      });
      await act(async () => {
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.saveLibraryPanelButton).click();
      });

      expect(unlinkSpy).toHaveBeenCalledTimes(1);
      expect(saveSpy).toHaveBeenCalledTimes(1);
    });

    it('renders library panel actions with short labels and full tooltips instead of Back', async () => {
      const user = userEvent.setup();
      const { controls } = buildLibraryPanelEditControlsScene();

      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.discardChangesButton)
      ).toBeInTheDocument();
      expect(
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.unlinkLibraryPanelButton)
      ).toBeInTheDocument();
      expect(
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.saveLibraryPanelButton)
      ).toBeInTheDocument();
      expect(
        screen.queryByTestId(selectors.components.NavToolbar.editDashboard.backToDashboardButton)
      ).not.toBeInTheDocument();

      const discardButton = screen.getByTestId(selectors.components.NavToolbar.editDashboard.discardChangesButton);
      const unlinkButton = screen.getByTestId(selectors.components.NavToolbar.editDashboard.unlinkLibraryPanelButton);
      const saveButton = screen.getByTestId(selectors.components.NavToolbar.editDashboard.saveLibraryPanelButton);

      // Button faces are the shortened single-verb labels, not the full phrases.
      expect(discardButton).toHaveTextContent('Discard');
      expect(discardButton).not.toHaveTextContent('Discard library panel changes');
      expect(unlinkButton).toHaveTextContent('Unlink');
      expect(unlinkButton).not.toHaveTextContent('Unlink library panel');
      expect(saveButton).toHaveTextContent('Save');
      expect(saveButton).not.toHaveTextContent('Save library panel');

      // The full description moves into the tooltip so the meaning is still discoverable on hover.
      await user.hover(saveButton);
      expect(await screen.findByRole('tooltip', { name: 'Save library panel' })).toBeInTheDocument();
    });

    it('swaps library actions for the regular Discard/Back set when the panel is unlinked', async () => {
      const { dashboard, controls } = buildLibraryPanelEditControlsScene();
      const panel = dashboard.state.editPanel!.state.panelRef.resolve();

      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.unlinkLibraryPanelButton)
      ).toBeInTheDocument();

      // Unlinking removes the library behavior from the panel.
      await act(async () => {
        panel.setState({ $behaviors: [] });
      });

      expect(
        screen.queryByTestId(selectors.components.NavToolbar.editDashboard.unlinkLibraryPanelButton)
      ).not.toBeInTheDocument();
      expect(
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.backToDashboardButton)
      ).toBeInTheDocument();
    });

    it('renders the panel edit actions even when new layouts is off', () => {
      setTestFlags({ dashboardNewLayouts: false });
      const { controls } = buildPanelEditControlsScene({
        uid: 'panel-edit-flag-off',
        editedPanelKey: 'edited-panel',
        rows: [new RowItem({ title: 'Row' })],
        dashboardVariables: [],
      });

      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.discardChangesButton)
      ).toBeInTheDocument();
      expect(
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.backToDashboardButton)
      ).toBeInTheDocument();
    });

    it('renders the panel edit actions even when the dashboard contributes no other controls', () => {
      const panel = new VizPanel({ key: 'panel-no-controls', pluginId: 'text' });
      new DashboardGridItem({ body: panel });
      const dashboard = new DashboardScene({
        uid: 'no-controls-panel-edit',
        // hideTimeControls + no variables/links/dashboard-controls makes hasControls() return false.
        controls: new DashboardControls({ hideTimeControls: true }),
      });
      dashboard.setState({ editPanel: buildPanelEditScene(panel) });
      dashboard.activate();
      const controls = dashboard.state.controls as DashboardControls;

      expect(controls.hasControls()).toBe(false);

      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.discardChangesButton)
      ).toBeInTheDocument();
      expect(
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.backToDashboardButton)
      ).toBeInTheDocument();
    });

    it('hides the dashboard save button while editing a library panel', () => {
      jest.mocked(contextSrv).hasEditPermissionInFolders = false;
      const { dashboard, controls } = buildLibraryPanelEditControlsScene();
      dashboard.setState({ isEditing: true, meta: { canSave: true } });

      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(screen.queryByTestId(selectors.components.NavToolbar.editDashboard.saveButton)).not.toBeInTheDocument();
      expect(
        screen.getByTestId(selectors.components.NavToolbar.editDashboard.saveLibraryPanelButton)
      ).toBeInTheDocument();
    });

    it('shows the dashboard save button while editing a regular panel', () => {
      jest.mocked(contextSrv).hasEditPermissionInFolders = false;
      const { dashboard, controls } = buildPanelEditControlsScene({
        uid: 'panel-edit-save',
        editedPanelKey: 'edited-panel',
        rows: [new RowItem({ title: 'Row' })],
        dashboardVariables: [],
      });
      dashboard.setState({ isEditing: true, meta: { canSave: true } });

      renderInGrafanaContext(<controls.Component model={controls} />);

      expect(screen.getByTestId(selectors.components.NavToolbar.editDashboard.saveButton)).toBeInTheDocument();
    });
  });

  describe('scopes dashboards navigation toggle', () => {
    beforeEach(() => {
      mockUseScopes.mockReturnValue({ state: { enabled: true } } as ReturnType<typeof useScopes>);
      mockUseFlagScopesDashboardsMegaMenu.mockReturnValue(false);
    });

    afterEach(() => {
      mockUseFlagScopesDashboardsMegaMenu.mockReturnValue(false);
    });

    it('hides the toggle when the mega-menu flag is on, even with scopeFilters enabled', async () => {
      await act(async () => {
        setTestFlags({ [FlagKeys.ScopeFilters]: true });
      });
      mockUseFlagScopesDashboardsMegaMenu.mockReturnValue(true);

      const scene = buildTestScene();
      const renderer = renderInGrafanaContext(<scene.Component model={scene} />);

      expect(renderer.queryByTestId('scopes-dashboards-expand')).not.toBeInTheDocument();
    });

    it('shows the toggle when the mega-menu flag is off and scopeFilters is enabled', async () => {
      await act(async () => {
        setTestFlags({ [FlagKeys.ScopeFilters]: true });
      });
      mockUseFlagScopesDashboardsMegaMenu.mockReturnValue(false);

      const scene = buildTestScene();
      const renderer = renderInGrafanaContext(<scene.Component model={scene} />);

      expect(renderer.queryByTestId('scopes-dashboards-expand')).toBeInTheDocument();
    });

    it('hides the toggle when scopeFilters is off, even with the mega-menu flag off', async () => {
      await act(async () => {
        setTestFlags({ [FlagKeys.ScopeFilters]: false });
      });
      mockUseFlagScopesDashboardsMegaMenu.mockReturnValue(false);

      const scene = buildTestScene();
      const renderer = renderInGrafanaContext(<scene.Component model={scene} />);

      expect(renderer.queryByTestId('scopes-dashboards-expand')).not.toBeInTheDocument();
    });
  });
});

function buildTestSceneWithEditable(options: {
  hasUid?: boolean;
  editable?: boolean;
  isEditing?: boolean;
  canEdit?: boolean;
  canSave?: boolean;
  canMakeEditable?: boolean;
  isSnapshot?: boolean;
  newDashboardUid?: string;
}): DashboardControls {
  const {
    editable = true,
    isEditing,
    canEdit = true,
    canSave,
    canMakeEditable = false,
    isSnapshot = false,
    hasUid = true,
    newDashboardUid,
  } = options;

  const dashboard = new DashboardScene({
    uid: hasUid ? 'test-uid' : undefined,
    editable,
    isEditing,
    meta: {
      canEdit,
      canSave,
      canMakeEditable,
      isSnapshot,
      ...(newDashboardUid ? { newDashboardUid } : {}),
    },
    controls: new DashboardControls({}),
  });

  dashboard.activate();

  return dashboard.state.controls as DashboardControls;
}

function getDashboard(controls: DashboardControls): DashboardScene {
  return getDashboardSceneFor(controls);
}

function buildTestScene(state?: Partial<DashboardControlsState>): DashboardControls {
  const variable = new TextBoxVariable({
    name: 'A',
    label: 'A',
    description: 'A',
    type: 'textbox',
    value: 'Text',
  });
  const dashboard = new DashboardScene({
    uid: 'A',
    links: [
      {
        title: 'Link',
        url: 'http://localhost:3000/$A',
        type: 'link',
        asDropdown: false,
        icon: '',
        includeVars: true,
        keepTime: true,
        tags: [],
        targetBlank: false,
        tooltip: 'Link',
      },
      {
        title: 'Link (dashboard controls)',
        url: 'http://localhost:3000/$A',
        type: 'link',
        asDropdown: false,
        icon: '',
        includeVars: true,
        keepTime: true,
        tags: [],
        targetBlank: false,
        tooltip: 'Link',
        placement: 'inControlsMenu',
      },
    ],
    $variables: new SceneVariableSet({
      variables: [variable],
    }),
    controls: new DashboardControls({
      ...state,
    }),
  });

  dashboard.activate();
  variable.activate();

  return dashboard.state.controls as DashboardControls;
}

async function assertPanelEditVariableVisibility({
  sceneBuilder,
  expectedVisible = [],
  expectedHidden = [],
  expectedUnique = [],
}: {
  sceneBuilder: () => { controls: DashboardControls };
  expectedVisible?: string[];
  expectedHidden?: string[];
  expectedUnique?: string[];
}) {
  const { controls } = sceneBuilder();
  renderInGrafanaContext(<controls.Component model={controls} />);

  for (const variableName of expectedVisible) {
    expect(await screen.findByText(variableName)).toBeInTheDocument();
  }

  for (const variableName of expectedHidden) {
    expect(screen.queryByText(variableName)).not.toBeInTheDocument();
  }

  for (const variableName of expectedUnique) {
    expect(screen.queryAllByText(variableName)).toHaveLength(1);
  }
}

function buildPanelEditVariablesScene() {
  return buildPanelEditControlsScene({
    uid: 'panel-edit-variables',
    editedPanelKey: 'edited-panel',
    rows: [
      new RowItem({
        title: 'Ancestor row',
        $variables: new SceneVariableSet({
          variables: [
            new TextBoxVariable({ name: 'ancestorVar', value: 'from-ancestor' }),
            new TextBoxVariable({ name: 'dupVar', value: 'from-ancestor' }),
          ],
        }),
      }),
      new RowItem({
        title: 'Other row',
        $variables: new SceneVariableSet({
          variables: [new TextBoxVariable({ name: 'otherSectionVar', value: 'other' })],
        }),
      }),
    ],
    dashboardVariables: [
      new TextBoxVariable({ name: 'dashboardVar', value: 'from-dashboard' }),
      new TextBoxVariable({ name: 'dupVar', value: 'from-dashboard' }),
    ],
  });
}

function buildPanelViewVariablesScene() {
  const { dashboard, controls, editedPanel } = buildPanelEditControlsScene({
    uid: 'panel-view-variables',
    editedPanelKey: 'edited-panel',
    rows: [
      new RowItem({
        title: 'Ancestor row',
        $variables: new SceneVariableSet({
          variables: [
            new TextBoxVariable({ name: 'ancestorVar', value: 'from-ancestor' }),
            new TextBoxVariable({ name: 'dupVar', value: 'from-ancestor' }),
          ],
        }),
      }),
      new RowItem({
        title: 'Other row',
        $variables: new SceneVariableSet({
          variables: [new TextBoxVariable({ name: 'otherSectionVar', value: 'other' })],
        }),
      }),
    ],
    dashboardVariables: [
      new TextBoxVariable({ name: 'dashboardVar', value: 'from-dashboard' }),
      new TextBoxVariable({ name: 'dupVar', value: 'from-dashboard' }),
    ],
  });

  dashboard.setState({ editPanel: undefined, viewPanel: editedPanel.getPathId() });

  return { controls };
}

function sectionAnnotation(name: string, isHidden = false) {
  return new DashboardAnnotationsDataLayer({
    name,
    isHidden,
    isEnabled: false,
    query: { name, enable: false, iconColor: 'red' },
  });
}

function buildPanelModeAnnotationsScene(mode: 'edit' | 'view') {
  const ancestorSet = new DashboardDataLayerSet({
    annotationLayers: [sectionAnnotation('ancestorAnnotation'), sectionAnnotation('hiddenAnnotation', true)],
  });
  const { dashboard, controls, editedPanel } = buildPanelEditControlsScene({
    uid: `panel-${mode}-annotations`,
    editedPanelKey: 'edited-panel',
    rows: [
      new RowItem({ title: 'Ancestor row', $data: ancestorSet }),
      new RowItem({
        title: 'Other row',
        $data: new DashboardDataLayerSet({ annotationLayers: [sectionAnnotation('otherSectionAnnotation')] }),
      }),
    ],
    dashboardVariables: [],
  });

  if (mode === 'view') {
    dashboard.setState({ editPanel: undefined, viewPanel: editedPanel.getPathId() });
  }

  return { controls, ancestorSet };
}

function buildPanelEditSceneWithRepeatVariable() {
  return buildPanelEditControlsScene({
    uid: 'panel-edit-repeat',
    editedPanelKey: 'repeat-panel',
    rows: [
      new RowItem({
        title: 'Repeat row',
        repeatByVariable: 'repeatSource',
        $variables: new SceneVariableSet({
          variables: [
            new LocalValueVariable({ name: 'repeatSource', value: 'local-repeat-value', text: 'local-repeat-value' }),
            new CustomVariable({ name: 'repeatSource', query: 'sec1,sec2', value: ['sec1'], text: ['sec1'] }),
          ],
        }),
      }),
    ],
    dashboardVariables: [new TextBoxVariable({ name: 'dashboardVar', value: 'from-dashboard' })],
  });
}

function buildPanelEditControlsScene({
  uid,
  editedPanelKey,
  rows,
  dashboardVariables,
}: {
  uid: string;
  editedPanelKey: string;
  rows: RowItem[];
  dashboardVariables: SceneVariable[];
}) {
  const editedPanel = new VizPanel({ key: editedPanelKey, pluginId: 'text' });
  const rowItems = rows.map((row, index) => {
    const isEditedPanelRow = index === 0;
    const panel = isEditedPanelRow ? editedPanel : new VizPanel({ key: `other-panel-${index}`, pluginId: 'text' });
    const gridItem = new DashboardGridItem({ body: panel });

    row.setState({
      layout: new DefaultGridLayoutManager({
        grid: new SceneGridLayout({ children: [gridItem] }),
      }),
    });

    return row;
  });

  const dashboard = new DashboardScene({
    uid,
    $variables: new SceneVariableSet({
      variables: dashboardVariables,
    }),
    body: new RowsLayoutManager({ rows: rowItems }),
    controls: new DashboardControls({}),
  });

  const editPanel = buildPanelEditScene(editedPanel);
  dashboard.setState({ editPanel });
  dashboard.activate();

  return { dashboard, controls: dashboard.state.controls as DashboardControls, editedPanel, editPanel };
}

function buildLibraryPanelEditControlsScene() {
  const panel = new VizPanel({ key: 'lib-panel-1', pluginId: 'text' });
  panel.setState({
    $behaviors: [
      new LibraryPanelBehavior({
        isLoaded: true,
        uid: 'uid',
        name: 'libraryPanelName',
        _loadedPanel: { uid: 'uid', name: 'libraryPanelName', model: { type: 'text' }, type: 'panel', version: 1 },
      }),
    ],
  });
  new DashboardGridItem({ body: panel });

  const dashboard = new DashboardScene({
    uid: 'library-panel-edit',
    controls: new DashboardControls({}),
  });

  dashboard.setState({ editPanel: buildPanelEditScene(panel) });
  dashboard.activate();

  return { dashboard, controls: dashboard.state.controls as DashboardControls };
}
