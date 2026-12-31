import { of } from 'rxjs';
import { testWithFeatureToggles, waitFor } from 'test/test-utils';

import {
  FieldType,
  LoadingState,
  type PanelData,
  type PluginExtensionPanelContext,
  PluginExtensionTypes,
  getDefaultTimeRange,
  store,
  toDataFrame,
} from '@grafana/data';
import { getPanelPlugin } from '@grafana/data/test';
import { config, locationService, setPluginImportUtils } from '@grafana/runtime';
import { FlagKeys, setGetObservablePluginLinks } from '@grafana/runtime/internal';
import {
  LocalValueVariable,
  SceneQueryRunner,
  SceneTimeRange,
  SceneVariableSet,
  VizPanel,
  VizPanelMenu,
} from '@grafana/scenes';
import { LegendDisplayMode, type VizLegendOptions } from '@grafana/schema';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { appEvents } from 'app/core/app_events';
import { LS_STYLES_COPY_KEY } from 'app/core/constants';
import { contextSrv } from 'app/core/services/context_srv';
import { type GetExploreUrlArguments } from 'app/core/utils/explore';
import { grantUserPermissions } from 'app/features/alerting/unified/mocks';
import { type RuleFormValues } from 'app/features/alerting/unified/types/rule-form';
import { scenesPanelToRuleFormValues } from 'app/features/alerting/unified/utils/rule-form';
import { setMobileViewport } from 'app/features/dashboard-scene/utils/mobileViewportTestUtils';
import {
  buildPanelAnnotationsFromDashboard,
  buildPanelElementFromDashboard,
  hasPanelAnnotations,
} from 'app/features/notebook/addPanel/buildPanelElementFromDashboard';
import { quickAddPanelToNotebook } from 'app/features/notebook/addPanel/quickAddPanelToNotebook';
import { getRecentNotebook } from 'app/features/notebook/addPanel/recentNotebook';
import { freezeAnnotation } from 'app/features/notebook/scene/layout-notebook/frozenAnnotations';
import { defaultPanelKind } from 'app/features/notebook/types';
import * as storeModule from 'app/store/store';
import { AccessControlAction } from 'app/types/accessControl';
import { ShowConfirmModalEvent } from 'app/types/events';

import { type ComposerSession } from '../composer/ComposerSession';
import { buildPanelEditScene } from '../panel-edit/PanelEditor';
import { DashboardInteractions } from '../utils/interactions';

import { DashboardScene } from './DashboardScene';
import { LibraryPanelBehavior } from './LibraryPanelBehavior';
import { NewAlertRuleDrawer } from './NewAlertRuleDrawer';
import { VizPanelLinks, VizPanelLinksMenu } from './PanelLinks';
import { onRemovePanel, panelMenuBehavior, toggleVizPanelLegend } from './PanelMenuBehavior';
import { VizPanelHeaderActions } from './VizPanelHeaderActions';
import { DefaultGridLayoutManager } from './layout-default/DefaultGridLayoutManager';

const mocks = {
  contextSrv: jest.mocked(contextSrv),
  getExploreUrl: jest.fn(),
  notifyApp: jest.fn(),
};

jest.mock('app/core/utils/explore', () => ({
  ...jest.requireActual('app/core/utils/explore'),
  getExploreUrl: (options: GetExploreUrlArguments) => {
    return mocks.getExploreUrl(options);
  },
}));

jest.mock('app/core/services/context_srv');
jest.mock('app/features/notebook/addPanel/buildPanelElementFromDashboard');
jest.mock('app/features/notebook/addPanel/quickAddPanelToNotebook', () => ({ quickAddPanelToNotebook: jest.fn() }));
jest.mock('app/features/notebook/addPanel/recentNotebook', () => ({ getRecentNotebook: jest.fn() }));

jest.mock('app/store/store', () => ({
  dispatch: jest.fn(),
}));

jest.mock('app/features/alerting/unified/utils/rule-form', () =>
  jest
    .requireActual('test/helpers/partialMock')
    .partialMock(jest.requireActual('app/features/alerting/unified/utils/rule-form'), {
      scenesPanelToRuleFormValues: jest.fn((...args) =>
        jest.requireActual('app/features/alerting/unified/utils/rule-form').scenesPanelToRuleFormValues(...args)
      ),
    })
);

afterEach(() => {
  jest
    .mocked(scenesPanelToRuleFormValues)
    .mockReset()
    .mockImplementation(
      jest.requireActual('app/features/alerting/unified/utils/rule-form').scenesPanelToRuleFormValues
    );
});

const getObservablePluginLinksMock = jest.fn().mockReturnValue(of([]));
setGetObservablePluginLinks(getObservablePluginLinksMock);

describe('onRemovePanel', () => {
  it('opens the confirmation only after the menu has had a chance to release focus', async () => {
    const { scene, panel } = await buildTestScene({});
    const publish = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    jest.useFakeTimers();

    try {
      onRemovePanel(scene, panel);
      expect(publish).not.toHaveBeenCalled();

      jest.runOnlyPendingTimers();
      expect(publish).toHaveBeenCalledWith(expect.any(ShowConfirmModalEvent));
    } finally {
      jest.useRealTimers();
      publish.mockRestore();
    }
  });
});

const panelActionsPopoverOff = { [FlagKeys.GrafanaPanelActionsPopover]: false };

describe('panelMenuBehavior', () => {
  beforeAll(() => {
    locationService.push('/d/dash-1?from=now-5m&to=now');
  });

  beforeEach(() => {
    setTestFlags(panelActionsPopoverOff);
  });

  afterEach(() => {
    setTestFlags({});
  });

  it('Given standard panel', async () => {
    const { menu, panel } = await buildTestScene({});

    panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

    mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
    mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

    menu.activate();

    await new Promise((r) => setTimeout(r, 1));

    expect(menu.state.items?.length).toBe(7);
    // verify view panel url keeps url params and adds viewPanel=<panel-key>
    expect(menu.state.items?.[0].href).toBe('/d/dash-1?from=now-5m&to=now&viewPanel=a$panel-12');
    // verify edit url keeps url time range
    expect(menu.state.items?.[1].href).toBe('/d/dash-1?from=now-5m&to=now&editPanel=12');
    // verify share
    expect(menu.state.items?.[2].text).toBe('Share');
    // verify explore url
    expect(menu.state.items?.[3].href).toBe('/explore');

    // Verify explore url is called with correct arguments
    const getExploreArgs: GetExploreUrlArguments = mocks.getExploreUrl.mock.calls[0][0];
    expect(getExploreArgs.dsRef).toEqual({ uid: 'my-uid' });
    expect(getExploreArgs.queries).toEqual([{ query: 'QueryA', refId: 'A' }]);
    expect(getExploreArgs.scopedVars?.__sceneObject?.value).toBe(panel);

    expect(menu.state.items?.[4].text).toBe('Inspect');
    expect(menu.state.items?.[4].subMenu).toBeDefined();

    expect(menu.state.items?.[4].subMenu?.length).toBe(3);

    expect(menu.state.items?.[5].text).toBe('Time settings');
  });

  it.each(['view', 'agent'] as const)('opens panel editing from the %s menu and enters Editing', async (mode) => {
    setTestFlags({ ...panelActionsPopoverOff, dashboardNewLayouts: true, 'grafana.dashboardPreviewMode': true });
    const { scene, panel, menu } = await buildTestScene({});
    let deactivateMenu = () => {};
    try {
      scene.setState({ mode, isEditing: true, editable: true });
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });
      deactivateMenu = menu.activate();
      await waitFor(() =>
        expect(menu.state.items?.find((item) => item.text === 'Edit')?.href).toContain('editPanel=12')
      );
      scene.urlSync?.updateFromUrl({ editPanel: 'panel-12' });
      await waitFor(() => expect(scene.state.editPanel?.getUrlKey()).toBe('12'));
      expect(scene.state.mode).toBe('edit');
    } finally {
      deactivateMenu();
      setTestFlags({});
    }
  });

  describe('legend toggle', () => {
    const legend = (overrides: Partial<VizLegendOptions>): VizLegendOptions => ({
      showLegend: true,
      displayMode: LegendDisplayMode.List,
      placement: 'bottom',
      calcs: [],
      ...overrides,
    });

    it.each([
      { name: 'visible list legend', legend: legend({}), expected: 'Hide legend' },
      { name: 'showLegend: false', legend: legend({ showLegend: false }), expected: 'Show legend' },
      {
        name: 'deprecated hidden display mode',
        legend: legend({ displayMode: LegendDisplayMode.Hidden }),
        expected: 'Show legend',
      },
    ])('labels the menu item "$expected" for a $name', async ({ legend, expected }) => {
      const { menu, panel } = await buildTestScene({});
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });
      panel.setState({ options: { legend } });

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      const moreSubMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu;
      expect(moreSubMenu?.find((i) => /legend/.test(i.text))?.text).toBe(expected);
    });

    it.each(['view', 'composer'] as const)('offers the legend toggle and Time settings in %s mode', async (mode) => {
      setTestFlags({ ...panelActionsPopoverOff, dashboardNewLayouts: true, 'grafana.dashboardPreviewMode': true });
      const { scene, menu, panel } = await buildTestScene({});
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });
      panel.setState({ options: { legend: legend({}) } });
      scene.setState({ mode, isEditing: true });

      const deactivate = menu.activate();
      await new Promise((r) => setTimeout(r, 1));
      deactivate();

      const moreSubMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu ?? [];
      const itemTexts = [...(menu.state.items ?? []), ...moreSubMenu].map((i) => i.text);
      expect(itemTexts).toEqual(expect.arrayContaining(['Hide legend', 'Time settings']));
    });

    it.each([
      { name: 'hides a visible legend', legend: legend({}), update: { showLegend: false } },
      {
        name: 'shows a legend hidden by showLegend',
        legend: legend({ showLegend: false }),
        update: { showLegend: true },
      },
      {
        name: 'shows a legend hidden by the deprecated display mode by switching it to list',
        legend: legend({ displayMode: LegendDisplayMode.Hidden }),
        update: { showLegend: true, displayMode: LegendDisplayMode.List },
      },
    ])('$name', ({ legend, update }) => {
      const onOptionsChange = jest.fn();
      const panel = { state: { options: { legend } }, onOptionsChange } as unknown as VizPanel;

      toggleVizPanelLegend(panel);

      expect(onOptionsChange).toHaveBeenCalledWith({ legend: update });
    });
  });

  it('should have reduced menu options when panel editor is open', async () => {
    const { scene, menu, panel } = await buildTestScene({});
    scene.setState({ editPanel: buildPanelEditScene(panel) });
    panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

    mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
    mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

    config.unifiedAlertingEnabled = true;
    grantUserPermissions([AccessControlAction.AlertingRuleRead, AccessControlAction.AlertingRuleUpdate]);

    menu.activate();

    await new Promise((r) => setTimeout(r, 1));

    expect(menu.state.items?.length).toBe(5);
    expect(menu.state.items?.[0].text).toBe('Share');
    expect(menu.state.items?.[1].text).toBe('Explore');
    expect(menu.state.items?.[2].text).toBe('Inspect');
    expect(menu.state.items?.[3].text).toBe('Time settings');
    expect(menu.state.items?.[4].text).toBe('More...');
    expect(menu.state.items?.[4].subMenu).toBeDefined();

    expect(menu.state.items?.[4].subMenu?.length).toBe(2);
    expect(menu.state.items?.[4].subMenu?.[0].text).toBe('New alert rule');
    expect(menu.state.items?.[4].subMenu?.[1].text).toBe('Get help');
  });

  describe('when grafana.panelActionsPopover is on', () => {
    beforeEach(() => {
      setTestFlags({ [FlagKeys.GrafanaPanelActionsPopover]: true });
      mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
      mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));
    });

    afterEach(() => {
      setTestFlags({});
    });

    async function getMenuItems(setup?: (scene: DashboardScene, panel: VizPanel) => void) {
      const { scene, menu, panel } = await buildTestScene({});
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });
      setup?.(scene, panel);

      menu.activate();
      await waitFor(() => expect(menu.state.items?.length).toBeGreaterThan(0));

      const items = menu.state.items ?? [];
      const moreItems = items.find((i) => i.text === 'More...')?.subMenu ?? [];
      return { itemTexts: items.map((i) => i.text), moreItemTexts: moreItems.map((i) => i.text) };
    }

    it('in view mode, leaves out View, Edit and Explore but keeps Copy', async () => {
      const { itemTexts, moreItemTexts } = await getMenuItems();

      expect(itemTexts).not.toContain('View');
      expect(itemTexts).not.toContain('Edit');
      expect(itemTexts).not.toContain('Explore');
      expect(itemTexts).toContain('Share');
      expect(itemTexts).toContain('Inspect');
      expect(moreItemTexts).toContain('Copy');
    });

    it('in edit mode, leaves out View, Edit, Duplicate and Remove but keeps Explore and Copy', async () => {
      const { itemTexts, moreItemTexts } = await getMenuItems((scene) => scene.setState({ isEditing: true }));

      expect(itemTexts).not.toContain('View');
      expect(itemTexts).not.toContain('Edit');
      expect(itemTexts).not.toContain('Remove');
      expect(itemTexts).toContain('Explore');
      expect(moreItemTexts).toContain('Copy');
      expect(moreItemTexts).not.toContain('Duplicate');
      expect(moreItemTexts).toContain('New library panel');
    });

    it('in composer mode over Editing, leaves out Duplicate and Remove, which the popover offers', async () => {
      const { itemTexts, moreItemTexts } = await getMenuItems((scene) =>
        scene.setState({ mode: 'composer', isEditing: true, composerEditing: true })
      );

      expect(moreItemTexts).toContain('Copy');
      expect(moreItemTexts).not.toContain('Duplicate');
      expect(itemTexts).not.toContain('Remove');
    });

    it.each([false, true])(
      'for a repeated panel, labels Copy as "Copy repeated panel" (edit mode: %s)',
      async (isEditing) => {
        const { moreItemTexts } = await getMenuItems((scene, panel) => {
          scene.setState({ isEditing });
          panel.setState({ repeatSourceKey: 'panel-1' });
        });

        expect(moreItemTexts).toContain('Copy repeated panel');
        expect(moreItemTexts).not.toContain('Copy');
      }
    );

    it('offers Group by… when the panel supports grouping, and it opens the group by picker', async () => {
      const headerActions = new VizPanelHeaderActions({ isGroupByActionSupported: true });
      const { menu, panel } = await buildTestScene({});
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });
      panel.setState({ headerActions });

      menu.activate();
      await waitFor(() => expect(menu.state.items?.length).toBeGreaterThan(0));

      const groupBy = menu.state.items?.find((i) => i.text === 'Group by…');
      expect(groupBy).toBeDefined();

      groupBy?.onClick?.({} as React.MouseEvent);
      expect(headerActions.state.isGroupByPickerOpen).toBe(true);
    });

    it.each([
      { isEditing: false, mode: 'view' },
      { isEditing: true, mode: 'edit' },
    ])(
      'reports Copy as clicked in the menu of the panel actions popover, in $mode mode',
      async ({ isEditing, mode }) => {
        const track = jest.spyOn(DashboardInteractions, 'panelActionClicked').mockImplementation();
        try {
          const { scene, menu, panel } = await buildTestScene({});
          scene.setState({ isEditing });
          jest.spyOn(scene, 'copyPanel').mockImplementation();
          panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });
          menu.activate();
          await waitFor(() => expect(menu.state.items?.length).toBeGreaterThan(0));

          const moreMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu ?? [];
          moreMenu.find((i) => i.text === 'Copy')?.onClick?.({} as React.MouseEvent);

          expect(track).toHaveBeenCalledTimes(1);
          expect(track).toHaveBeenCalledWith('copy', 12, 'actions_popover_menu', 'table', mode);
        } finally {
          track.mockRestore();
        }
      }
    );

    it('reports Group by… as clicked in the menu of the panel actions popover', async () => {
      const track = jest.spyOn(DashboardInteractions, 'panelActionClicked').mockImplementation();
      try {
        const { menu, panel } = await buildTestScene({});
        panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });
        panel.setState({ headerActions: new VizPanelHeaderActions({ isGroupByActionSupported: true }) });
        menu.activate();
        await waitFor(() => expect(menu.state.items?.length).toBeGreaterThan(0));

        menu.state.items?.find((i) => i.text === 'Group by…')?.onClick?.({} as React.MouseEvent);

        expect(track).toHaveBeenCalledTimes(1);
        expect(track).toHaveBeenCalledWith('group_by', 12, 'actions_popover_menu', 'table', 'view');
      } finally {
        track.mockRestore();
      }
    });

    it('does not offer Group by… when the panel does not support grouping', async () => {
      const { itemTexts } = await getMenuItems((_scene, panel) =>
        panel.setState({ headerActions: new VizPanelHeaderActions({ isGroupByActionSupported: false }) })
      );

      expect(itemTexts).not.toContain('Group by…');
    });

    it('while searching panels, keeps all items because panels are shown without the popover', async () => {
      const { itemTexts } = await getMenuItems((scene) => scene.setState({ panelSearch: 'cpu' }));

      expect(itemTexts).toEqual(expect.arrayContaining(['View', 'Edit', 'Explore']));
    });
  });

  describe('when extending panel menu from plugins', () => {
    it('should contain menu item from link extension', async () => {
      getObservablePluginLinksMock.mockReturnValue(
        of([
          {
            id: '1',
            pluginId: '...',
            type: PluginExtensionTypes.link,
            title: 'Declare incident',
            description: 'Declaring an incident in the app',
            path: '/a/grafana-basic-app/declare-incident',
          },
        ])
      );

      const { menu, panel } = await buildTestScene({});

      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
      mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

      menu.activate();

      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.length).toBe(8);

      const extensionsSubMenu = menu.state.items?.find((i) => i.text === 'Extensions')?.subMenu;

      expect(extensionsSubMenu).toEqual(
        expect.arrayContaining([
          expect.objectContaining({
            text: 'Declare incident',
            href: '/a/grafana-basic-app/declare-incident',
          }),
        ])
      );
    });

    it('should truncate menu item title to 25 chars', async () => {
      getObservablePluginLinksMock.mockReturnValue(
        of([
          {
            id: '1',
            pluginId: '...',
            type: PluginExtensionTypes.link,
            title: 'Declare incident when pressing this amazing menu item',
            description: 'Declaring an incident in the app',
            path: '/a/grafana-basic-app/declare-incident',
          },
        ])
      );

      const { menu, panel } = await buildTestScene({});

      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
      mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

      menu.activate();

      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.length).toBe(8);

      const extensionsSubMenu = menu.state.items?.find((i) => i.text === 'Extensions')?.subMenu;

      expect(extensionsSubMenu).toEqual(
        expect.arrayContaining([
          expect.objectContaining({
            text: 'Declare incident when...',
            href: '/a/grafana-basic-app/declare-incident',
          }),
        ])
      );
    });

    it('should show icons for link extensions (if they provide it)', async () => {
      getObservablePluginLinksMock.mockReturnValue(
        of([
          {
            id: '1',
            pluginId: '...',
            type: PluginExtensionTypes.link,
            title: 'Declare incident when pressing this amazing menu item',
            description: 'Declaring an incident in the app',
            path: '/a/grafana-basic-app/declare-incident',
            icon: 'external-link-alt',
          },
        ])
      );

      const { menu, panel } = await buildTestScene({});

      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
      mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

      menu.activate();

      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.length).toBe(8);

      const extensionsSubMenu = menu.state.items?.find((i) => i.text === 'Extensions')?.subMenu;

      expect(extensionsSubMenu).toEqual(
        expect.arrayContaining([
          expect.objectContaining({
            text: 'Declare incident when...',
            href: '/a/grafana-basic-app/declare-incident',
            iconClassName: 'external-link-alt',
          }),
        ])
      );
    });

    it('should pass onClick from plugin extension link to menu item', async () => {
      const expectedOnClick = jest.fn();

      getObservablePluginLinksMock.mockReturnValue(
        of([
          {
            id: '1',
            pluginId: '...',
            type: PluginExtensionTypes.link,
            title: 'Declare incident when pressing this amazing menu item',
            description: 'Declaring an incident in the app',
            onClick: expectedOnClick,
          },
        ])
      );

      const { menu, panel } = await buildTestScene({});

      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
      mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

      menu.activate();

      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.length).toBe(8);

      const extensionsSubMenu = menu.state.items?.find((i) => i.text === 'Extensions')?.subMenu;
      const menuItem = extensionsSubMenu?.find((i) => (i.text = 'Declare incident when...'));

      menuItem?.onClick?.({} as React.MouseEvent);
      expect(expectedOnClick).toBeCalledTimes(1);
    });

    it('should pass context with correct values when configuring extension', async () => {
      const data: PanelData = {
        series: [
          toDataFrame({
            fields: [
              { name: 'time', type: FieldType.time },
              { name: 'score', type: FieldType.number },
            ],
          }),
        ],
        timeRange: getDefaultTimeRange(),
        state: LoadingState.Done,
      };

      const { menu, panel } = await buildTestScene({});

      panel.state.$data?.setState({ data });
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      menu.activate();

      await new Promise((r) => setTimeout(r, 1));

      const context: PluginExtensionPanelContext = {
        id: 12,
        pluginId: 'table',
        title: 'Panel A',
        timeZone: 'Africa/Abidjan',
        timeRange: {
          from: 'now-5m',
          to: 'now',
        },
        targets: [
          {
            refId: 'A',
            // @ts-expect-error
            query: 'QueryA',
          },
        ],
        dashboard: {
          tags: ['database', 'panel'],
          uid: 'dash-1',
          title: 'My dashboard',
        },
        scopedVars: {
          a: {
            text: 'a',
            value: 'a',
          },
        },
        data,
        panelPathId: expect.any(String) as unknown as string,
      };

      expect(getObservablePluginLinksMock).toBeCalledWith(expect.objectContaining({ context }));
    });

    it('should pass context with default time zone values when configuring extension', async () => {
      const data: PanelData = {
        series: [
          toDataFrame({
            fields: [
              { name: 'time', type: FieldType.time },
              { name: 'score', type: FieldType.number },
            ],
          }),
        ],
        timeRange: getDefaultTimeRange(),
        state: LoadingState.Done,
      };

      const { menu, panel, scene } = await buildTestScene({});

      panel.state.$data?.setState({ data });
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });
      scene.state.$timeRange?.setState({ timeZone: undefined });

      menu.activate();

      await new Promise((r) => setTimeout(r, 1));

      const context: PluginExtensionPanelContext = {
        id: 12,
        pluginId: 'table',
        title: 'Panel A',
        timeZone: 'browser',
        timeRange: {
          from: 'now-5m',
          to: 'now',
        },
        targets: [
          {
            refId: 'A',
            // @ts-expect-error
            query: 'QueryA',
          },
        ],
        dashboard: {
          tags: ['database', 'panel'],
          uid: 'dash-1',
          title: 'My dashboard',
        },
        scopedVars: {
          a: {
            text: 'a',
            value: 'a',
          },
        },
        data,
        panelPathId: expect.any(String) as unknown as string,
      };

      expect(getObservablePluginLinksMock).toBeCalledWith(expect.objectContaining({ context }));
    });

    it('should contain menu item with category', async () => {
      getObservablePluginLinksMock.mockReturnValue(
        of([
          {
            id: '1',
            pluginId: '...',
            type: PluginExtensionTypes.link,
            title: 'Declare incident',
            description: 'Declaring an incident in the app',
            path: '/a/grafana-basic-app/declare-incident',
            category: 'Incident',
          },
        ])
      );

      const { menu, panel } = await buildTestScene({});

      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
      mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

      menu.activate();

      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.length).toBe(8);

      const extensionsSubMenu = menu.state.items?.find((i) => i.text === 'Extensions')?.subMenu;

      expect(extensionsSubMenu).toEqual(
        expect.arrayContaining([
          expect.objectContaining({
            text: 'Incident',
            subMenu: expect.arrayContaining([
              expect.objectContaining({
                text: 'Declare incident',
                href: '/a/grafana-basic-app/declare-incident',
              }),
            ]),
          }),
        ])
      );
    });

    it('should truncate category to 25 chars', async () => {
      getObservablePluginLinksMock.mockReturnValue(
        of([
          {
            id: '1',
            pluginId: '...',
            type: PluginExtensionTypes.link,
            title: 'Declare incident',
            description: 'Declaring an incident in the app',
            path: '/a/grafana-basic-app/declare-incident',
            category: 'Declare incident when pressing this amazing menu item',
          },
        ])
      );

      const { menu, panel } = await buildTestScene({});

      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
      mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

      menu.activate();

      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.length).toBe(8);

      const extensionsSubMenu = menu.state.items?.find((i) => i.text === 'Extensions')?.subMenu;

      expect(extensionsSubMenu).toEqual(
        expect.arrayContaining([
          expect.objectContaining({
            text: 'Declare incident when...',
            subMenu: expect.arrayContaining([
              expect.objectContaining({
                text: 'Declare incident',
                href: '/a/grafana-basic-app/declare-incident',
              }),
            ]),
          }),
        ])
      );
    });

    it('should contain menu item with category and append items without category after divider', async () => {
      getObservablePluginLinksMock.mockReturnValue(
        of([
          {
            id: '1',
            pluginId: '...',
            type: PluginExtensionTypes.link,
            title: 'Declare incident',
            description: 'Declaring an incident in the app',
            path: '/a/grafana-basic-app/declare-incident',
            category: 'Incident',
          },
          {
            id: '2',
            pluginId: '...',
            type: PluginExtensionTypes.link,
            title: 'Create forecast',
            description: 'Declaring an incident in the app',
            path: '/a/grafana-basic-app/declare-incident',
          },
        ])
      );

      const { menu, panel } = await buildTestScene({});

      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
      mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

      menu.activate();

      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.length).toBe(8);

      const extensionsSubMenu = menu.state.items?.find((i) => i.text === 'Extensions')?.subMenu;

      expect(extensionsSubMenu).toEqual(
        expect.arrayContaining([
          expect.objectContaining({
            text: 'Incident',
            subMenu: expect.arrayContaining([
              expect.objectContaining({
                text: 'Declare incident',
                href: '/a/grafana-basic-app/declare-incident',
              }),
            ]),
          }),
          expect.objectContaining({
            type: 'divider',
          }),
          expect.objectContaining({
            text: 'Create forecast',
          }),
        ])
      );
    });

    it('should add root category items to the main menu', async () => {
      getObservablePluginLinksMock.mockReturnValue(
        of([
          {
            id: '1',
            pluginId: '...',
            type: PluginExtensionTypes.link,
            title: 'Root Action',
            description: 'Action at root level',
            path: '/path',
            category: '${root}',
          },
        ])
      );

      const { menu, panel } = await buildTestScene({});

      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
      mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

      menu.activate();

      await new Promise((r) => setTimeout(r, 1));

      // Should be in main menu
      expect(menu.state.items).toEqual(
        expect.arrayContaining([
          expect.objectContaining({
            text: 'Root Action',
            href: '/path',
          }),
        ])
      );

      // Extensions submenu should not exist if only root items
      expect(menu.state.items?.find((i) => i.text === 'Extensions')).toBeUndefined();
    });

    it('it should not contain remove and duplicate menu items when not in edit mode', async () => {
      const { menu, panel } = await buildTestScene({});

      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
      mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

      menu.activate();

      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.find((i) => i.text === 'Remove')).toBeUndefined();
      const moreMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu;
      expect(moreMenu?.find((i) => i.text === 'Duplicate')).toBeUndefined();
      expect(moreMenu?.find((i) => i.text === 'Create library panel')).toBeUndefined();
    });

    it('it should contain remove and duplicate menu items when in edit mode', async () => {
      const { scene, menu, panel } = await buildTestScene({});
      scene.setState({ isEditing: true });

      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
      mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

      menu.activate();

      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.find((i) => i.text === 'Remove')).toBeDefined();
      const moreMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu;
      expect(moreMenu?.find((i) => i.text === 'Duplicate')).toBeDefined();
      expect(moreMenu?.find((i) => i.text === 'New library panel')).toBeDefined();
    });

    it.each([
      { when: 'over Editing', composerEditing: true, assistantWorking: false, offered: ['Duplicate', 'Remove'] },
      { when: 'over Viewing', composerEditing: false, assistantWorking: false, offered: [] },
      { when: 'over Editing during an Assistant turn', composerEditing: true, assistantWorking: true, offered: [] },
    ])(
      'in composer mode $when, offers $offered of Duplicate and Remove',
      async ({ composerEditing, assistantWorking, offered }) => {
        const { scene, menu, panel } = await buildTestScene({});
        scene.setState({ mode: 'composer', isEditing: true, composerEditing });
        jest.spyOn(scene, 'getComposerSession').mockReturnValue(composerSession({ assistantWorking }));
        panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

        menu.activate();
        await waitFor(() => expect(menu.state.items?.length).toBeGreaterThan(0));

        const items = menu.state.items ?? [];
        const moreItems = items.find((i) => i.text === 'More...')?.subMenu ?? [];
        const texts = [...moreItems, ...items].map((i) => i.text);
        expect(texts).toContain('Copy');
        expect(texts.filter((text) => text === 'Duplicate' || text === 'Remove')).toEqual(offered);
      }
    );

    it.each([
      { itemText: 'Duplicate', reportedItem: 'duplicate' },
      { itemText: 'Copy', reportedItem: 'copy' },
      { itemText: 'Remove', reportedItem: 'delete' },
    ])(
      'reports $reportedItem with the panel id and panel type when $itemText is clicked in the panel menu',
      async ({ itemText, reportedItem }) => {
        const track = jest.spyOn(DashboardInteractions, 'panelActionClicked').mockImplementation();
        try {
          const { scene, menu, panel } = await buildTestScene({});
          scene.setState({ isEditing: true });
          jest.spyOn(scene, 'duplicatePanel').mockImplementation();
          jest.spyOn(scene, 'copyPanel').mockImplementation();
          panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });
          menu.activate();
          await new Promise((r) => setTimeout(r, 1));

          const items = menu.state.items ?? [];
          const subMenu = items.find((i) => i.text === 'More...')?.subMenu ?? [];
          const item = [...items, ...subMenu].find((i) => i.text === itemText);
          item?.onClick?.({} as React.MouseEvent);

          expect(track).toHaveBeenCalledTimes(1);
          expect(track).toHaveBeenCalledWith(reportedItem, 12, 'panel', 'table');
        } finally {
          track.mockRestore();
        }
      }
    );

    it.each([
      { itemText: 'Unlink library panel', reportedItem: 'unlink_library_panel', isLibrary: true },
      { itemText: 'Replace library panel', reportedItem: 'replace_library_panel', isLibrary: true },
      { itemText: 'New library panel', reportedItem: 'new_library_panel', isLibrary: false },
    ])(
      'reports $reportedItem when $itemText is clicked in the panel menu',
      async ({ itemText, reportedItem, isLibrary }) => {
        const track = jest.spyOn(DashboardInteractions, 'panelActionClicked').mockImplementation();
        try {
          const { scene, menu, panel } = await buildTestScene({});
          scene.setState({ isEditing: true });
          jest.spyOn(scene, 'showModal').mockImplementation();
          jest.spyOn(scene, 'onShowAddLibraryPanelDrawer').mockImplementation();
          if (isLibrary) {
            panel.setState({ $behaviors: [new LibraryPanelBehavior({ isLoaded: true, uid: 'uid', name: 'Library' })] });
          }
          panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });
          menu.activate();
          await new Promise((r) => setTimeout(r, 1));

          const moreMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu ?? [];
          moreMenu.find((i) => i.text === itemText)?.onClick?.({} as React.MouseEvent);

          expect(track).toHaveBeenCalledTimes(1);
          expect(track).toHaveBeenCalledWith(reportedItem, 12, 'panel', 'table');
        } finally {
          track.mockRestore();
        }
      }
    );

    it('should only contain explore when embedded', async () => {
      const { menu, panel } = await buildTestScene({ isEmbedded: true });

      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
      mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

      menu.activate();

      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.length).toBe(1);
      expect(menu.state.items?.[0].text).toBe('Explore');
    });

    describe('plugin links', () => {
      it('should not show Metrics Drilldown menu when no Metrics Drilldown links exist', async () => {
        getObservablePluginLinksMock.mockReturnValue(
          of([
            {
              id: '1',
              pluginId: '...',
              type: PluginExtensionTypes.link,
              title: 'Other Extension',
              description: 'Some other extension',
              path: '/a/other-app/action',
            },
          ])
        );

        const { menu, panel } = await buildTestScene({});

        panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

        mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
        mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

        menu.activate();

        await new Promise((r) => setTimeout(r, 1));

        const metricsDrilldownMenu = menu.state.items?.find((i) => i.text === 'Metrics drilldown');
        const extensionsMenu = menu.state.items?.find((i) => i.text === 'Extensions');

        expect(metricsDrilldownMenu).toBeUndefined();
        expect(extensionsMenu).toBeDefined();
        expect(extensionsMenu?.subMenu).toEqual([
          expect.objectContaining({
            text: 'Other Extension',
            href: '/a/other-app/action',
          }),
        ]);
      });

      it('should separate Metrics Drilldown links into their own menu', async () => {
        getObservablePluginLinksMock.mockReturnValue(
          of([
            {
              id: '1',
              pluginId: '...',
              type: PluginExtensionTypes.link,
              title: 'Open in Metrics Drilldown',
              description: 'Open current query in Metrics Drilldown',
              path: '/a/grafana-metricsdrilldown-app/trail',
              category: 'metrics-drilldown',
            },
            {
              id: '2',
              pluginId: '...',
              type: PluginExtensionTypes.link,
              title: 'Other Extension',
              description: 'Some other extension',
              path: '/a/other-app/action',
            },
          ])
        );

        const { menu, panel } = await buildTestScene({});

        panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

        mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
        mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

        menu.activate();

        await new Promise((r) => setTimeout(r, 1));

        expect(menu.state.items?.length).toBe(9); // 7 base items + 2 extension menus

        const metricsDrilldownMenu = menu.state.items?.find((i) => i.text === 'Metrics drilldown');
        const extensionsMenu = menu.state.items?.find((i) => i.text === 'Extensions');

        expect(metricsDrilldownMenu).toBeDefined();
        expect(metricsDrilldownMenu?.iconClassName).toBe('code-branch');
        expect(metricsDrilldownMenu?.subMenu).toEqual(
          expect.arrayContaining([
            expect.objectContaining({
              text: 'Open in Metrics Drilld...',
              href: '/a/grafana-metricsdrilldown-app/trail',
            }),
          ])
        );

        expect(extensionsMenu).toBeDefined();
        expect(extensionsMenu?.iconClassName).toBe('plug');
        expect(extensionsMenu?.subMenu).toEqual([
          expect.objectContaining({
            text: 'Other Extension',
            href: '/a/other-app/action',
          }),
        ]);
      });

      it('should not show extensions menu when no non-Metrics Drilldown links exist', async () => {
        getObservablePluginLinksMock.mockReturnValue(
          of([
            {
              id: '1',
              pluginId: '...',
              type: PluginExtensionTypes.link,
              title: 'Open in Metrics Drilldown',
              description: 'Open current query in Metrics Drilldown',
              path: '/a/grafana-metricsdrilldown-app/trail',
              category: 'metrics-drilldown',
            },
          ])
        );

        const { menu, panel } = await buildTestScene({});

        panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

        mocks.contextSrv.hasAccessToExplore.mockReturnValue(true);
        mocks.getExploreUrl.mockReturnValue(Promise.resolve('/explore'));

        menu.activate();

        await new Promise((r) => setTimeout(r, 1));

        const metricsDrilldownMenu = menu.state.items?.find((i) => i.text === 'Metrics drilldown');
        const extensionsMenu = menu.state.items?.find((i) => i.text === 'Extensions');

        expect(metricsDrilldownMenu).toBeDefined();
        expect(extensionsMenu).toBeUndefined();
        expect(metricsDrilldownMenu?.subMenu).toEqual(
          expect.arrayContaining([
            expect.objectContaining({
              text: 'Open in Metrics Drilld...',
              href: '/a/grafana-metricsdrilldown-app/trail',
            }),
          ])
        );
      });
    });
  });

  describe('onCreateAlert', () => {
    beforeEach(() => {
      jest.mocked(storeModule.dispatch).mockImplementation(() => {});
      jest.spyOn(locationService, 'push').mockImplementation(() => {});
    });

    describe('when createAlertRuleFromPanel is enabled', () => {
      testWithFeatureToggles({ enable: ['createAlertRuleFromPanel'] });

      it('should open the new alert rule drawer with prefilled values on success', async () => {
        const { menu, panel, scene } = await buildTestScene({});
        const mockFormValues: Partial<RuleFormValues> = { name: 'someValue' };

        config.unifiedAlertingEnabled = true;
        grantUserPermissions([AccessControlAction.AlertingRuleRead, AccessControlAction.AlertingRuleUpdate]);

        jest.mocked(scenesPanelToRuleFormValues).mockResolvedValue(mockFormValues);
        const showModalSpy = jest.spyOn(scene, 'showModal');

        menu.activate();
        await new Promise((r) => setTimeout(r, 1));

        const moreMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu;
        const alertMenuItem = moreMenu?.find((i) => i.text === 'New alert rule')?.onClick;
        expect(alertMenuItem).toBeDefined();

        await alertMenuItem?.({} as React.MouseEvent);
        await new Promise((r) => setTimeout(r, 0));

        expect(scenesPanelToRuleFormValues).toHaveBeenCalledWith(panel);
        expect(locationService.push).not.toHaveBeenCalled();
        expect(showModalSpy).toHaveBeenCalledTimes(1);
        const drawer = showModalSpy.mock.calls[0][0];
        expect(drawer).toBeInstanceOf(NewAlertRuleDrawer);
        expect((drawer as NewAlertRuleDrawer).state.prefill).toEqual(mockFormValues);
      });

      it('should show error notification and not open the drawer when no alerting-capable query is found', async () => {
        const { menu, scene } = await buildTestScene({});

        config.unifiedAlertingEnabled = true;
        grantUserPermissions([AccessControlAction.AlertingRuleRead, AccessControlAction.AlertingRuleUpdate]);

        jest.mocked(scenesPanelToRuleFormValues).mockResolvedValue(undefined);
        const showModalSpy = jest.spyOn(scene, 'showModal');

        menu.activate();
        await new Promise((r) => setTimeout(r, 1));

        const moreMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu;
        const alertMenuItem = moreMenu?.find((i) => i.text === 'New alert rule')?.onClick;

        await alertMenuItem?.({} as React.MouseEvent);
        await new Promise((r) => setTimeout(r, 0));

        expect(showModalSpy).not.toHaveBeenCalled();
        expect(storeModule.dispatch).toHaveBeenCalled();
      });

      it('should show error notification and not open the drawer on failure', async () => {
        const { menu, panel, scene } = await buildTestScene({});
        const mockError = new Error('Test error');
        jest.mocked(scenesPanelToRuleFormValues).mockRejectedValue(mockError);
        const showModalSpy = jest.spyOn(scene, 'showModal');

        menu.activate();
        await new Promise((r) => setTimeout(r, 1));

        const moreMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu;
        const alertMenuItem = moreMenu?.find((i) => i.text === 'New alert rule')?.onClick;
        expect(alertMenuItem).toBeDefined();

        await alertMenuItem?.({} as React.MouseEvent);

        await new Promise((r) => setTimeout(r, 0));

        expect(scenesPanelToRuleFormValues).toHaveBeenCalledWith(panel);
        expect(showModalSpy).not.toHaveBeenCalled();
      });
    });

    describe('when createAlertRuleFromPanel is disabled', () => {
      testWithFeatureToggles({ disable: ['createAlertRuleFromPanel'] });

      it('should navigate to /alerting/new and not open the drawer', async () => {
        const { menu, scene } = await buildTestScene({});
        const mockFormValues: Partial<RuleFormValues> = { name: 'someValue' };

        config.unifiedAlertingEnabled = true;
        grantUserPermissions([AccessControlAction.AlertingRuleRead, AccessControlAction.AlertingRuleUpdate]);

        jest.mocked(scenesPanelToRuleFormValues).mockResolvedValue(mockFormValues);
        const showModalSpy = jest.spyOn(scene, 'showModal');

        menu.activate();
        await new Promise((r) => setTimeout(r, 1));

        const moreMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu;
        const alertMenuItem = moreMenu?.find((i) => i.text === 'New alert rule')?.onClick;

        await alertMenuItem?.({} as React.MouseEvent);
        await new Promise((r) => setTimeout(r, 0));

        expect(showModalSpy).not.toHaveBeenCalled();
        expect(locationService.push).toHaveBeenCalledTimes(1);
        expect(locationService.push).toHaveBeenCalledWith(expect.stringContaining('/alerting/new'));
      });
    });

    it('should render "New alert rule" menu item when user has permissions to read and update alerts', async () => {
      const { menu } = await buildTestScene({});
      config.unifiedAlertingEnabled = true;
      grantUserPermissions([AccessControlAction.AlertingRuleRead, AccessControlAction.AlertingRuleUpdate]);

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      const moreMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu;
      expect(moreMenu?.find((i) => i.text === 'New alert rule')).toBeDefined();
    });

    it('should not contain "New alert rule" menu item when user does not have permissions to read and update alerts', async () => {
      const { menu } = await buildTestScene({});
      config.unifiedAlertingEnabled = true;
      grantUserPermissions([AccessControlAction.AlertingRuleRead]);

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      const moreMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu;
      expect(moreMenu?.find((i) => i.text === 'New alert rule')).toBeUndefined();
    });

    it('should not contain "New alert rule" menu item when unifiedAlertingEnabled is false', async () => {
      const { menu } = await buildTestScene({});
      config.unifiedAlertingEnabled = false;

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      const moreMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu;
      expect(moreMenu?.find((i) => i.text === 'New alert rule')).toBeUndefined();
    });

    it('should not contain "New alert rule" menu item when user does not have permissions to read and update alerts', async () => {
      const { menu } = await buildTestScene({});
      config.unifiedAlertingEnabled = true;
      grantUserPermissions([AccessControlAction.AlertingRuleRead]);

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      const moreMenu = menu.state.items?.find((i) => i.text === 'More...')?.subMenu;
      const alertMenuItem = moreMenu?.find((i) => i.text === 'New alert rule')?.onClick;
      expect(alertMenuItem).toBeUndefined();
    });

    afterEach(() => {
      jest.restoreAllMocks();
    });
  });

  describe('Panel styles menu', () => {
    let deactivatePanel: (() => void) | undefined;
    let deactivateSidebar: (() => void) | undefined;
    afterEach(() => {
      deactivateSidebar?.();
      deactivateSidebar = undefined;
      deactivatePanel?.();
      deactivatePanel = undefined;
    });
    async function buildTimeseriesTestScene(isEditing = true) {
      const menu = new VizPanelMenu({ $behaviors: [panelMenuBehavior] });
      const panel = new VizPanel({
        title: 'Timeseries Panel',
        pluginId: 'timeseries',
        key: 'panel-ts',
        menu,
      });

      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      const dashboard = new DashboardScene({
        title: 'My dashboard',
        uid: 'dash-1',
        meta: { canEdit: true },
        isEditing,
        body: DefaultGridLayoutManager.fromVizPanels([panel]),
      });

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      return { menu, panel, dashboard };
    }

    afterEach(() => {
      store.delete(LS_STYLES_COPY_KEY);
    });

    it('should call analytics when copy styles is clicked', async () => {
      const spy = jest.spyOn(DashboardInteractions, 'panelStylesMenuClicked');
      const { menu } = await buildTimeseriesTestScene();

      const copyItem = menu.state.items?.find((i) => i.text === 'Styles')?.subMenu?.[0];
      copyItem?.onClick?.({} as never);

      expect(spy).toHaveBeenCalledWith('copy', 'timeseries', expect.any(Number));
    });

    it('should call analytics when paste styles is clicked', async () => {
      store.set(LS_STYLES_COPY_KEY, JSON.stringify({ panelType: 'timeseries', styles: {} }));
      const spy = jest.spyOn(DashboardInteractions, 'panelStylesMenuClicked');
      const { menu } = await buildTimeseriesTestScene();

      const pasteItem = menu.state.items
        ?.find((i) => i.text === 'Styles')
        ?.subMenu?.find((i) => i.text === 'Paste styles');
      pasteItem?.onClick?.({} as never);

      expect(spy).toHaveBeenCalledWith('paste', 'timeseries', expect.any(Number));
    });

    it('should record pasting styles in the undo history', async () => {
      setPluginImportUtils({
        getPanelPluginFromCache: () => getPanelPlugin({ id: 'timeseries' }),
        importPanelPlugin: async () => getPanelPlugin({ id: 'timeseries' }),
      });
      store.set(
        LS_STYLES_COPY_KEY,
        JSON.stringify({ panelType: 'timeseries', styles: { options: { legend: { showLegend: false } } } })
      );
      const { menu, dashboard, panel } = await buildTimeseriesTestScene();
      deactivatePanel = panel.activate();
      await new Promise((resolve) => setTimeout(resolve, 1));
      deactivateSidebar = dashboard.state.sidebar.activate();

      const pasteItem = menu.state.items
        ?.find((i) => i.text === 'Styles')
        ?.subMenu?.find((i) => i.text === 'Paste styles');
      pasteItem?.onClick?.({} as never);

      expect(panel.state.options).toMatchObject({ legend: { showLegend: false } });
      expect(dashboard.state.sidebar.state.undoStack).toHaveLength(1);
    });

    it('should not show styles menu for unsupported panel types', async () => {
      const { menu } = await buildTestScene({});

      expect(menu.state.items?.find((i) => i.text === 'Styles')).toBeUndefined();
    });

    it('should show styles menu when in edit mode', async () => {
      const { menu } = await buildTimeseriesTestScene();

      expect(menu.state.items?.find((i) => i.text === 'Styles')).toBeDefined();
    });

    it('should not show styles menu when not in edit mode', async () => {
      const { menu } = await buildTimeseriesTestScene(false);

      expect(menu.state.items?.find((i) => i.text === 'Styles')).toBeUndefined();
    });

    it.each([
      'trend',
      'candlestick',
      'stat',
      'gauge',
      'bargauge',
      'barchart',
      'piechart',
      'histogram',
      'heatmap',
      'state-timeline',
      'status-history',
      'xychart',
    ])('should show styles menu for %s panel', async (pluginId) => {
      const menu = new VizPanelMenu({ $behaviors: [panelMenuBehavior] });
      const panel = new VizPanel({ title: `${pluginId} Panel`, pluginId, key: `panel-${pluginId}`, menu });
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      new DashboardScene({
        title: 'My dashboard',
        uid: 'dash-1',
        meta: { canEdit: true },
        isEditing: true,
        body: DefaultGridLayoutManager.fromVizPanels([panel]),
      });

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.find((i) => i.text === 'Styles')).toBeDefined();
    });

    it.each([
      'trend',
      'candlestick',
      'stat',
      'gauge',
      'bargauge',
      'barchart',
      'piechart',
      'histogram',
      'heatmap',
      'state-timeline',
      'status-history',
      'xychart',
    ])('should show paste option for %s panel when matching styles are copied', async (pluginId) => {
      store.set(LS_STYLES_COPY_KEY, JSON.stringify({ panelType: pluginId, styles: {} }));

      const menu = new VizPanelMenu({ $behaviors: [panelMenuBehavior] });
      const panel = new VizPanel({ title: `${pluginId} Panel`, pluginId, key: `panel-${pluginId}`, menu });
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      new DashboardScene({
        title: 'My dashboard',
        uid: 'dash-1',
        meta: { canEdit: true },
        isEditing: true,
        body: DefaultGridLayoutManager.fromVizPanels([panel]),
      });

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      const stylesMenu = menu.state.items?.find((i) => i.text === 'Styles')?.subMenu;
      expect(stylesMenu).toHaveLength(2);
      expect(stylesMenu?.[1].text).toBe('Paste styles');
    });

    it.each([
      'trend',
      'candlestick',
      'stat',
      'gauge',
      'bargauge',
      'barchart',
      'piechart',
      'histogram',
      'heatmap',
      'state-timeline',
      'status-history',
      'xychart',
    ])('should not show paste option for %s panel when timeseries styles are copied', async (pluginId) => {
      store.set(LS_STYLES_COPY_KEY, JSON.stringify({ panelType: 'timeseries', styles: {} }));

      const menu = new VizPanelMenu({ $behaviors: [panelMenuBehavior] });
      const panel = new VizPanel({ title: `${pluginId} Panel`, pluginId, key: `panel-${pluginId}`, menu });
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      new DashboardScene({
        title: 'My dashboard',
        uid: 'dash-1',
        meta: { canEdit: true },
        isEditing: true,
        body: DefaultGridLayoutManager.fromVizPanels([panel]),
      });

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      const stylesMenu = menu.state.items?.find((i) => i.text === 'Styles')?.subMenu;
      expect(stylesMenu).toHaveLength(1);
      expect(stylesMenu?.[0].text).toBe('Copy styles');
    });
  });

  describe('choose notebook', () => {
    afterEach(() => {
      setTestFlags({});
      mocks.contextSrv.hasPermission.mockReset();
      jest.mocked(getRecentNotebook).mockReset();
      jest.mocked(hasPanelAnnotations).mockReset();
      jest.mocked(buildPanelAnnotationsFromDashboard).mockReset();
    });

    async function itemsWith({ notebooks, permission }: { notebooks: boolean; permission: boolean }) {
      setTestFlags({ ...panelActionsPopoverOff, [FlagKeys.DashboardNotebooks]: notebooks });
      mocks.contextSrv.hasPermission.mockReturnValue(permission);

      const { menu, panel } = await buildTestScene({});
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      return menu.state.items ?? [];
    }

    it('is hidden when notebooks are disabled', async () => {
      const items = await itemsWith({ notebooks: false, permission: true });

      expect(items.find((item) => item.text === 'Add to notebook')).toBeUndefined();
    });

    it('is hidden without permission to write or create', async () => {
      const items = await itemsWith({ notebooks: true, permission: false });

      expect(items.find((item) => item.text === 'Add to notebook')).toBeUndefined();
    });

    // Adding a panel to a notebook writes to the notebook, so it must not be gated on dashboard
    // edit mode the way Remove is.
    it('is offered while reading the dashboard, not only while editing it', async () => {
      const items = await itemsWith({ notebooks: true, permission: true });

      expect(items.find((item) => item.text === 'Add to notebook')).toEqual(
        expect.objectContaining({ iconClassName: 'gf-notebook' })
      );
      expect(items.find((item) => item.text === 'Remove')).toBeUndefined();
    });

    it('offers a named one-click add only while a writable destination is recent', async () => {
      jest.mocked(getRecentNotebook).mockReturnValue({ uid: 'nb1', title: 'Investigation', at: 100 });
      const items = await itemsWith({ notebooks: true, permission: true });

      expect(items.find((item) => item.text === 'Add to “Investigation”')).toEqual(
        expect.objectContaining({ iconClassName: 'gf-notebook' })
      );
      expect(items.find((item) => item.text === 'Add to notebook')).toBeDefined();

      jest.mocked(getRecentNotebook).mockReturnValue(undefined);
      const withoutRecent = await itemsWith({ notebooks: true, permission: true });
      expect(withoutRecent.find((item) => item.text === 'Add to “Investigation”')).toBeUndefined();
    });

    it('does not offer quick add to someone who can create but not write notebooks', async () => {
      jest.mocked(getRecentNotebook).mockReturnValue({ uid: 'nb1', title: 'Investigation', at: 100 });
      setTestFlags({ [FlagKeys.DashboardNotebooks]: true });
      mocks.contextSrv.hasPermission.mockImplementation(
        (permission) => permission === AccessControlAction.NotebooksCreate
      );

      const { menu } = await buildTestScene({});
      menu.activate();
      await new Promise((resolve) => setTimeout(resolve, 1));

      expect(menu.state.items?.find((item) => item.text === 'Add to new notebook')).toBeDefined();
      expect(menu.state.items?.find((item) => item.text === 'Add to “Investigation”')).toBeUndefined();
    });

    it('routes the quick-add action to the shared notebook writer', async () => {
      jest.mocked(getRecentNotebook).mockReturnValue({ uid: 'nb1', title: 'Investigation', at: 100 });
      setTestFlags({ [FlagKeys.DashboardNotebooks]: true });
      mocks.contextSrv.hasPermission.mockReturnValue(true);

      const { scene, menu, panel } = await buildTestScene({});
      menu.activate();
      await new Promise((resolve) => setTimeout(resolve, 1));
      await menu.state.items?.find((item) => item.text === 'Add to “Investigation”')?.onClick?.({} as never);

      expect(quickAddPanelToNotebook).toHaveBeenCalledWith(
        expect.any(Function),
        'dashboard_panel',
        false,
        expect.any(Function),
        `${scene.state.uid}:${panel.getPathId()}`,
        { uid: 'nb1', title: 'Investigation', at: 100 }
      );
    });

    it.each([
      { name: 'relative', from: 'now-5m', to: 'now', locked: false },
      { name: 'absolute', from: '2026-10-05T08:00:00.000Z', to: '2026-10-05T09:30:00.000Z', locked: true },
    ])('captures a $name dashboard range only when it should lock', async ({ from, to, locked }) => {
      jest.mocked(getRecentNotebook).mockReturnValue({ uid: 'nb1', title: 'Investigation', at: 100 });
      jest.mocked(buildPanelElementFromDashboard).mockResolvedValue(defaultPanelKind());
      setTestFlags({ [FlagKeys.DashboardNotebooks]: true });
      mocks.contextSrv.hasPermission.mockReturnValue(true);

      const { menu } = await buildTestScene({ timeRange: { from, to } });
      menu.activate();
      await new Promise((resolve) => setTimeout(resolve, 1));
      await menu.state.items?.find((item) => item.text === 'Add to “Investigation”')?.onClick?.({} as never);

      const buildPanel = jest.mocked(quickAddPanelToNotebook).mock.calls.at(-1)?.[0];
      expect(buildPanel).toBeDefined();
      const built = await buildPanel!();
      expect(built.kind).toBe('Panel');
      if (built.kind === 'Panel') {
        expect(built.spec.data.spec.queryOptions.timeFrom).toBe(locked ? from : undefined);
        expect(built.spec.data.spec.queryOptions.timeTo).toBe(locked ? to : undefined);
      }
    });

    it.each([true, false])('captures dashboard annotations only with the flag enabled (%s)', async (enabled) => {
      const annotation = freezeAnnotation({ name: 'Deploys', iconColor: 'red', hide: false }, []);
      jest.mocked(getRecentNotebook).mockReturnValue({ uid: 'nb1', title: 'Investigation', at: 100 });
      jest.mocked(buildPanelElementFromDashboard).mockResolvedValue(defaultPanelKind());
      jest.mocked(hasPanelAnnotations).mockReturnValue(true);
      jest.mocked(buildPanelAnnotationsFromDashboard).mockReturnValue([annotation]);
      setTestFlags({ [FlagKeys.DashboardNotebooks]: true, [FlagKeys.DashboardNotebookAnnotations]: enabled });
      mocks.contextSrv.hasPermission.mockReturnValue(true);

      const { menu } = await buildTestScene({});
      menu.activate();
      await waitFor(() => {
        expect(menu.state.items?.find((item) => item.text === 'Add to “Investigation”')?.onClick).toEqual(
          expect.any(Function)
        );
      });
      await menu.state.items?.find((item) => item.text === 'Add to “Investigation”')?.onClick?.({} as never);

      const call = jest.mocked(quickAddPanelToNotebook).mock.lastCall;
      expect(call).toEqual([
        expect.any(Function),
        'dashboard_panel',
        false,
        expect.any(Function),
        expect.any(String),
        { uid: 'nb1', title: 'Investigation', at: 100 },
      ]);
      const [buildPanel] = call!;
      const built = await buildPanel();
      expect(built.kind).toBe('Panel');
      if (built.kind === 'Panel') {
        expect(built.spec.annotations).toEqual(enabled ? [annotation] : undefined);
      }
    });

    it('sits in its own section immediately above Remove while editing', async () => {
      setTestFlags({ ...panelActionsPopoverOff, [FlagKeys.DashboardNotebooks]: true });
      mocks.contextSrv.hasPermission.mockReturnValue(true);

      const { scene, menu, panel } = await buildTestScene({});
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });
      scene.setState({ isEditing: true });

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      const texts = (menu.state.items ?? []).map((item) => (item.type === 'divider' ? '---' : item.text));
      expect(texts.slice(-4)).toEqual(['---', 'Add to notebook', '---', 'Remove']);
    });
  });

  describe('Copy, blocked on mobile', () => {
    afterEach(() => {
      setTestFlags({});
    });

    it('offers Copy in the More... submenu outside edit mode when not blocked on mobile', async () => {
      const { menu, panel } = await buildTestScene({});
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      const moreMenu = menu.state.items?.find((item) => item.text === 'More...');
      expect(moreMenu?.subMenu?.find((item) => item.text === 'Copy')).toEqual(
        expect.objectContaining({ shortcut: 'p c' })
      );
    });

    it('drops Copy from the More... submenu when blocked on mobile', async () => {
      setTestFlags(panelActionsPopoverOff);
      setMobileViewport();
      const { menu, panel } = await buildTestScene({});
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      const moreMenu = menu.state.items?.find((item) => item.text === 'More...');
      expect(moreMenu?.subMenu?.find((item) => item.text === 'Copy')).toBeUndefined();
    });
  });

  describe('Edit, blocked on mobile', () => {
    afterEach(() => {
      setTestFlags({});
    });

    it('offers Edit when not blocked on mobile', async () => {
      const { scene, menu, panel } = await buildTestScene({});
      scene.setState({ editable: true });
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.find((item) => item.text === 'Edit')).toBeDefined();
    });

    it('drops Edit from the menu when blocked on mobile', async () => {
      setTestFlags(panelActionsPopoverOff);
      setMobileViewport();
      const { scene, menu, panel } = await buildTestScene({});
      scene.setState({ editable: true });
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.find((item) => item.text === 'Edit')).toBeUndefined();
    });

    it('still offers Edit for a session already in full editing', async () => {
      setTestFlags(panelActionsPopoverOff);
      setMobileViewport();
      const { scene, menu, panel } = await buildTestScene({});
      scene.setState({ editable: true, isEditing: true });
      panel.getPlugin = () => getPanelPlugin({ skipDataQuery: false });

      menu.activate();
      await new Promise((r) => setTimeout(r, 1));

      expect(menu.state.items?.find((item) => item.text === 'Edit')).toBeDefined();
    });
  });
});

interface SceneOptions {
  isEmbedded?: boolean;
  timeRange?: { from: string; to: string };
}

function composerSession(state: Pick<ComposerSession, 'assistantWorking'>): ComposerSession {
  return { ...state, subscribe: () => () => {} } as unknown as ComposerSession;
}

async function buildTestScene(options: SceneOptions) {
  const menu = new VizPanelMenu({
    $behaviors: [panelMenuBehavior],
  });

  const panel = new VizPanel({
    title: 'Panel A',
    pluginId: 'table',
    key: 'panel-12',
    menu,
    titleItems: [new VizPanelLinks({ menu: new VizPanelLinksMenu({}) })],
    $variables: new SceneVariableSet({
      variables: [new LocalValueVariable({ name: 'a', value: 'a', text: 'a' })],
    }),
    $data: new SceneQueryRunner({
      datasource: { uid: 'my-uid' },
      queries: [{ query: 'QueryA', refId: 'A' }],
    }),
  });

  const scene = new DashboardScene({
    title: 'My dashboard',
    uid: 'dash-1',
    tags: ['database', 'panel'],
    $timeRange: new SceneTimeRange({
      from: options.timeRange?.from ?? 'now-5m',
      to: options.timeRange?.to ?? 'now',
      timeZone: 'Africa/Abidjan',
    }),
    meta: {
      canEdit: true,
      isEmbedded: options.isEmbedded ?? false,
    },
    body: DefaultGridLayoutManager.fromVizPanels([panel]),
  });

  await new Promise((r) => setTimeout(r, 1));

  return { scene, panel, menu };
}
