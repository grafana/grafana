import { act, render, screen } from '@testing-library/react';
import { of } from 'rxjs';
import { makeDataSourceSettings } from 'test/helpers/makeDataSourceSettings';
import {
  type DataSourceFallbackWatcher,
  seedDataSources,
  watchDataSourceFallbacks,
} from 'test/helpers/seedDataSources';
import { MockDataSourceApi } from 'test/mocks/datasource_srv';

import {
  FieldType,
  getDefaultTimeRange,
  LoadingState,
  type PanelData,
  PanelPlugin,
  PluginType,
  standardTransformersRegistry,
  toDataFrame,
} from '@grafana/data';
import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils, setRunRequest } from '@grafana/runtime';
import {
  SceneCanvasText,
  SceneDataTransformer,
  type SceneGridLayout,
  SceneQueryRunner,
  VizPanel,
} from '@grafana/scenes';
import { getLibraryPanel } from 'app/features/library-panels/state/api';
import { getStandardTransformers } from 'app/features/transformers/standardTransformers';

import { DashboardScene } from '../scene/DashboardScene';
import { LibraryPanelBehavior } from '../scene/LibraryPanelBehavior';
import { VizPanelLinks, VizPanelLinksMenu } from '../scene/PanelLinks';
import { AutoGridItem } from '../scene/layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from '../scene/layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from '../scene/layout-auto-grid/AutoGridLayoutManager';
import { type DashboardGridItem } from '../scene/layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from '../scene/layout-default/DefaultGridLayoutManager';
import { vizPanelToPanel } from '../serialization/transformSceneToSaveModel';
import { findVizPanelByKey } from '../utils/findVizPanel';
import { useIsMobileEditDeprecated } from '../utils/mobileEditDeprecation';
import { activateFullSceneTree } from '../utils/test-utils';

import { InspectJsonTab } from './InspectJsonTab';

jest.mock('app/features/library-panels/state/api', () =>
  jest
    .requireActual('test/helpers/partialMock')
    .partialMock(jest.requireActual('app/features/library-panels/state/api'), {
      getLibraryPanel: jest.fn(),
    })
);

beforeEach(() => {
  jest
    .mocked(getLibraryPanel)
    .mockReset()
    .mockImplementation(jest.requireActual('app/features/library-panels/state/api').getLibraryPanel);
});

standardTransformersRegistry.setInit(getStandardTransformers);
const panelPlugin: PanelPlugin = new PanelPlugin(() => null);
panelPlugin.meta = {
  id: 'table',
  name: 'Table',
  sort: 1,
  type: PluginType.panel,
  info: {
    author: {
      name: 'name',
    },
    description: '',
    links: [],
    logos: {
      large: '',
      small: '',
    },
    screenshots: [],
    updated: '',
    version: '1.0.',
  },
  module: '',
  baseUrl: '',
};

setPluginImportUtils({
  importPanelPlugin: (id: string) => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: (id: string) => panelPlugin,
});

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  setPluginExtensionGetter: jest.fn(),
  getPluginLinkExtensions: jest.fn(() => ({
    extensions: [],
  })),
  config: {
    ...jest.requireActual('@grafana/runtime').config,
    defaultDatasource: 'ds1',
    datasources: {
      ds1: {
        name: 'ds-uid',
        meta: {
          id: 'grafana',
        },
      },
    },
  },
}));

jest.mock('../utils/mobileEditDeprecation', () => ({
  ...jest.requireActual('../utils/mobileEditDeprecation'),
  useIsMobileEditDeprecated: jest.fn(() => false),
}));

const runRequestMock = jest.fn().mockReturnValue(
  of<PanelData>({
    state: LoadingState.Done,
    timeRange: getDefaultTimeRange(),
    series: [
      toDataFrame({
        fields: [{ name: 'value', type: FieldType.number, values: [1, 2, 3] }],
      }),
    ],
    request: {
      app: 'dashboard',
      requestId: 'request-id',
      dashboardUID: 'asd',
      interval: '1s',
      panelId: 1,
      range: getDefaultTimeRange(),
      targets: [],
      timezone: 'utc',
      intervalMs: 1000,
      startTime: 1,
      scopedVars: {
        __sceneObject: { value: new SceneCanvasText({ text: 'asd' }) },
      },
    },
  })
);

setRunRequest(runRequestMock);

beforeEach(() => {
  const settings = makeDataSourceSettings('abcdef', 'abcdef', 'abcdef-type', { isDefault: true });
  seedDataSources([{ settings, api: new MockDataSourceApi(settings) }], { legacySrv: 'mock' });
});

let dataSourceFallbacks: DataSourceFallbackWatcher;

beforeEach(() => {
  dataSourceFallbacks = watchDataSourceFallbacks();
});

afterEach(() => {
  dataSourceFallbacks.expectNoFallbacks(['instance', 'settings', 'list']);
});

describe('InspectJsonTab', () => {
  it('Can show panel json', async () => {
    const { tab } = await buildTestScene();

    const obj = JSON.parse(tab.state.jsonText);
    expect(obj.gridPos).toEqual({ x: 0, y: 0, w: 8, h: 10 });
    expect(tab.isEditable()).toBe(true);
  });

  it('Can show panel json for library panels', async () => {
    const { tab } = await buildTestSceneWithLibraryPanel();

    const obj = JSON.parse(tab.state.jsonText);
    expect(obj.gridPos).toEqual({ x: 0, y: 0, w: 8, h: 10 });
    expect(obj.type).toEqual('table');
    expect(tab.isEditable()).toBe(false);
  });

  it('Can show panel json for a library panel in a V2 default grid', async () => {
    const { tab } = await buildTestSceneWithLibraryPanel('v2');

    const obj = JSON.parse(tab.state.jsonText);
    expect(obj.kind).toBe('LibraryPanel');
    expect(obj.spec.libraryPanel).toEqual({ uid: '111', name: 'LibraryPanel A' });
  });

  it('Can show panel json for a library panel laid out by the V2 auto grid', async () => {
    const { tab } = await buildTestSceneWithLibraryPanel('v2', 'auto');

    // In the V2 auto grid a library panel sits in an AutoGridItem, but the legacy representation needs a
    // DashboardGridItem parent, so building the JSON threw instead of showing the panel.
    const obj = JSON.parse(tab.state.jsonText);
    expect(obj.kind).toBe('LibraryPanel');
    expect(obj.spec.libraryPanel).toEqual({ uid: '111', name: 'LibraryPanel A' });
    expect(tab.isEditable()).toBe(false);
  });

  it('Can show panel data with field config', async () => {
    const { tab } = await buildTestScene();
    tab.onChangeSource({ value: 'panel-data' });
    expect(tab.isEditable()).toBe(false);

    const obj = JSON.parse(tab.state.jsonText);
    expect(obj.series.length).toBe(1);
    expect(obj.state).toBe(LoadingState.Done);

    // verify scopedVars __sceneObject is filtered out
    expect(obj.request.scopedVars.__sceneObject).toEqual('Filtered out in JSON serialization');
  });

  it('shows an error when panel data cannot apply the field config', async () => {
    const { tab, panel } = await buildTestScene();
    jest.spyOn(panel, 'applyFieldConfig').mockImplementation(() => {
      throw new Error('bad override');
    });

    render(<tab.Component model={tab} />);
    act(() => tab.onChangeSource({ value: 'panel-data' }));

    expect(tab.state.source).toBe('panel-data');
    expect(tab.state.jsonText).toBe('');
    expect(screen.getByText('This source could not be shown')).toBeInTheDocument();
    expect(screen.getByText('bad override')).toBeInTheDocument();

    act(() => tab.onChangeSource({ value: 'panel-json' }));

    expect(screen.queryByText('This source could not be shown')).not.toBeInTheDocument();
    expect(JSON.parse(tab.state.jsonText).title).toBe('Panel A');
  });

  it('Can show raw data frames', async () => {
    const { tab } = await buildTestScene();
    tab.onChangeSource({ value: 'data-frames' });

    const obj = JSON.parse(tab.state.jsonText);
    expect(Array.isArray(obj)).toBe(true);
    expect(obj[0].schema.fields.length).toBe(1);
    expect(tab.isEditable()).toBe(false);
  });

  it('Can update model', async () => {
    const { tab, panel, scene } = await buildTestScene();

    tab.onJsonTextChange(`{
      "id": 12,
      "type": "table",
      "title": "New title",
      "gridPos": {
        "x": 1,
        "y": 2,
        "w": 3,
        "h": 4
      },
      "options": {},
      "fieldConfig": {},
      "transformations": [],
      "transparent": false
    }`);

    tab.onApplyChange();

    const panel2 = findVizPanelByKey(scene, panel.state.key)!;
    expect(panel2.state.title).toBe('New title');
    expect((panel2.parent as DashboardGridItem).state.width!).toBe(3);

    expect(tab.state.onClose).toHaveBeenCalled();
  });

  it('does not update the panel when entering edit mode is blocked', async () => {
    const { tab, panel, scene } = await buildTestScene();
    jest.spyOn(scene, 'onEnterEditMode').mockReturnValue(false);
    scene.setState({ isEditing: false });

    tab.onJsonTextChange(`{
      "id": 12,
      "type": "table",
      "title": "New title",
      "gridPos": { "x": 1, "y": 2, "w": 3, "h": 4 },
      "options": {},
      "fieldConfig": {},
      "transformations": [],
      "transparent": false
    }`);

    tab.onApplyChange();

    expect(findVizPanelByKey(scene, panel.state.key)!.state.title).not.toBe('New title');
    expect(tab.state.onClose).not.toHaveBeenCalled();
  });

  it('disables Apply and warns when edit is deprecated on mobile', async () => {
    jest.mocked(useIsMobileEditDeprecated).mockReturnValue(true);
    const { tab } = await buildTestScene();

    render(<tab.Component model={tab} />);

    expect(screen.getByText('Editing is unavailable on small screens')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Apply' })).toBeDisabled();
  });

  it('enables Apply without a warning when edit is not deprecated', async () => {
    jest.mocked(useIsMobileEditDeprecated).mockReturnValue(false);
    const { tab } = await buildTestScene();

    render(<tab.Component model={tab} />);

    expect(screen.queryByText('Editing is unavailable on small screens')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Apply' })).toBeEnabled();
  });

  it('Can update gridPos and forces layout re-render', async () => {
    const { tab, panel, scene } = await buildTestScene();

    // Get the layout manager and spy on the grid's forceRender
    const layoutManager = scene.state.body as DefaultGridLayoutManager;
    const grid = layoutManager.state.grid as SceneGridLayout;
    const forceRenderSpy = jest.spyOn(grid, 'forceRender');

    const originalGridItem = panel.parent as DashboardGridItem;
    expect(originalGridItem.state.x).toBe(0);
    expect(originalGridItem.state.y).toBe(0);
    expect(originalGridItem.state.width).toBe(8);
    expect(originalGridItem.state.height).toBe(10);

    tab.onJsonTextChange(`{
      "id": 12,
      "type": "table",
      "title": "Panel A",
      "gridPos": {
        "x": 5,
        "y": 10,
        "w": 12,
        "h": 8
      },
      "options": {},
      "fieldConfig": {},
      "transformations": [],
      "transparent": false
    }`);

    tab.onApplyChange();

    const panel2 = findVizPanelByKey(scene, panel.state.key)!;
    const gridItem = panel2.parent as DashboardGridItem;

    // Verify all gridPos properties are updated
    expect(gridItem.state.x).toBe(5);
    expect(gridItem.state.y).toBe(10);
    expect(gridItem.state.width).toBe(12);
    expect(gridItem.state.height).toBe(8);

    // Verify forceRender was called on the layout to apply position changes
    expect(forceRenderSpy).toHaveBeenCalled();
  });

  it('Can show panel json for V2 dashboard specification', async () => {
    const { tab } = await buildTestSceneWithV2Spec();

    const obj = JSON.parse(tab.state.jsonText);
    expect(obj.kind).toEqual('Panel');
    expect(obj.spec.id).toEqual(12);
    expect(obj.spec.data.kind).toEqual('QueryGroup');
    expect(tab.isEditable()).toBe(true);
  });

  describe('Panel Layout', () => {
    it('does not show panel-layout option for non-v2 spec', async () => {
      const { tab } = await buildTestScene();
      const options = tab.getOptions();
      expect(options.some((o) => o.value === 'panel-layout')).toBe(false);
    });

    it('can edit and apply layout changes', async () => {
      const { tab, panel, scene } = await buildTestSceneWithV2Spec();
      tab.onChangeSource({ value: 'panel-layout' });

      const layoutManager = scene.state.body as DefaultGridLayoutManager;
      const grid = layoutManager.state.grid as SceneGridLayout;
      const forceRenderSpy = jest.spyOn(grid, 'forceRender');

      tab.onJsonTextChange(`{
        "kind": "GridLayoutItem",
        "spec": {
          "x": 5,
          "y": 10,
          "width": 12,
          "height": 8,
          "element": {
            "kind": "ElementReference",
            "name": "panel-12"
          }
        }
      }`);

      tab.onApplyChange();

      const gridItem = panel.parent as DashboardGridItem;
      expect(gridItem.state.x).toBe(5);
      expect(gridItem.state.y).toBe(10);
      expect(gridItem.state.width).toBe(12);
      expect(gridItem.state.height).toBe(8);

      expect(forceRenderSpy).toHaveBeenCalled();
      expect(tab.state.onClose).toHaveBeenCalled();
    });

    it('shows error for invalid layout JSON', async () => {
      const { tab } = await buildTestSceneWithV2Spec();
      tab.onChangeSource({ value: 'panel-layout' });

      tab.onJsonTextChange(`{
        "kind": "GridLayoutItem",
        "spec": {
          "x": "not a number"
        }
      }`);

      tab.onApplyChange();

      expect(tab.state.error).toBeDefined();
      expect(tab.state.onClose).not.toHaveBeenCalled();
    });
  });
});

function buildTestPanel() {
  return new VizPanel({
    title: 'Panel A',
    pluginId: 'table',
    key: 'panel-12',
    titleItems: [new VizPanelLinks({ menu: new VizPanelLinksMenu({}) })],
    $data: new SceneDataTransformer({
      transformations: [
        {
          id: 'reduce',
          options: {
            reducers: ['last'],
          },
        },
      ],
      $data: new SceneQueryRunner({
        datasource: { uid: 'abcdef' },
        queries: [{ refId: 'A' }],
      }),
    }),
  });
}

async function buildTestScene() {
  const panel = buildTestPanel();
  const scene = new DashboardScene({
    title: 'hello',
    uid: 'dash-1',
    meta: {
      canEdit: true,
    },
    body: DefaultGridLayoutManager.fromVizPanels([panel]),
  });

  activateFullSceneTree(scene);

  await new Promise((r) => setTimeout(r, 1));

  const tab = new InspectJsonTab({
    panelRef: panel.getRef(),
    onClose: jest.fn(),
  });

  return { scene, tab, panel };
}

async function buildTestSceneWithLibraryPanel(
  serializerVersion: 'v1' | 'v2' = 'v1',
  layout: 'default' | 'auto' = 'default'
) {
  const libraryPanel = new VizPanel({
    title: 'Panel A',
    pluginId: 'table',
    key: 'panel-12',
    $behaviors: [new LibraryPanelBehavior({ name: 'LibraryPanel A', uid: '111' })],
    titleItems: [new VizPanelLinks({ menu: new VizPanelLinksMenu({}) })],
    $data: new SceneDataTransformer({
      transformations: [
        {
          id: 'reduce',
          options: {
            reducers: ['last'],
          },
        },
      ],
      $data: new SceneQueryRunner({
        datasource: { uid: 'abcdef' },
        queries: [{ refId: 'A' }],
      }),
    }),
  });

  const panel = vizPanelToPanel(libraryPanel.clone({ $behaviors: undefined }));

  const libraryPanelState = {
    name: 'LibraryPanel A',
    title: 'LibraryPanel A title',
    uid: '111',
    panelKey: 'panel-22',
    model: panel,
    type: 'table',
    version: 1,
  };

  jest.mocked(getLibraryPanel).mockResolvedValue({ ...libraryPanelState, ...panel });

  const scene = new DashboardScene(
    {
      title: 'hello',
      uid: 'dash-1',
      meta: {
        canEdit: true,
      },
      body:
        layout === 'auto'
          ? new AutoGridLayoutManager({
              layout: new AutoGridLayout({ children: [new AutoGridItem({ body: libraryPanel })] }),
            })
          : DefaultGridLayoutManager.fromVizPanels([libraryPanel]),
    },
    serializerVersion
  );

  activateFullSceneTree(scene);

  await new Promise((r) => setTimeout(r, 1));

  const tab = new InspectJsonTab({
    panelRef: libraryPanel.getRef(),
    onClose: jest.fn(),
  });

  return { scene, tab, panel };
}

async function buildTestSceneWithV2Spec() {
  const panel = buildTestPanel();
  const scene = new DashboardScene(
    {
      title: 'hello',
      uid: 'dash-1',
      meta: {
        canEdit: true,
      },
      body: DefaultGridLayoutManager.fromVizPanels([panel]),
    },
    'v2'
  );

  activateFullSceneTree(scene);

  await new Promise((r) => setTimeout(r, 1));

  const tab = new InspectJsonTab({
    panelRef: panel.getRef(),
    onClose: jest.fn(),
  });

  return { scene, tab, panel };
}
