import { cloneDeep } from 'lodash';
import { useContext } from 'react';
import { createPortal } from 'react-dom';
import { Subscription } from 'rxjs';
import { getGrafanaContextMock } from 'test/mocks/getGrafanaContextMock';
import { act, getWrapper, render, screen, userEvent, waitFor, within } from 'test/test-utils';

import {
  getDefaultTimeRange,
  LoadingState,
  type PanelPluginVisualizationSuggestion,
  presetsQuickEdit,
  rangeQuickEdit,
  thresholdsQuickEdit,
  toDataFrame,
} from '@grafana/data';
import { getPanelPlugin } from '@grafana/data/test';
import { selectors } from '@grafana/e2e-selectors';
import { locationService, setPluginImportUtils } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { AdHocFiltersVariable, SceneDataNode, SceneVariableSet, VizPanel, VizPanelMenu } from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { Dropdown, ElementSelectionContext, IconButton, Menu } from '@grafana/ui';
import { PanelChromeHeaderControlsContext } from '@grafana/ui/internal';
import { appEvents } from 'app/core/app_events';
import { areOptionEditorsPreloaded, preloadOptionEditors } from 'app/core/components/OptionsUI/registry';
import { setMobileViewport } from 'app/features/dashboard-scene/utils/mobileViewportTestUtils';
import { getPluginPresets } from 'app/features/panel/presets/getPresets';
import { playlistSrv } from 'app/features/playlist/PlaylistSrv';
import { barGaugePresetsSupplier } from 'app/plugins/panel/bargauge/presets';
import { gaugePresetsSupplier } from 'app/plugins/panel/gauge/presets';
import { KioskMode } from 'app/types/dashboard';
import { ShowConfirmModalEvent } from 'app/types/events';

import { type ComposerOverlayState, type ComposerSession } from '../../composer/ComposerSession';
import { transformSceneToSaveModel } from '../../serialization/transformSceneToSaveModel';
import { getCloneKey } from '../../utils/clone';
import { DashboardInteractions } from '../../utils/interactions';
import { activateFullSceneTree } from '../../utils/test-utils';
import { tryGetExploreUrlForPanel } from '../../utils/urlBuilders';
import { DashboardScene } from '../DashboardScene';
import { VizPanelHeaderActions } from '../VizPanelHeaderActions';
import { getDashboardMode } from '../dashboardModes';
import { DashboardGridItem } from '../layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from '../layout-default/DefaultGridLayoutManager';
import { RowItem } from '../layout-rows/RowItem';
import { RowsLayoutManager } from '../layout-rows/RowsLayoutManager';

import { WAIT_FOR_MOUSE_REST_DURATION_MS } from './EditActionsPopover';
import { usePanelActionsOverlayOpenChange } from './PanelActionsOverlayContext';
import { PanelActionsWrapper } from './PanelActionsPopover';

jest.mock('app/core/app_events', () => ({
  appEvents: {
    subscribe: jest.fn(),
    publish: jest.fn(),
  },
}));
const mockPublishAppEvent = jest.mocked(appEvents.publish);

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  locationService: {
    ...jest.requireActual('@grafana/runtime').locationService,
    partial: jest.fn(),
  },
}));
const mockLocationServicePartial = jest.mocked(locationService.partial);

// The preset cards render panel previews, which need the full plugin rendering pipeline, so each is a plain button.
jest.mock('app/features/panel/components/VizTypePicker/VisualizationCardGrid', () => ({
  VisualizationCardGrid: ({
    items,
    onItemClick,
  }: {
    items: PanelPluginVisualizationSuggestion[];
    onItemClick: (item: PanelPluginVisualizationSuggestion, index: number) => void;
  }) => (
    <div>
      {items.map((item, index) => (
        <button key={item.hash} onClick={() => onItemClick(item, index)}>
          {item.name}
        </button>
      ))}
    </div>
  ),
}));

jest.mock('app/core/components/OptionsUI/registry', () => {
  const registry = jest.requireActual('app/core/components/OptionsUI/registry');
  return {
    ...registry,
    areOptionEditorsPreloaded: jest.fn(registry.areOptionEditorsPreloaded),
    preloadOptionEditors: jest.fn(registry.preloadOptionEditors),
  };
});

// jsdom has no hover media features, which would turn off the edit actions used when `grafana.panelActionsPopover` is off.
jest.mock('./EditActionsPopover', () => ({
  ...jest.requireActual('./EditActionsPopover'),
  useHoverPopoverSupported: () => true,
}));

jest.mock('../../utils/urlBuilders', () => ({
  ...jest.requireActual('../../utils/urlBuilders'),
  tryGetExploreUrlForPanel: jest.fn(() => Promise.resolve('/explore?left=panel-1')),
}));

async function hoverAndRest(element: HTMLElement) {
  jest.useFakeTimers();
  try {
    const user = userEvent.setup({ advanceTimers: jest.advanceTimersByTime });
    await user.hover(element);
    await act(async () => {
      jest.advanceTimersByTime(WAIT_FOR_MOUSE_REST_DURATION_MS);
    });
  } finally {
    jest.useRealTimers();
  }
}

async function setPanelActionsPopoverFlag(value: boolean) {
  await act(async () => {
    setTestFlags({ [FlagKeys.GrafanaPanelActionsPopover]: value });
  });
}

function createPanel(overrides: Partial<ConstructorParameters<typeof VizPanel>[0]> = {}) {
  return new VizPanel({
    title: 'Test panel',
    pluginId: 'timeseries',
    key: 'panel-1',
    menu: new VizPanelMenu({ items: [{ text: 'Inspect' }] }),
    ...overrides,
  });
}

function createDashboard(panel: VizPanel, state: Partial<ConstructorParameters<typeof DashboardScene>[0]> = {}) {
  return new DashboardScene({
    editable: true,
    meta: { canEdit: true, canSave: true },
    body: DefaultGridLayoutManager.fromVizPanels([panel]),
    ...state,
  });
}

function composerSession(state: Pick<ComposerSession, 'assistantWorking'>): ComposerSession {
  return {
    ...state,
    subscribe: () => () => {},
    getOverlayState: () => ({ picking: false, paused: false, capturing: false }),
  } as unknown as ComposerSession;
}

function buildDashboardWithRepeatedRow() {
  const panel = createPanel();
  const row = new RowItem({
    key: 'row-1',
    layout: DefaultGridLayoutManager.fromVizPanels([panel]),
  });
  const cloneKey = getCloneKey('row-1', 1);
  const repeatedRow = row.clone({
    key: cloneKey,
    repeatSourceKey: 'row-1',
    layout: row.getLayout().cloneLayout(cloneKey, false),
  });
  row.setState({ repeatedRows: [repeatedRow] });
  const dashboard = new DashboardScene({
    editable: true,
    meta: { canEdit: true, canSave: true },
    isEditing: true,
    body: new RowsLayoutManager({ rows: [row] }),
  });

  return { dashboard, panel: repeatedRow.getLayout().getVizPanels()[0] };
}

/** Stands in for PanelChrome rendering a hover header item into the slot provided by the popover. */
function HoverHeaderItem({ isEmpty = false }: { isEmpty?: boolean }) {
  const headerControls = useContext(PanelChromeHeaderControlsContext);
  // An empty wrapper stands in for header items that render nothing, like panel links on a panel without links.
  const item = isEmpty ? <div /> : <span>Panel links</span>;
  return headerControls?.hoverSlot ? createPortal(item, headerControls.hoverSlot) : null;
}

/** Stands in for PanelChrome rendering the drag handle into its own slot. */
function DragHandleItem() {
  const headerControls = useContext(PanelChromeHeaderControlsContext);
  return headerControls?.dragHandleSlot
    ? createPortal(
        <button aria-label="Drag handle">
          <svg />
        </button>,
        headerControls.dragHandleSlot
      )
    : null;
}

/** Stands in for a hover header item with its own portalled menu, like the panel links dropdown. */
function HoverHeaderLinksMenu({ onLinkClick }: { onLinkClick: () => void }) {
  const headerControls = useContext(PanelChromeHeaderControlsContext);
  const onMenuOpenChange = usePanelActionsOverlayOpenChange();

  if (!headerControls?.hoverSlot) {
    return null;
  }

  return createPortal(
    <Dropdown
      overlay={
        <Menu>
          <Menu.Item label="Runbook" onClick={onLinkClick} />
        </Menu>
      }
      onVisibleChange={onMenuOpenChange}
    >
      <IconButton name="external-link-alt" aria-label="Open panel links" />
    </Dropdown>,
    headerControls.hoverSlot
  );
}

function renderWrapper(
  panel: VizPanel,
  {
    isEditing = false,
    onLinkClick,
    hasEmptyHeaderItem = false,
    hasDragHandle = false,
    selected = [],
  }: {
    isEditing?: boolean;
    onLinkClick?: () => void;
    hasEmptyHeaderItem?: boolean;
    hasDragHandle?: boolean;
    selected?: Array<{ id: string }>;
  } = {}
) {
  return render(
    <ElementSelectionContext.Provider value={{ enabled: isEditing, selected, onSelect: jest.fn(), onClear: jest.fn() }}>
      <PanelActionsWrapper panel={panel}>
        <div data-testid="reference-child">
          panel
          {onLinkClick ? (
            <HoverHeaderLinksMenu onLinkClick={onLinkClick} />
          ) : (
            <HoverHeaderItem isEmpty={hasEmptyHeaderItem} />
          )}
          {hasDragHandle && <DragHandleItem />}
        </div>
      </PanelActionsWrapper>
    </ElementSelectionContext.Provider>
  );
}

const getToolbar = () => screen.getByRole('toolbar', { name: 'Panel actions' });
/** Toolbar buttons in order, with each separator shown as '|'. */
const getToolbarLayout = () =>
  Array.from(getToolbar().querySelectorAll('button, a, [role="separator"]')).map((element) =>
    element.getAttribute('role') === 'separator' ? '|' : element.getAttribute('aria-label')
  );

describe('<PanelActionsWrapper />', () => {
  afterEach(async () => {
    jest.clearAllMocks();
    jest.restoreAllMocks();
    await act(async () => {
      setTestFlags({});
    });
  });

  describe('when grafana.panelActionsPopover is off', () => {
    test('in edit mode, the panel edit actions are shown instead of the panel actions popover', async () => {
      await setPanelActionsPopoverFlag(false);
      const panel = createPanel();
      createDashboard(panel, { isEditing: true });

      renderWrapper(panel, { isEditing: true });
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(screen.getByRole('button', { name: 'Edit visualization' })).toBeInTheDocument();
      expect(screen.queryByRole('toolbar', { name: 'Panel actions' })).not.toBeInTheDocument();
    });
  });

  describe('when grafana.panelActionsPopover is on', () => {
    test('in view mode, Edit, Explore, Expand and More actions are shown, with Edit and Explore grouped', async () => {
      const panel = createPanel();
      createDashboard(panel);

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(await within(getToolbar()).findByRole('link', { name: 'Explore (p x)' })).toBeInTheDocument();
      expect(getToolbarLayout()).toEqual([
        'Edit visualization (e)',
        'Explore (p x)',
        '|',
        'Expand (v)',
        'More actions',
      ]);
    });

    test('in view mode on a small screen, Edit is not shown, like in the panel menu', async () => {
      setMobileViewport();
      const panel = createPanel();
      createDashboard(panel);

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(await within(getToolbar()).findByRole('link', { name: 'Explore (p x)' })).toBeInTheDocument();
      expect(getToolbarLayout()).toEqual(['Explore (p x)', '|', 'Expand (v)', 'More actions']);
    });

    test('in edit mode, Edit, Settings, Duplicate, Remove, Expand and More actions are shown in groups', async () => {
      const panel = createPanel();
      createDashboard(panel, { isEditing: true });

      renderWrapper(panel, { isEditing: true });
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(getToolbarLayout()).toEqual([
        'Edit visualization (e)',
        'Panel settings',
        '|',
        'Duplicate',
        'Remove (p r)',
        '|',
        'Expand (v)',
        'More actions',
      ]);
    });

    test('in view mode, without Edit or Explore, only Expand and More actions are shown, without separators', async () => {
      jest.mocked(tryGetExploreUrlForPanel).mockResolvedValueOnce(undefined);
      const panel = createPanel();
      createDashboard(panel, { editable: false });

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(getToolbarLayout()).toEqual(['Expand (v)', 'More actions']);
    });

    test('when the dashboard cannot be edited, Edit is not shown', async () => {
      const panel = createPanel();
      createDashboard(panel, { editable: false });

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(within(getToolbar()).queryByRole('button', { name: 'Edit visualization (e)' })).not.toBeInTheDocument();
    });

    test('in composer mode, Edit is not shown, like in the panel menu', async () => {
      const panel = createPanel();
      createDashboard(panel, { mode: 'composer', isEditing: true });

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(within(getToolbar()).queryByRole('button', { name: 'Edit visualization (e)' })).not.toBeInTheDocument();
    });

    test('in composer mode over Editing, Duplicate and Remove are shown next to Explore', async () => {
      const panel = createPanel();
      const dashboard = createDashboard(panel, { mode: 'composer', isEditing: true, composerEditing: true });
      jest.spyOn(dashboard, 'getComposerSession').mockReturnValue(composerSession({ assistantWorking: false }));

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(await within(getToolbar()).findByRole('link', { name: 'Explore (p x)' })).toBeInTheDocument();
      expect(getToolbarLayout()).toEqual([
        'Explore (p x)',
        '|',
        'Duplicate',
        'Remove (p r)',
        '|',
        'Expand (v)',
        'More actions',
      ]);
    });

    test.each([
      { when: 'over Viewing', composerEditing: false, assistantWorking: false },
      { when: 'over Editing during an Assistant turn', composerEditing: true, assistantWorking: true },
    ])('in composer mode $when, Duplicate and Remove are not shown', async ({ composerEditing, assistantWorking }) => {
      const panel = createPanel();
      const dashboard = createDashboard(panel, { mode: 'composer', isEditing: true, composerEditing });
      jest.spyOn(dashboard, 'getComposerSession').mockReturnValue(composerSession({ assistantWorking }));

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(await within(getToolbar()).findByRole('link', { name: 'Explore (p x)' })).toBeInTheDocument();
      expect(getToolbarLayout()).toEqual(['Explore (p x)', '|', 'Expand (v)', 'More actions']);
    });

    function createRepeatedPanel({ isEditing }: { isEditing: boolean }) {
      const sourcePanel = createPanel({ key: 'panel-1' });
      const clonedPanel = createPanel({ key: getCloneKey('panel-1', 1), repeatSourceKey: 'panel-1' });
      new DashboardScene({
        editable: true,
        isEditing,
        meta: { canEdit: true, canSave: true },
        body: DefaultGridLayoutManager.fromGridItems([
          new DashboardGridItem({ body: sourcePanel, repeatedPanels: [clonedPanel] }),
        ]),
      });
      return clonedPanel;
    }

    test('in view mode, repeated panels show Edit disabled with the reason', async () => {
      renderWrapper(createRepeatedPanel({ isEditing: false }));
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(getToolbarLayout()).toEqual([
        "Repeated panels can't be edited individually",
        'Explore (p x)',
        '|',
        'Expand (v)',
        'More actions',
      ]);
      expect(
        within(getToolbar()).getByRole('button', { name: "Repeated panels can't be edited individually" })
      ).toBeDisabled();
    });

    test('in edit mode, repeated panels show Edit, Duplicate and Remove disabled with the reason', async () => {
      renderWrapper(createRepeatedPanel({ isEditing: true }), { isEditing: true });
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(getToolbarLayout()).toEqual([
        "Repeated panels can't be edited individually",
        'Panel settings',
        '|',
        "Repeated panels can't be duplicated individually",
        "Repeated panels can't be removed individually",
        '|',
        'Expand (v)',
        'More actions',
      ]);
      const toolbar = within(getToolbar());
      expect(toolbar.getByRole('button', { name: "Repeated panels can't be edited individually" })).toBeDisabled();
      expect(toolbar.getByRole('button', { name: "Repeated panels can't be duplicated individually" })).toBeDisabled();
      expect(toolbar.getByRole('button', { name: "Repeated panels can't be removed individually" })).toBeDisabled();
    });

    test('clicking Expand views the panel and reports the click', async () => {
      const panel = createPanel();
      createDashboard(panel);
      jest.spyOn(DashboardInteractions, 'panelActionClicked').mockImplementation();
      const user = userEvent.setup();

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'Expand (v)' }));

      expect(mockLocationServicePartial).toHaveBeenCalledWith({ viewPanel: panel.getPathId(), editPanel: undefined });
      expect(DashboardInteractions.panelActionClicked).toHaveBeenCalledWith(
        'view',
        1,
        'actions_popover',
        'timeseries',
        'view'
      );
    });

    test('when the panel is expanded, Restore size returns to the dashboard', async () => {
      const panel = createPanel();
      createDashboard(panel, { viewPanel: 'panel-1' });
      jest.spyOn(DashboardInteractions, 'panelActionClicked').mockImplementation();
      const user = userEvent.setup();

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'Restore size (v)' }));

      expect(mockLocationServicePartial).toHaveBeenCalledWith({ viewPanel: undefined });
      expect(DashboardInteractions.panelActionClicked).toHaveBeenCalledWith(
        'restore',
        1,
        'actions_popover',
        'timeseries',
        'view'
      );
    });

    test('clicking Edit opens the panel editor and reports the panel type', async () => {
      const panel = createPanel();
      createDashboard(panel);
      jest.spyOn(DashboardInteractions, 'panelActionClicked').mockImplementation();
      const user = userEvent.setup();

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'Edit visualization (e)' }));

      expect(mockLocationServicePartial).toHaveBeenCalledWith({ editPanel: 1, viewPanel: undefined });
      expect(DashboardInteractions.panelActionClicked).toHaveBeenCalledWith(
        'edit',
        1,
        'actions_popover',
        'timeseries',
        'view'
      );
    });

    test('Explore links to the panel queries in Explore, and clicking it is reported', async () => {
      const panel = createPanel();
      createDashboard(panel);
      const user = userEvent.setup();
      jest.spyOn(DashboardInteractions, 'panelActionClicked').mockImplementation();
      // jsdom can't navigate, so stand in for Grafana's app-wide link handling.
      const preventNavigation = (event: Event) => event.preventDefault();
      document.addEventListener('click', preventNavigation);

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));
      const link = await within(getToolbar()).findByRole('link', { name: 'Explore (p x)' });
      expect(link).toHaveAttribute('href', '/explore?left=panel-1');

      await user.click(link);
      document.removeEventListener('click', preventNavigation);

      expect(DashboardInteractions.panelActionClicked).toHaveBeenCalledWith(
        'explore',
        1,
        'actions_popover',
        'timeseries',
        'view'
      );
    });

    test('when explicit sidebar opening is enabled, clicking Settings opens the panel settings', async () => {
      const panel = createPanel();
      const dashboard = createDashboard(panel, { isEditing: true });
      const user = userEvent.setup();

      renderWrapper(panel, { isEditing: true });
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'Panel settings' }));

      expect(dashboard.state.sidebar.getSelectedObject()).toBe(panel);
      expect(dashboard.state.sidebar.state.openPane?.getId()).toBe('element');
    });

    test('when explicit sidebar opening is enabled, Settings in a repeated row opens the source panel settings', async () => {
      const { dashboard, panel } = buildDashboardWithRepeatedRow();
      const user = userEvent.setup();

      renderWrapper(panel, { isEditing: true });
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'Panel settings' }));

      expect(dashboard.state.sidebar.getSelectedObject()?.state.key).toBe('panel-1');
      expect(dashboard.state.sidebar.state.openPane?.getId()).toBe('element');
    });

    test('clicking Duplicate duplicates the panel via the dashboard', async () => {
      const panel = createPanel();
      const dashboard = createDashboard(panel, { isEditing: true });
      const duplicatePanel = jest.spyOn(dashboard, 'duplicatePanel').mockImplementation();
      const user = userEvent.setup();

      renderWrapper(panel, { isEditing: true });
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'Duplicate' }));

      expect(duplicatePanel).toHaveBeenCalledWith(panel);
    });

    test('reports Duplicate and a confirmed Remove with the edit mode, and the removal as the sidebar reports one', async () => {
      const panel = createPanel();
      const dashboard = createDashboard(panel, { isEditing: true });
      jest.spyOn(dashboard, 'duplicatePanel').mockImplementation();
      jest.spyOn(dashboard, 'removePanel').mockImplementation();
      const panelActionClicked = jest.spyOn(DashboardInteractions, 'panelActionClicked').mockImplementation();
      const trackDelete = jest.spyOn(DashboardInteractions, 'trackDeleteDashboardElement').mockImplementation();
      const user = userEvent.setup();

      renderWrapper(panel, { isEditing: true });
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'Duplicate' }));
      await user.click(within(getToolbar()).getByRole('button', { name: 'Remove (p r)' }));
      expect(trackDelete).not.toHaveBeenCalled();
      const [event] = mockPublishAppEvent.mock.calls[0];
      act(() => event.payload.onConfirm());

      expect(panelActionClicked.mock.calls).toEqual([
        ['duplicate', 1, 'actions_popover', 'timeseries', 'edit'],
        ['delete', 1, 'actions_popover', 'timeseries', 'edit'],
      ]);
      expect(trackDelete).toHaveBeenCalledWith('panel', 'actions_popover');
    });

    test('clicking Edit while viewing switches to edit mode, crediting the popover, and reports the view mode it was clicked in', async () => {
      await act(async () => {
        setTestFlags({
          [FlagKeys.GrafanaDashboardPreviewMode]: true,
          dashboardNewLayouts: true,
        });
      });
      const panel = createPanel();
      const dashboard = createDashboard(panel);
      const setDashboardMode = jest.spyOn(dashboard, 'setDashboardMode');
      jest.spyOn(DashboardInteractions, 'panelActionClicked').mockImplementation();
      const user = userEvent.setup();

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'Edit visualization (e)' }));

      expect(setDashboardMode).toHaveBeenCalledWith('edit', 'panel_actions_popover');
      expect(getDashboardMode(dashboard.state)).toBe('edit');
      expect(DashboardInteractions.panelActionClicked).toHaveBeenCalledWith(
        'edit',
        1,
        'actions_popover',
        'timeseries',
        'view'
      );
    });

    test('confirming Remove of an expanded panel removes it and returns to the dashboard', async () => {
      const panel = createPanel();
      const dashboard = createDashboard(panel, { isEditing: true, viewPanel: 'panel-1' });
      const removePanel = jest.spyOn(dashboard, 'removePanel').mockImplementation();
      const user = userEvent.setup();

      renderWrapper(panel, { isEditing: true });
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'Remove (p r)' }));

      expect(removePanel).not.toHaveBeenCalled();
      const [event] = mockPublishAppEvent.mock.calls[0];
      expect(event).toBeInstanceOf(ShowConfirmModalEvent);
      expect(event.payload.title).toBe('Remove panel');

      act(() => event.payload.onConfirm());

      expect(removePanel).toHaveBeenCalledWith(panel);
      expect(mockLocationServicePartial).toHaveBeenCalledWith({ viewPanel: undefined });
    });

    test('More actions opens the panel menu and keeps the popover open while it shows', async () => {
      const panel = createPanel();
      createDashboard(panel);
      const user = userEvent.setup();

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));
      const moreActions = within(getToolbar()).getByTestId(selectors.components.Panels.Panel.menu('Test panel'));
      await user.click(moreActions);

      expect(await screen.findByRole('menuitem', { name: 'Inspect' })).toBeInTheDocument();

      await user.unhover(screen.getByTestId('reference-child'));
      await user.hover(screen.getByRole('menuitem', { name: 'Inspect' }));

      // The open menu hides everything else from assistive technology, including the popover.
      expect(screen.getByRole('toolbar', { name: 'Panel actions', hidden: true })).toBeInTheDocument();
    });

    test('a menu opened from a hover header item keeps the popover open until its item is clicked', async () => {
      const panel = createPanel({ title: '', hoverHeader: true });
      createDashboard(panel);
      const onLinkClick = jest.fn();
      const user = userEvent.setup();

      renderWrapper(panel, { onLinkClick });
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'Open panel links' }));
      await user.unhover(screen.getByTestId('reference-child'));
      await user.click(await screen.findByRole('menuitem', { name: 'Runbook' }));

      expect(onLinkClick).toHaveBeenCalledTimes(1);
    });

    test('a menu opened from a hover header item can be used with the keyboard', async () => {
      const panel = createPanel({ title: '', hoverHeader: true });
      createDashboard(panel);
      const onLinkClick = jest.fn();
      const user = userEvent.setup();

      renderWrapper(panel, { onLinkClick });
      await hoverAndRest(screen.getByTestId('reference-child'));
      within(getToolbar()).getByRole('button', { name: 'Open panel links' }).focus();
      await user.keyboard('{Enter}');
      await screen.findByRole('menuitem', { name: 'Runbook' });
      await user.keyboard('{ArrowDown}{Enter}');

      expect(onLinkClick).toHaveBeenCalledTimes(1);
    });

    test('Group by opened from the menu shows the panel keys and keeps the popover open', async () => {
      jest
        .spyOn(AdHocFiltersVariable.prototype, '_getGroupByKeys')
        .mockResolvedValue([{ label: 'host', value: 'host' }]);
      const headerActions = new VizPanelHeaderActions({ isGroupByActionSupported: true });
      const panel = createPanel({
        headerActions,
        menu: new VizPanelMenu({ items: [{ text: 'Group by…', onClick: () => headerActions.openGroupByPicker() }] }),
      });
      createDashboard(panel, {
        $variables: new SceneVariableSet({
          variables: [new AdHocFiltersVariable({ name: 'filters', enableGroupBy: true, filters: [] })],
        }),
      });
      const user = userEvent.setup();

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'More actions' }));
      // Clicking the item closes the menu and opens the picker in the same event.
      await user.click(await screen.findByRole('menuitem', { name: 'Group by…' }));

      expect(await screen.findByRole('checkbox', { name: 'host' })).toBeInTheDocument();
      expect(screen.getByRole('toolbar', { name: 'Panel actions', hidden: true })).toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: 'Cancel' }));

      expect(headerActions.state.isGroupByPickerOpen).toBe(false);
    });

    test('Escape in the Group by picker closes only the picker and returns focus to More actions', async () => {
      jest
        .spyOn(AdHocFiltersVariable.prototype, '_getGroupByKeys')
        .mockResolvedValue([{ label: 'host', value: 'host' }]);
      const headerActions = new VizPanelHeaderActions({ isGroupByActionSupported: true });
      const panel = createPanel({
        headerActions,
        menu: new VizPanelMenu({ items: [{ text: 'Group by…', onClick: () => headerActions.openGroupByPicker() }] }),
      });
      createDashboard(panel, {
        $variables: new SceneVariableSet({
          variables: [new AdHocFiltersVariable({ name: 'filters', enableGroupBy: true, filters: [] })],
        }),
      });
      const user = userEvent.setup();

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'More actions' }));
      await user.click(await screen.findByRole('menuitem', { name: 'Group by…' }));
      act(() => screen.getByRole('checkbox', { name: 'host' }).focus());
      await user.keyboard('{Escape}');

      expect(headerActions.state.isGroupByPickerOpen).toBe(false);
      expect(screen.queryByRole('checkbox', { name: 'host' })).not.toBeInTheDocument();
      expect(within(getToolbar()).getByRole('button', { name: 'More actions' })).toHaveFocus();
    });

    test('for a panel with a hover header, its header items are rendered first in the popover', async () => {
      const panel = createPanel({ title: '', hoverHeader: true });
      createDashboard(panel);

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));

      const toolbar = getToolbar();
      expect(within(toolbar).getByText('Panel links')).toBeInTheDocument();
      expect(toolbar.firstElementChild).toContainElement(within(toolbar).getByText('Panel links'));
    });

    test('for a panel with a hover header, a separator sits between its header items and the panel actions', async () => {
      const panel = createPanel({ title: '', hoverHeader: true });
      createDashboard(panel);

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(getToolbarLayout().slice(0, 2)).toEqual(['|', 'Edit visualization (e)']);
    });

    test('for a panel with a hover header whose items render nothing, no separator comes before the panel actions', async () => {
      const panel = createPanel({ title: '', hoverHeader: true });
      createDashboard(panel);

      renderWrapper(panel, { hasEmptyHeaderItem: true });
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(getToolbarLayout()[0]).toBe('Edit visualization (e)');
    });

    test('for a panel with a hover header, its drag handle sits right before Expand, after the separator', async () => {
      const panel = createPanel({ title: '', hoverHeader: true });
      createDashboard(panel, { isEditing: true });

      renderWrapper(panel, { isEditing: true, hasDragHandle: true });
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(getToolbarLayout().slice(-4)).toEqual(['|', 'Drag handle', 'Expand (v)', 'More actions']);
    });

    test('in edit mode, when the panel is one of several selected panels, the actions for the selection are shown', async () => {
      const panel = createPanel();
      const otherPanel = createPanel({ key: 'panel-2', title: 'Other panel' });
      new DashboardScene({
        editable: true,
        meta: { canEdit: true, canSave: true },
        isEditing: true,
        body: DefaultGridLayoutManager.fromVizPanels([panel, otherPanel]),
      });

      renderWrapper(panel, { isEditing: true, selected: [{ id: 'panel-1' }, { id: 'panel-2' }] });
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(within(getToolbar()).getByText('2 panels selected')).toBeInTheDocument();
      expect(getToolbarLayout()).toEqual(['Group into row', 'Group into tab', 'Delete']);
    });

    test('in edit mode, deleting several selected panels reports each removal from the popover, with the edit mode', async () => {
      const panel = createPanel();
      const otherPanel = createPanel({ key: 'panel-2', title: 'Other panel' });
      new DashboardScene({
        editable: true,
        meta: { canEdit: true, canSave: true },
        isEditing: true,
        body: DefaultGridLayoutManager.fromVizPanels([panel, otherPanel]),
      });
      const panelActionClicked = jest.spyOn(DashboardInteractions, 'panelActionClicked').mockImplementation();
      const user = userEvent.setup();

      renderWrapper(panel, { isEditing: true, selected: [{ id: 'panel-1' }, { id: 'panel-2' }] });
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'Delete' }));
      const [event] = mockPublishAppEvent.mock.calls[0];
      act(() => event.payload.onConfirm());

      expect(panelActionClicked.mock.calls).toEqual([
        ['delete', 1, 'actions_popover', 'timeseries', 'edit'],
        ['delete', 2, 'actions_popover', 'timeseries', 'edit'],
      ]);
    });

    test('reports the dashboard mode, such as Composer, with each click', async () => {
      const panel = createPanel();
      createDashboard(panel, { mode: 'composer', isEditing: true });
      const panelActionClicked = jest.spyOn(DashboardInteractions, 'panelActionClicked').mockImplementation();
      const user = userEvent.setup();

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));
      await user.click(within(getToolbar()).getByRole('button', { name: 'Expand (v)' }));

      expect(panelActionClicked).toHaveBeenCalledWith('view', 1, 'actions_popover', 'timeseries', 'composer');
    });

    describe('in a Composer session', () => {
      /**
       * The panel's actions on a dashboard in Composer with the Pointer tool on, so no pick is pending. The session
       * stands in for what they read of it: whether its overlay holds the dashboard body.
       */
      function setupComposer() {
        const panel = createPanel();
        const dashboard = createDashboard(panel, { mode: 'composer', isEditing: true });
        const listeners = new Set<() => void>();
        let overlayState: Pick<ComposerOverlayState, 'picking' | 'paused' | 'capturing'> = {
          picking: false,
          paused: false,
          capturing: false,
        };
        const session = {
          subscribe: (listener: () => void) => {
            listeners.add(listener);
            return () => listeners.delete(listener);
          },
          getOverlayState: () => overlayState,
        };
        jest.spyOn(dashboard, 'getComposerSession').mockReturnValue(session as unknown as ComposerSession);
        renderWrapper(panel);
        /** Changes the overlay state, as a pick starting or ending, a turn or a capture do. */
        const setOverlayState = (update: Partial<typeof overlayState>) =>
          act(() => {
            overlayState = { ...overlayState, ...update };
            listeners.forEach((listener) => listener());
          });
        return { setOverlayState };
      }

      // Also finds the toolbar while a menu it opened hides it from assistive technology.
      const queryToolbar = () => screen.queryByRole('toolbar', { name: 'Panel actions', hidden: true });

      test('with the Pointer tool, the panel actions show and work', async () => {
        setupComposer();
        const user = userEvent.setup();

        await hoverAndRest(screen.getByTestId('reference-child'));
        await user.click(within(getToolbar()).getByRole('button', { name: 'Expand (v)' }));

        expect(mockLocationServicePartial).toHaveBeenCalledWith(expect.objectContaining({ viewPanel: 'panel-1' }));
      });

      test.each([
        ['a pick is pending, as with any tool but Pointer', { picking: true }],
        ['a turn pauses the session', { paused: true }],
        ['a capture renders', { capturing: true }],
      ])('while %s, hovering a panel shows no panel actions', async (_, update) => {
        const { setOverlayState } = setupComposer();
        setOverlayState(update);

        await hoverAndRest(screen.getByTestId('reference-child'));

        expect(queryToolbar()).not.toBeInTheDocument();
      });

      test('a pick that starts closes the panel actions and the menu they opened, which show again on the next hover once it ends', async () => {
        const { setOverlayState } = setupComposer();
        const user = userEvent.setup();
        await hoverAndRest(screen.getByTestId('reference-child'));
        await user.click(within(getToolbar()).getByTestId(selectors.components.Panels.Panel.menu('Test panel')));
        expect(await screen.findByRole('menuitem', { name: 'Inspect' })).toBeInTheDocument();

        setOverlayState({ picking: true });

        expect(screen.queryByRole('menuitem', { name: 'Inspect' })).not.toBeInTheDocument();
        expect(queryToolbar()).not.toBeInTheDocument();

        setOverlayState({ picking: false });

        expect(queryToolbar()).not.toBeInTheDocument();
        await user.unhover(screen.getByTestId('reference-child'));
        await hoverAndRest(screen.getByTestId('reference-child'));
        expect(getToolbar()).toBeInTheDocument();
      });
    });

    test('in edit mode, when an untitled panel without a drag handle is one of several selected panels, no separator trails the actions', async () => {
      const panel = createPanel({ title: '', hoverHeader: true });
      const otherPanel = createPanel({ key: 'panel-2', title: 'Other panel' });
      new DashboardScene({
        editable: true,
        meta: { canEdit: true, canSave: true },
        isEditing: true,
        body: DefaultGridLayoutManager.fromVizPanels([panel, otherPanel]),
      });

      renderWrapper(panel, { isEditing: true, selected: [{ id: 'panel-1' }, { id: 'panel-2' }] });
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(getToolbarLayout()).toEqual(['|', 'Group into row', 'Group into tab', 'Delete']);
    });

    test('in edit mode, when an untitled panel is one of several selected panels, its header items and drag handle stay', async () => {
      const panel = createPanel({ title: '', hoverHeader: true });
      const otherPanel = createPanel({ key: 'panel-2', title: 'Other panel' });
      new DashboardScene({
        editable: true,
        meta: { canEdit: true, canSave: true },
        isEditing: true,
        body: DefaultGridLayoutManager.fromVizPanels([panel, otherPanel]),
      });

      renderWrapper(panel, { isEditing: true, hasDragHandle: true, selected: [{ id: 'panel-1' }, { id: 'panel-2' }] });
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(within(getToolbar()).getByText('Panel links')).toBeInTheDocument();
      expect(getToolbarLayout()).toEqual(['|', 'Group into row', 'Group into tab', 'Delete', '|', 'Drag handle']);
    });

    test('in edit mode, when only this panel is selected, the single panel actions are shown', async () => {
      const panel = createPanel();
      createDashboard(panel, { isEditing: true });

      renderWrapper(panel, { isEditing: true, selected: [{ id: 'panel-1' }] });
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(within(getToolbar()).getByRole('button', { name: 'Duplicate' })).toBeInTheDocument();
      expect(within(getToolbar()).queryByRole('button', { name: 'Group into row' })).not.toBeInTheDocument();
    });

    test('for a panel without a menu, e.g. on a public dashboard, no popover is shown', async () => {
      const panel = createPanel({ menu: undefined });
      createDashboard(panel);

      renderWrapper(panel);
      await hoverAndRest(screen.getByTestId('reference-child'));

      expect(screen.queryByRole('toolbar', { name: 'Panel actions' })).not.toBeInTheDocument();
    });

    describe('with quick edits', () => {
      // Lets a test make the plugin stop offering the Legend quick edit, as a plugin can as the panel changes.
      let offersLegend = true;
      let presets: PanelPluginVisualizationSuggestion[] = [];
      const withQuickEdits = getPanelPlugin({ id: 'with-quick-edits' })
        .setPanelOptions((builder) =>
          builder
            .addBooleanSwitch({
              path: 'legend.showLegend',
              name: 'Visibility',
              category: ['Legend'],
              defaultValue: true,
            })
            .addSelect({
              path: 'legend.placement',
              name: 'Placement',
              category: ['Legend'],
              settings: { isClearable: true, options: [{ label: 'Right', value: 'right' }] },
            })
            .addCustomEditor({
              id: 'reset-placement',
              path: 'legend',
              name: 'Reset',
              category: ['Legend'],
              editor: ({ onChange }) => (
                <button onClick={() => onChange({ placement: undefined })}>Reset placement</button>
              ),
            })
        )
        .useFieldConfig()
        .setPresetsSupplier(() => presets)
        .setQuickEdits(() => [
          ...(offersLegend
            ? [
                {
                  id: 'legend',
                  title: 'Legend',
                  icon: 'list-ul' as const,
                  optionIds: ['legend.showLegend', 'legend.placement', 'reset-placement'],
                  summary: ({ options }: { options: { legend: { showLegend: boolean } } }) => ({
                    text: options.legend.showLegend ? 'Shown' : 'Hidden',
                  }),
                },
              ]
            : []),
          presetsQuickEdit(),
          thresholdsQuickEdit(),
          rangeQuickEdit(),
        ]);
      let deactivate: (() => void) | undefined;

      beforeAll(() => {
        setPluginImportUtils({
          importPanelPlugin: async () => withQuickEdits,
          getPanelPluginFromCache: (id) => (id === withQuickEdits.meta.id ? withQuickEdits : undefined),
        });
      });

      beforeEach(async () => {
        // The active dashboard applies the edits, and its keyboard shortcuts unsubscribe from app events on deactivate.
        jest.mocked(appEvents.subscribe).mockReturnValue(new Subscription());
        await act(async () => {
          setTestFlags({ [FlagKeys.GrafanaPanelQuickEdits]: true });
        });
      });

      afterEach(() => {
        // Deactivating ends a plan preview, and the popover is still rendered.
        act(() => {
          deactivate?.();
          playlistSrv.setState({ isPlaying: false });
        });
        deactivate = undefined;
        offersLegend = true;
        presets = [];
      });

      async function renderWithQuickEdits({
        isEditing,
        initialPreset,
        ...state
      }: { isEditing: boolean; initialPreset?: PanelPluginVisualizationSuggestion } & Partial<
        ConstructorParameters<typeof DashboardScene>[0]
      >) {
        const panel = createPanel({
          pluginId: 'with-quick-edits',
          options: { legend: { showLegend: true }, ...initialPreset?.options },
          ...(initialPreset?.fieldConfig && { fieldConfig: cloneDeep(initialPreset.fieldConfig) }),
          // Presets are only offered for a panel with data.
          $data: new SceneDataNode({
            data: {
              state: LoadingState.Done,
              series: [toDataFrame({ fields: [{ name: 'value', values: [1, 2] }] })],
              timeRange: getDefaultTimeRange(),
            },
          }),
        });
        const dashboard = createDashboard(panel, { isEditing, ...state });
        dashboard.setInitialSaveModel(transformSceneToSaveModel(dashboard));
        deactivate = activateFullSceneTree(dashboard);
        renderWrapper(panel, { isEditing });
        await hoverAndRest(screen.getByTestId('reference-child'));
        return { dashboard, panel, user: userEvent.setup() };
      }

      test('in edit mode, Quick edits leads the panel actions', async () => {
        await renderWithQuickEdits({ isEditing: true });

        expect(getToolbarLayout().slice(0, 3)).toEqual(['Quick edits', 'Edit visualization (e)', 'Panel settings']);
      });

      test('in view mode, Quick edits leads the panel actions, before Edit', async () => {
        await renderWithQuickEdits({ isEditing: false });

        expect(getToolbarLayout().slice(0, 2)).toEqual(['Quick edits', 'Edit visualization (e)']);
      });

      test('in view mode, editor loading waits until Quick edits opens', async () => {
        jest.mocked(areOptionEditorsPreloaded).mockReturnValueOnce(false);
        const { user } = await renderWithQuickEdits({ isEditing: false });
        const bolt = within(getToolbar()).getByRole('button', { name: 'Quick edits' });
        expect(preloadOptionEditors).not.toHaveBeenCalled();

        await user.click(bolt);
        expect(preloadOptionEditors).toHaveBeenCalledTimes(1);
        await user.click(within(getToolbar()).getByRole('button', { name: 'Legend: Shown' }));
        const card = await screen.findByRole('dialog', { name: 'Legend' });
        expect(within(card).getByRole('switch', { name: 'Visibility' })).toBeChecked();
      });

      test("in view mode, Quick edits is not shown on a dashboard that can't be edited", async () => {
        await renderWithQuickEdits({ isEditing: false, editable: false });

        expect(within(getToolbar()).getByRole('button', { name: 'Expand (v)' })).toBeInTheDocument();
        expect(within(getToolbar()).queryByRole('button', { name: 'Quick edits' })).not.toBeInTheDocument();
      });

      test('in view mode on a small screen, Quick edits is not shown, like Edit', async () => {
        await act(async () => {
          setTestFlags({
            [FlagKeys.GrafanaPanelActionsPopover]: true,
            [FlagKeys.GrafanaPanelQuickEdits]: true,
          });
        });
        setMobileViewport();
        await renderWithQuickEdits({ isEditing: false });

        expect(within(getToolbar()).getByRole('button', { name: 'Expand (v)' })).toBeInTheDocument();
        expect(within(getToolbar()).queryByRole('button', { name: 'Quick edits' })).not.toBeInTheDocument();
      });

      test.each([
        { name: 'without dashboard modes', modes: false },
        { name: 'with dashboard modes', modes: true },
      ])(
        'in view mode $name, a quick edit switches the dashboard to edit mode and changes the panel as an undoable edit',
        async ({ modes }) => {
          await act(async () => {
            setTestFlags({
              [FlagKeys.GrafanaPanelActionsPopover]: true,
              [FlagKeys.GrafanaPanelQuickEdits]: true,
              dashboardNewLayouts: true,
              [FlagKeys.GrafanaDashboardPreviewMode]: modes,
            });
          });
          const { dashboard, panel, user } = await renderWithQuickEdits({
            isEditing: false,
            ...(modes ? { mode: 'view' as const } : {}),
          });

          await user.click(within(getToolbar()).getByRole('button', { name: 'Quick edits' }));
          await user.click(within(getToolbar()).getByRole('button', { name: 'Legend: Shown' }));
          await user.click(
            within(screen.getByRole('dialog', { name: 'Legend' })).getByRole('switch', { name: 'Visibility' })
          );

          expect(panel.state.options).toEqual({ legend: { showLegend: false } });
          expect(dashboard.state).toMatchObject({ isEditing: true, ...(modes ? { mode: 'edit' } : {}) });
          expect(dashboard.state.sidebar.state.undoStack.map(({ description }) => description)).toEqual([
            'Legend: Visibility',
          ]);
          await waitFor(() => expect(dashboard.state.isDirty).toBe(true));
        }
      );

      test("in view mode, Quick edits is not shown while a playlist plays, like the toolbar's Edit", async () => {
        playlistSrv.setState({ isPlaying: true });
        await renderWithQuickEdits({ isEditing: false });

        expect(within(getToolbar()).getByRole('button', { name: 'Expand (v)' })).toBeInTheDocument();
        expect(within(getToolbar()).queryByRole('button', { name: 'Quick edits' })).not.toBeInTheDocument();
      });

      test.each([
        { mode: 'view', isEditing: false },
        { mode: 'edit', isEditing: true },
      ])('hides Quick edits throughout planning in $mode mode', async ({ isEditing }) => {
        const { dashboard } = await renderWithQuickEdits({ isEditing });
        expect(within(getToolbar()).getByRole('button', { name: 'Quick edits' })).toBeInTheDocument();

        await act(async () => {
          dashboard.setState({
            planning: {
              phase: 'preview',
              planId: 'plan-1',
              planTitle: 'Plan',
              onBuild: jest.fn(),
              onDismiss: jest.fn(),
            },
          });
        });

        expect(within(getToolbar()).queryByRole('button', { name: 'Quick edits' })).not.toBeInTheDocument();

        act(() => dashboard.setState({ planning: { phase: 'building', planId: 'plan-1', planTitle: 'Plan' } }));
        expect(within(getToolbar()).getByRole('button', { name: 'Expand (v)' })).toBeInTheDocument();
        expect(within(getToolbar()).queryByRole('button', { name: 'Quick edits' })).not.toBeInTheDocument();

        act(() => dashboard.setState({ planning: undefined }));
        expect(within(getToolbar()).getByRole('button', { name: 'Quick edits' })).toBeInTheDocument();
      });

      test('in view mode, a field config quick edit switches the dashboard to edit mode as an undoable edit', async () => {
        const { dashboard, panel, user } = await renderWithQuickEdits({ isEditing: false });

        await user.click(within(getToolbar()).getByRole('button', { name: 'Quick edits' }));
        await user.click(within(getToolbar()).getByRole('button', { name: 'Min / Max: Auto' }));
        const card = screen.getByRole('dialog', { name: 'Min / Max' });
        await user.type(within(card).getByRole('spinbutton', { name: /^Min/ }), '10');
        await user.tab();

        expect(panel.state.fieldConfig.defaults.min).toBe(10);
        expect(dashboard.state.isEditing).toBe(true);
        expect(dashboard.state.sidebar.state.undoStack.map(({ description }) => description)).toEqual([
          'Standard options: Min',
        ]);
      });

      test.each([
        { mode: 'view', isEditing: false },
        { mode: 'edit', isEditing: true },
      ])('kiosk mode hides Quick edits but keeps other panel actions in $mode mode', async ({ isEditing }) => {
        const grafanaContext = getGrafanaContextMock();
        const panel = createPanel({ pluginId: 'with-quick-edits' });
        deactivate = activateFullSceneTree(createDashboard(panel, { isEditing }));
        render(
          <PanelActionsWrapper panel={panel}>
            <div>Panel</div>
          </PanelActionsWrapper>,
          { wrapper: getWrapper({ grafanaContext }) }
        );
        await hoverAndRest(screen.getByText('Panel'));
        expect(within(getToolbar()).getByRole('button', { name: 'Quick edits' })).toBeInTheDocument();

        act(() => grafanaContext.chrome.update({ kioskMode: KioskMode.Full }));

        expect(within(getToolbar()).getByRole('button', { name: 'Expand (v)' })).toBeInTheDocument();
        expect(within(getToolbar()).queryByRole('button', { name: 'Quick edits' })).not.toBeInTheDocument();
      });

      test('in view mode, applying a preset switches the dashboard to edit mode as an undoable edit', async () => {
        presets = [
          {
            pluginId: 'with-quick-edits',
            name: 'Hidden legend',
            hash: 'hidden-legend',
            options: { legend: { showLegend: false } },
          },
        ];
        const { dashboard, panel, user } = await renderWithQuickEdits({ isEditing: false });

        await user.click(within(getToolbar()).getByRole('button', { name: 'Quick edits' }));
        await user.click(within(getToolbar()).getByRole('button', { name: 'Style' }));
        await user.click(
          within(screen.getByRole('dialog', { name: 'Style' })).getByRole('button', { name: 'Hidden legend' })
        );

        expect(panel.state.options).toEqual({ legend: { showLegend: false } });
        expect(dashboard.state.isEditing).toBe(true);
        expect(dashboard.state.sidebar.state.undoStack.map(({ description }) => description)).toEqual([
          'Apply panel preset',
        ]);
      });

      test.each([
        { id: 'gauge', supplier: gaugePresetsSupplier, matching: 'Standard', other: 'Segmented' },
        { id: 'bargauge', supplier: barGaugePresetsSupplier, matching: 'Basic', other: 'Basic vertical' },
      ])(
        'a matching $id preset with a null base threshold preserves view mode and redo',
        async ({ id, supplier, matching, other }) => {
          const plugin = getPanelPlugin({ id }).setPresetsSupplier(supplier);
          presets = getPluginPresets(plugin, [toDataFrame({ fields: [{ name: 'value', values: [1, 2] }] })]);
          const initialPreset = presets.find((preset) => preset.name === matching);
          const { dashboard, panel, user } = await renderWithQuickEdits({ isEditing: false, initialPreset });
          const { sidebar } = dashboard.state;
          expect(panel.state.fieldConfig.defaults.thresholds?.steps[0].value).toBe(-Infinity);
          expect(initialPreset?.fieldConfig?.defaults?.thresholds?.steps[0].value).toBeNull();

          await user.click(within(getToolbar()).getByRole('button', { name: 'Quick edits' }));
          await user.click(within(getToolbar()).getByRole('button', { name: 'Style' }));
          const card = within(screen.getByRole('dialog', { name: 'Style' }));
          const apply = (name: string) => user.click(card.getByRole('button', { name }));
          await apply(matching);
          expect(dashboard.state.isEditing).toBe(false);
          expect(sidebar.state.undoStack).toHaveLength(0);

          await apply(other);
          const changed = panel.state.options;
          act(() => sidebar.undoAction());
          expect(panel.state.options).not.toEqual(changed);
          await apply(matching);
          act(() => sidebar.redoAction());
          expect(panel.state.options).toEqual(changed);
        }
      );

      test('a matching preset keeps view mode and preserves redo after undoing a change', async () => {
        presets = [
          {
            pluginId: 'with-quick-edits',
            name: 'Shown legend',
            hash: 'shown-legend',
            options: { legend: { showLegend: true } },
          },
          {
            pluginId: 'with-quick-edits',
            name: 'Hidden legend',
            hash: 'hidden-legend',
            options: { legend: { showLegend: false } },
          },
        ];
        const { dashboard, panel, user } = await renderWithQuickEdits({ isEditing: false });
        const { sidebar } = dashboard.state;

        await user.click(within(getToolbar()).getByRole('button', { name: 'Quick edits' }));
        await user.click(within(getToolbar()).getByRole('button', { name: 'Style' }));
        const card = within(await screen.findByRole('dialog', { name: 'Style' }));
        await user.click(card.getByRole('button', { name: 'Shown legend' }));
        expect(dashboard.state.isEditing).toBe(false);
        expect(sidebar.state.undoStack).toHaveLength(0);

        await user.click(card.getByRole('button', { name: 'Hidden legend' }));
        act(() => sidebar.undoAction());
        expect(panel.state.options).toEqual({ legend: { showLegend: true } });
        await user.click(card.getByRole('button', { name: 'Shown legend' }));
        act(() => sidebar.redoAction());
        expect(panel.state.options).toEqual({ legend: { showLegend: false } });
      });

      test('clearing an empty select leaves view mode intact but clearing a selection is undoable', async () => {
        const { dashboard, panel, user } = await renderWithQuickEdits({ isEditing: false });
        const { sidebar } = dashboard.state;
        await user.click(within(getToolbar()).getByRole('button', { name: 'Quick edits' }));
        await user.click(within(getToolbar()).getByRole('button', { name: 'Legend: Shown' }));
        const placement = screen.getByRole('combobox', { name: 'Placement' });
        await user.click(placement);
        await user.keyboard('{Backspace}');
        expect(dashboard.state.isEditing).toBe(false);
        expect(sidebar.state.undoStack).toHaveLength(0);

        await user.click(screen.getByText('Right'));
        expect(panel.state.options).toMatchObject({ legend: { placement: 'right' } });
        await user.click(placement);
        await user.keyboard('{Backspace}');
        expect(panel.state.options).toEqual({ legend: { showLegend: true } });
        act(() => sidebar.undoAction());
        expect(panel.state.options).toMatchObject({ legend: { placement: 'right' } });
      });

      test('resetting an absent property through an object editor preserves view mode and redo', async () => {
        const { dashboard, panel, user } = await renderWithQuickEdits({ isEditing: false });
        const { sidebar } = dashboard.state;
        await user.click(within(getToolbar()).getByRole('button', { name: 'Quick edits' }));
        await user.click(within(getToolbar()).getByRole('button', { name: 'Legend: Shown' }));
        const card = within(screen.getByRole('dialog', { name: 'Legend' }));
        const resetPlacement = () => user.click(card.getByRole('button', { name: 'Reset placement' }));

        await resetPlacement();
        expect(dashboard.state.isEditing).toBe(false);
        expect(sidebar.state.undoStack).toHaveLength(0);

        await user.click(card.getByRole('combobox', { name: 'Placement' }));
        await user.click(screen.getByText('Right'));
        act(() => sidebar.undoAction());
        await resetPlacement();
        act(() => sidebar.redoAction());
        expect(panel.state.options).toEqual({ legend: { showLegend: true, placement: 'right' } });

        await resetPlacement();
        expect(panel.state.options).toEqual({ legend: { showLegend: true } });
        act(() => sidebar.undoAction());
        expect(panel.state.options).toEqual({ legend: { showLegend: true, placement: 'right' } });
      });

      test("in view mode, a control that emits the panel's current value leaves the dashboard in view mode", async () => {
        const { dashboard, panel, user } = await renderWithQuickEdits({ isEditing: false });
        const thresholds = panel.state.fieldConfig.defaults.thresholds;

        await user.click(within(getToolbar()).getByRole('button', { name: 'Quick edits' }));
        await user.click(within(getToolbar()).getByRole('button', { name: /^Thresholds/ }));
        const card = screen.getByRole('dialog', { name: 'Thresholds' });
        await user.click(within(card).getByDisplayValue('80'));
        await user.tab();

        expect(within(card).getByDisplayValue('80')).toBeInTheDocument();
        expect(panel.state.fieldConfig.defaults.thresholds).toEqual(thresholds);
        expect(dashboard.state.isEditing).toBe(false);
      });

      test.each([
        { mode: 'view', isEditing: false },
        { mode: 'edit', isEditing: true },
      ])('in $mode mode, showing quick edits and opening a card report the mode', async ({ mode, isEditing }) => {
        const shown = jest.spyOn(DashboardInteractions, 'panelQuickEditsShown').mockImplementation();
        const opened = jest.spyOn(DashboardInteractions, 'panelQuickEditOpened').mockImplementation();
        const { user } = await renderWithQuickEdits({ isEditing });

        await user.click(within(getToolbar()).getByRole('button', { name: 'Quick edits' }));
        await user.click(within(getToolbar()).getByRole('button', { name: 'Legend: Shown' }));

        expect(shown).toHaveBeenCalledWith({ panel_type: 'with-quick-edits', panel_id: 1, mode });
        expect(opened).toHaveBeenCalledWith({
          quick_edit: 'legend',
          panel_type: 'with-quick-edits',
          panel_id: 1,
          mode,
        });
        shown.mockRestore();
        opened.mockRestore();
      });

      test('Quick edits swaps the panel actions for the quick edits, which change the panel', async () => {
        const { panel, user } = await renderWithQuickEdits({ isEditing: true });

        await user.click(within(getToolbar()).getByRole('button', { name: 'Quick edits' }));
        expect(within(getToolbar()).getByRole('button', { name: 'More actions' }).closest('[inert]')).not.toBeNull();
        await user.click(within(getToolbar()).getByRole('button', { name: 'Legend: Shown' }));
        await user.click(
          within(screen.getByRole('dialog', { name: 'Legend' })).getByRole('switch', { name: 'Visibility' })
        );

        expect(panel.state.options).toEqual({ legend: { showLegend: false } });
        expect(within(getToolbar()).getByRole('button', { name: 'Legend: Hidden' })).toBeInTheDocument();
      });

      async function openLegendCard() {
        const context = await renderWithQuickEdits({ isEditing: true });
        await context.user.click(within(getToolbar()).getByRole('button', { name: 'Quick edits' }));
        await context.user.click(within(getToolbar()).getByRole('button', { name: 'Legend: Shown' }));
        return context;
      }

      test('closing a quick edit card with its close button keeps the popover open on its actions', async () => {
        const { user } = await openLegendCard();

        await user.click(within(screen.getByRole('dialog', { name: 'Legend' })).getByRole('button', { name: 'Close' }));

        expect(within(getToolbar()).getByRole('button', { name: 'Quick edits' })).toHaveFocus();
        expect(within(getToolbar()).getByRole('button', { name: 'Panel settings' }).closest('[inert]')).toBeNull();
      });

      test('Escape on a quick edit card the pointer is over keeps the popover open on its actions', async () => {
        const { user } = await openLegendCard();

        await user.hover(screen.getByRole('dialog', { name: 'Legend' }));
        await user.keyboard('{Escape}');

        expect(within(getToolbar()).getByRole('button', { name: 'Quick edits' })).toHaveFocus();
        expect(within(getToolbar()).getByRole('button', { name: 'Panel settings' }).closest('[inert]')).toBeNull();
      });

      test('after a quick edit card closes, the popover closes once the pointer moves off the panel', async () => {
        const { user } = await openLegendCard();
        await user.click(within(screen.getByRole('dialog', { name: 'Legend' })).getByRole('button', { name: 'Close' }));
        expect(getToolbar()).toBeInTheDocument();

        await user.hover(document.body);

        expect(screen.queryByRole('toolbar', { name: 'Panel actions' })).not.toBeInTheDocument();
      });

      test('when the open quick edit is no longer offered, the popover closes once the pointer moves off the panel', async () => {
        const { panel, user } = await openLegendCard();

        offersLegend = false;
        act(() => panel.onOptionsChange({ legend: { showLegend: false } }));
        expect(screen.queryByRole('dialog', { name: 'Legend' })).not.toBeInTheDocument();
        // From the bar, as the button the pointer was on went with the quick edit.
        await user.hover(getToolbar());
        await user.hover(document.body);

        expect(screen.queryByRole('toolbar', { name: 'Panel actions' })).not.toBeInTheDocument();
      });

      test('the panel is outlined while its quick edit card is open', async () => {
        const { user } = await renderWithQuickEdits({ isEditing: true });
        await user.click(within(getToolbar()).getByRole('button', { name: 'Quick edits' }));
        await user.click(within(getToolbar()).getByRole('button', { name: 'Legend: Shown' }));

        // Inside the panel, so it stays under the actions bar that overlaps the panel's top edge.
        expect(screen.getByTestId('reference-child')).toContainElement(screen.getByTestId('quick-edit-panel-outline'));

        await user.click(within(screen.getByRole('dialog', { name: 'Legend' })).getByRole('button', { name: 'Close' }));

        expect(screen.queryByTestId('quick-edit-panel-outline')).not.toBeInTheDocument();
      });
    });
  });
});
