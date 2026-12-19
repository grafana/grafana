import { act, screen, waitFor, within } from '@testing-library/react';
import { makeDataSourceSettings } from 'test/helpers/makeDataSourceSettings';
import {
  type DataSourceFallbackWatcher,
  seedDataSources,
  watchDataSourceFallbacks,
} from 'test/helpers/seedDataSources';
import { MockDataSourceApi } from 'test/mocks/datasource_srv';
import { render, userEvent } from 'test/test-utils';

import { getPanelPlugin } from '@grafana/data/test';
import { selectors } from '@grafana/e2e-selectors';
import { setPluginImportUtils, setPluginLinksHook } from '@grafana/runtime';
import { SceneGridLayout, SceneTimeRange, VizPanel } from '@grafana/scenes';

import { DashboardAnnotationsDataLayer } from '../DashboardAnnotationsDataLayer';
import { DashboardDataLayerSet } from '../DashboardDataLayerSet';
import { DashboardLayoutOrchestrator } from '../DashboardLayoutOrchestrator';
import { DashboardScene } from '../DashboardScene';
import { AutoGridItem } from '../layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from '../layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from '../layout-auto-grid/AutoGridLayoutManager';
import { DashboardGridItem } from '../layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from '../layout-default/DefaultGridLayoutManager';
import { RowItem } from '../layout-rows/RowItem';
import { RowsLayoutManager } from '../layout-rows/RowsLayoutManager';

import { TabItem } from './TabItem';
import { TabsLayoutManager } from './TabsLayoutManager';

beforeEach(() => {
  const settings = makeDataSourceSettings('default-ds', 'Default', 'default-ds-type', { isDefault: true });
  seedDataSources([{ settings, api: new MockDataSourceApi(settings) }], { legacySrv: 'mock' });
});

setPluginLinksHook(() => ({ links: [], isLoading: false }));
setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(getPanelPlugin({ id: 'text' }, ({ title }) => <div>{title}</div>)),
  getPanelPluginFromCache: () => undefined,
});

async function renderTab({
  title = 'Overview',
  key = 'tab-1',
  $data,
}: {
  title?: string;
  key?: string;
  $data?: DashboardDataLayerSet;
} = {}) {
  const tab = new TabItem({
    key,
    title,
    layout: AutoGridLayoutManager.createEmpty(),
    $data,
  });
  const tabsLayout = new TabsLayoutManager({ key: 'tabs-layout', tabs: [tab] });
  const scene = new DashboardScene({
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
    body: tabsLayout,
  });
  await act(async () => {
    render(<scene.Component model={scene} />);
  });
  return { tab, tabsLayout };
}

let dataSourceFallbacks: DataSourceFallbackWatcher;

beforeEach(() => {
  dataSourceFallbacks = watchDataSourceFallbacks();
});

afterEach(() => {
  dataSourceFallbacks.expectNoFallbacks(['instance', 'settings', 'list']);
});

describe('TabItemRenderer', () => {
  it('stamps data-dashboard-element-key and data-dashboard-element-type on the tab', async () => {
    await renderTab({ key: 'tab-1', title: 'Overview' });

    const tabEl = document.querySelector('[data-dashboard-element-key="tab-1"]');
    expect(tabEl).toBeInTheDocument();
    expect(tabEl).toHaveAttribute('data-dashboard-element-type', 'tab');
  });

  it('stamps the element key for a second tab', async () => {
    await renderTab({ key: 'tab-abc', title: 'Performance' });

    const tabEl = document.querySelector('[data-dashboard-element-key="tab-abc"]');
    expect(tabEl).toBeInTheDocument();
    expect(tabEl).toHaveAttribute('data-dashboard-element-type', 'tab');
  });

  it('renders the tab title in the accessible label', async () => {
    await renderTab({ title: 'Overview' });

    expect(screen.getByRole('tab', { name: /Overview/i })).toBeInTheDocument();
  });

  it('renders a tab annotation control on the tab', async () => {
    await renderTab({
      $data: new DashboardDataLayerSet({
        annotationLayers: [
          new DashboardAnnotationsDataLayer({
            name: 'Deploys',
            isEnabled: true,
            isHidden: false,
            query: { name: 'Deploys', enable: true, iconColor: 'red' },
          }),
        ],
      }),
    });

    expect(screen.getByText('Deploys')).toBeInTheDocument();
  });

  it.each([
    {
      name: 'auto grid',
      createRowLayout: (panelKey: string, title: string) =>
        new AutoGridLayoutManager({
          layout: new AutoGridLayout({
            children: [new AutoGridItem({ body: new VizPanel({ pluginId: 'text', key: panelKey, title }) })],
          }),
        }),
    },
    {
      name: 'custom grid',
      createRowLayout: (panelKey: string, title: string) =>
        new DefaultGridLayoutManager({
          grid: new SceneGridLayout({
            children: [
              new DashboardGridItem({
                x: 0,
                y: 0,
                width: 12,
                height: 8,
                body: new VizPanel({ pluginId: 'text', key: panelKey, title }),
              }),
            ],
          }),
        }),
    },
  ])('redraws the tab as a single $name when ungrouping rows after entering edit mode', async ({ createRowLayout }) => {
    const user = userEvent.setup();
    const row1 = new RowItem({ key: 'row-1', title: 'R1', layout: createRowLayout('panel-1', 'Panel 1') });
    const row2 = new RowItem({ key: 'row-2', title: 'R2', layout: createRowLayout('panel-2', 'Panel 2') });
    const tab1 = new TabItem({
      key: 'tab-1',
      title: 'T1',
      layout: new RowsLayoutManager({ rows: [row1, row2] }),
    });
    const tab2 = new TabItem({
      key: 'tab-2',
      title: 'T2',
      layout: AutoGridLayoutManager.createEmpty(),
    });
    const scene = new DashboardScene({
      $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
      body: new TabsLayoutManager({ key: 'tabs-layout', tabs: [tab1, tab2] }),
      layoutOrchestrator: new DashboardLayoutOrchestrator(),
      // Start dirty so the synchronous test change tracker does not mask a dropped tab subscription
      // by re-rendering the parent TabsLayoutManagerRenderer on isDirty: false -> true.
      isDirty: true,
      preload: true,
      meta: { canEdit: true },
    });

    await act(async () => {
      render(<scene.Component model={scene} />);
    });

    expect(screen.getByTestId(selectors.components.DashboardRow.wrapper('R1'))).toBeInTheDocument();
    expect(screen.getByTestId(selectors.components.DashboardRow.wrapper('R2'))).toBeInTheDocument();

    await act(async () => {
      scene.onEnterEditMode();
    });

    // Wait for @hello-pangea/dnd to finish loading and swap DragDropContext
    const ungroupButton = await screen.findByTestId(selectors.components.CanvasGridAddActions.ungroupRows);
    await waitFor(() => {
      expect(document.querySelector('[data-rfd-droppable-id="tabs-layout"]')).toBeInTheDocument();
    });

    await user.click(ungroupButton);

    await waitFor(() => {
      const tabGrid = screen.getByTestId(selectors.components.LayoutContainer('tab T1'));
      expect(within(tabGrid).getByTestId(selectors.components.Panels.Panel.title('Panel 1'))).toBeInTheDocument();
      expect(within(tabGrid).getByTestId(selectors.components.Panels.Panel.title('Panel 2'))).toBeInTheDocument();
      expect(within(tabGrid).getByTestId(selectors.components.CanvasGridAddActions.addPanel)).toBeInTheDocument();
      expect(screen.queryByTestId(selectors.components.DashboardRow.wrapper('R1'))).not.toBeInTheDocument();
    });

    expect(screen.queryByTestId(selectors.components.CanvasGridAddActions.addRow)).not.toBeInTheDocument();
    expect(screen.queryByTestId(selectors.components.CanvasGridAddActions.ungroupRows)).not.toBeInTheDocument();
  });
});
