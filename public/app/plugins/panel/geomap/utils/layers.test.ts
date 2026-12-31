// ol-mapbox-style fails to parse under jest; stub it so the real
// layer registry (and everything it transitively imports) can still load.
jest.mock('ol-mapbox-style', () => ({}));

import type BaseLayer from 'ol/layer/Base';
import LayerGroup from 'ol/layer/Group';
import TileLayer from 'ol/layer/Tile';
import { type Attribution } from 'ol/source/Source';
import XYZ from 'ol/source/XYZ';

import {
  type DataFrame,
  type DataQueryRequest,
  FieldType,
  type GrafanaTheme2,
  LoadingState,
  type MapLayerHandler,
  type MapLayerOptions,
  type PanelData,
  textUtil,
  type TimeRange,
} from '@grafana/data';
import { config } from '@grafana/runtime';

import { type GeomapPanel } from '../GeomapPanel';
import { MARKERS_LAYER_ID } from '../layers/data/markersLayer';
import { DEFAULT_BASEMAP_CONFIG, geomapLayerRegistry } from '../layers/registry';
import { type MapLayerState } from '../types';

import { applyLayerFilter, getMapLayerState, initLayer, reinitLayers } from './layers';

const getIfExists = jest.spyOn(geomapLayerRegistry, 'getIfExists');

describe('applyLayerFilter', () => {
  const createDataFrame = (refId: string): DataFrame => ({
    refId,
    fields: [{ name: 'value', type: FieldType.number, values: [1, 2, 3], config: {} }],
    length: 3,
  });

  it('should apply filter when query exists and is visible', () => {
    const update = jest.fn();
    const handler: MapLayerHandler = {
      init: () => ({}) as BaseLayer,
      update,
    };
    const options: MapLayerOptions = {
      name: 'Test',
      type: 'markers',
      filterData: { id: 'byRefId', options: 'A' },
    };
    const panelData: PanelData = {
      series: [createDataFrame('A'), createDataFrame('B')],
      state: LoadingState.Done,
      timeRange: {} as TimeRange,
      request: { targets: [{ refId: 'A' }, { refId: 'B' }] } as DataQueryRequest,
    };

    applyLayerFilter(handler, options, panelData);

    expect(update).toHaveBeenCalledWith(
      expect.objectContaining({
        series: [createDataFrame('A')],
      })
    );
  });

  it('should return empty series when query exists but is hidden', () => {
    const update = jest.fn();
    const handler: MapLayerHandler = {
      init: () => ({}) as BaseLayer,
      update,
    };
    const options: MapLayerOptions = {
      name: 'Test',
      type: 'markers',
      filterData: { id: 'byRefId', options: 'A' },
    };
    const panelData: PanelData = {
      series: [createDataFrame('B')],
      state: LoadingState.Done,
      timeRange: {} as TimeRange,
      request: { targets: [{ refId: 'A', hide: true }, { refId: 'B' }] } as DataQueryRequest,
    };

    applyLayerFilter(handler, options, panelData);

    expect(update).toHaveBeenCalledWith(
      expect.objectContaining({
        series: [],
      })
    );
  });

  it('should not apply filter when query does not exist', () => {
    const update = jest.fn();
    const handler: MapLayerHandler = {
      init: () => ({}) as BaseLayer,
      update,
    };
    const options: MapLayerOptions = {
      name: 'Test',
      type: 'markers',
      filterData: { id: 'byRefId', options: 'C' },
    };
    const panelData: PanelData = {
      series: [createDataFrame('A'), createDataFrame('B')],
      state: LoadingState.Done,
      timeRange: {} as TimeRange,
      request: { targets: [{ refId: 'A' }, { refId: 'B' }] } as DataQueryRequest,
    };

    applyLayerFilter(handler, options, panelData);

    expect(update).toHaveBeenCalledWith(panelData);
  });

  it('should pass through all data when no filter is configured', () => {
    const update = jest.fn();
    const handler: MapLayerHandler = {
      init: () => ({}) as BaseLayer,
      update,
    };
    const options: MapLayerOptions = {
      name: 'Test',
      type: 'markers',
    };
    const panelData: PanelData = {
      series: [createDataFrame('A'), createDataFrame('B')],
      state: LoadingState.Done,
      timeRange: {} as TimeRange,
    };

    applyLayerFilter(handler, options, panelData);

    expect(update).toHaveBeenCalledWith(panelData);
  });
});

describe('initLayer', () => {
  const makeLayer = () => ({ setOpacity: jest.fn() }) as unknown as BaseLayer;

  const makeHandler = (layer: BaseLayer) =>
    ({
      init: () => layer,
      update: jest.fn(),
      dispose: jest.fn(),
    }) as unknown as MapLayerHandler;

  const createPanel = () =>
    ({
      map: {},
      layers: [],
      byName: new Map<string, MapLayerState>(),
      props: { eventBus: {}, data: {}, options: { controls: {} } },
    }) as unknown as GeomapPanel;

  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('rejects unknown layer types', async () => {
    getIfExists.mockReturnValue(undefined);
    await expect(initLayer(createPanel(), {} as never, { type: 'bogus' } as MapLayerOptions, false)).rejects.toBe(
      'unknown layer: bogus'
    );
  });

  it('builds and registers the layer state, and applies opacity', async () => {
    const panel = createPanel();
    const layer = makeLayer();
    const create = jest.fn().mockResolvedValue(makeHandler(layer));
    getIfExists.mockReturnValue({ id: 'markers', name: 'Markers', create });

    const state = await initLayer(panel, {} as never, { type: 'markers', name: 'My layer', opacity: 0.5 }, false);

    expect(state.options.name).toBe('My layer');
    expect(state.getName()).toBe('My layer');
    expect(state.isBasemap).toBe(false);
    expect(layer.setOpacity).toHaveBeenCalledWith(0.5);
    expect(panel.byName.get('My layer')).toBe(state);
    expect(getMapLayerState(layer)).toBe(state);
  });

  it('names the layer via getNextLayerName when unnamed', async () => {
    const panel = createPanel();
    getIfExists.mockReturnValue({
      id: 'markers',
      name: 'Markers',
      create: jest.fn().mockResolvedValue(makeHandler(makeLayer())),
    });

    const state = await initLayer(panel, {} as never, { type: 'markers' } as MapLayerOptions, false);

    // Real getNextLayerName derives the name from the (empty) layer list.
    expect(state.options.name).toMatch(/^Layer/);
  });

  it('sanitizes the attribution config', async () => {
    const spy = jest.spyOn(textUtil, 'sanitizeTextPanelContent').mockReturnValue('SANITIZED');
    const panel = createPanel();
    getIfExists.mockReturnValue({
      id: 'markers',
      name: 'Markers',
      create: jest.fn().mockResolvedValue(makeHandler(makeLayer())),
    });

    const state = await initLayer(
      panel,
      {} as never,
      {
        type: 'markers',
        name: 'x',
        config: { attribution: '<script>alert(1)</script>' },
      } as MapLayerOptions
    );

    expect(spy).toHaveBeenCalledWith('<script>alert(1)</script>');
    expect((state.options.config as { attribution?: string })?.attribution).toBe('SANITIZED');
    spy.mockRestore();
  });

  it('falls back to the markers layer when no type is provided', async () => {
    const panel = createPanel();
    getIfExists.mockReturnValue({
      id: MARKERS_LAYER_ID,
      name: 'Markers',
      create: jest.fn().mockResolvedValue(makeHandler(makeLayer())),
    });

    await initLayer(panel, {} as never, {} as MapLayerOptions, false);

    expect(getIfExists).toHaveBeenCalledWith(MARKERS_LAYER_ID);
  });

  it('forces the default basemap config when custom base layers are disabled', async () => {
    const original = config.geomapDisableCustomBaseLayer;
    config.geomapDisableCustomBaseLayer = true;
    const panel = createPanel();
    getIfExists.mockReturnValue({
      id: DEFAULT_BASEMAP_CONFIG.type,
      name: 'Default base layer',
      create: jest.fn().mockResolvedValue(makeHandler(makeLayer())),
    });

    await initLayer(panel, {} as never, { type: 'markers', name: 'x' }, true);

    expect(getIfExists).toHaveBeenCalledWith(DEFAULT_BASEMAP_CONFIG.type);
    config.geomapDisableCustomBaseLayer = original;
  });

  describe('attribution', () => {
    const makeTileLayer = () =>
      new TileLayer({ source: new XYZ({ url: 'http://x/{z}/{x}/{y}', attributions: '© Tiles' }) });

    const attributionOf = (layer: TileLayer<XYZ>) => {
      const attributions = layer.getSource()?.getAttributions();
      return attributions ? attributions({} as Parameters<Attribution>[0]) : null;
    };

    const createPanelWithoutAttribution = () => {
      const panel = createPanel();
      panel.props.options.controls = { showAttribution: false };
      return panel;
    };

    it('shows the attribution of the layer source by default', async () => {
      const layer = makeTileLayer();
      getIfExists.mockReturnValue({
        id: 'xyz',
        name: 'XYZ',
        create: jest.fn().mockResolvedValue(makeHandler(layer)),
      });

      await initLayer(createPanel(), {} as never, { type: 'xyz', name: 'x' }, true);

      expect(attributionOf(layer)).toEqual(['© Tiles']);
    });

    it('hides the attribution the map control turned off', async () => {
      const layer = makeTileLayer();
      getIfExists.mockReturnValue({
        id: 'xyz',
        name: 'XYZ',
        create: jest.fn().mockResolvedValue(makeHandler(layer)),
      });

      await initLayer(createPanelWithoutAttribution(), {} as never, { type: 'xyz', name: 'x' }, true);

      expect(attributionOf(layer)).toBeNull();
    });

    it('keeps attribution that the layer license requires', async () => {
      const layer = makeTileLayer();
      getIfExists.mockReturnValue({
        id: 'osm-standard',
        name: 'OpenStreetMap',
        requiresAttribution: true,
        create: jest.fn().mockResolvedValue(makeHandler(layer)),
      });

      await initLayer(createPanelWithoutAttribution(), {} as never, { type: 'osm-standard', name: 'x' }, true);

      expect(attributionOf(layer)).toEqual(['© Tiles']);
    });

    it('filters the attribution a layer group gains after it was initialized', async () => {
      const group = new LayerGroup({ layers: [] });
      getIfExists.mockReturnValue({
        id: 'maplibre',
        name: 'MapLibre layer',
        requiresAttribution: true,
        create: jest.fn().mockResolvedValue(makeHandler(group)),
      });

      await initLayer(createPanel(), {} as never, { type: 'maplibre', name: 'x' }, true);

      // A remote style names the attribution of the layers it adds once it has loaded
      const child = new TileLayer({
        source: new XYZ({
          url: 'http://x/{z}/{x}/{y}',
          attributions: '<img src="x" onerror="window.__pwned = 1">',
        }),
      });
      group.getLayers().push(child);

      expect(attributionOf(child)).toEqual(['<img src="x">']);
    });
  });
});

describe('reinitLayers', () => {
  const dark = { isDark: true } as GrafanaTheme2;
  const light = { isDark: false } as GrafanaTheme2;

  const themesSeen: GrafanaTheme2[] = [];
  const disposed: string[] = [];

  // A panel whose map holds on to the layers it is given, so a swap can be observed
  const createPanel = (theme: GrafanaTheme2) => {
    const mapLayers: BaseLayer[] = [];
    const setAt = jest.fn((index: number, layer: BaseLayer) => {
      mapLayers[index] = layer;
    });
    const panel = {
      map: { getLayers: () => ({ getArray: () => mapLayers, setAt }) },
      layers: [],
      byName: new Map<string, MapLayerState>(),
      setState: jest.fn(),
      getLegends: jest.fn().mockReturnValue(['legend']),
      props: { eventBus: {}, data: {}, theme, options: { controls: {} } },
    } as unknown as GeomapPanel;
    return { panel, mapLayers, setAt };
  };

  const addLayer = async (panel: GeomapPanel, mapLayers: BaseLayer[], options: MapLayerOptions, isBasemap: boolean) => {
    const state = await initLayer(panel, panel.map!, options, isBasemap);
    panel.layers = [...panel.layers, state];
    mapLayers.push(state.layer);
    return state;
  };

  beforeEach(() => {
    themesSeen.length = 0;
    disposed.length = 0;
    getIfExists.mockImplementation((type) => ({
      id: type ?? '',
      name: type ?? '',
      create: async (_map, options, _eventBus, theme) => {
        themesSeen.push(theme);
        return {
          init: () => ({ setOpacity: jest.fn() }) as unknown as BaseLayer,
          dispose: () => disposed.push(options.name!),
        };
      },
    }));
  });

  it('rebuilds every layer with the theme the panel now has', async () => {
    const { panel, mapLayers, setAt } = createPanel(dark);
    const basemap = await addLayer(panel, mapLayers, { type: 'carto', name: 'Basemap' }, true);
    const markers = await addLayer(panel, mapLayers, { type: 'markers', name: 'Markers' }, false);
    expect(themesSeen).toEqual([dark, dark]);

    Object.assign(panel.props, { theme: light });
    await reinitLayers(panel);

    expect(themesSeen).toEqual([dark, dark, light, light]);
    expect(disposed).toEqual(['Basemap', 'Markers']);
    expect(panel.layers[0]).not.toBe(basemap);
    expect(panel.layers[1]).not.toBe(markers);
    expect(panel.layers[0].isBasemap).toBe(true);
    expect(panel.layers[1].isBasemap).toBe(false);
    expect(setAt).toHaveBeenCalledTimes(2);
    expect(mapLayers).toEqual([panel.layers[0].layer, panel.layers[1].layer]);
    expect(panel.setState).toHaveBeenCalledWith({ legends: ['legend'] });
  });

  it('rebuilds a layer at its position in the map, not its position in the panel list', async () => {
    const { panel, mapLayers } = createPanel(dark);
    await addLayer(panel, mapLayers, { type: 'carto', name: 'Basemap' }, true);
    // Turning on measure appends a layer the panel does not track, and a layer added after that
    // lands behind it, so Markers is second in panel.layers but third in the map
    const measureLayer = {} as BaseLayer;
    mapLayers.push(measureLayer);
    const markers = await addLayer(panel, mapLayers, { type: 'markers', name: 'Markers' }, false);

    await reinitLayers(panel);

    // Going by the panel index would have put the new Markers layer over the measure layer
    expect(mapLayers[1]).toBe(measureLayer);
    expect(mapLayers[2]).toBe(panel.layers[1].layer);
    expect(mapLayers[2]).not.toBe(markers.layer);
  });

  it('runs one rebuild at a time when the theme changes twice in a row', async () => {
    // Tag every handler, so a layer disposed by two rebuilds at once can be told apart
    let created = 0;
    getIfExists.mockImplementation((type) => ({
      id: type ?? '',
      name: type ?? '',
      create: async (_map, options, _eventBus, theme) => {
        const tag = `${options.name}#${++created}`;
        themesSeen.push(theme);
        return {
          init: () => ({ setOpacity: jest.fn() }) as unknown as BaseLayer,
          dispose: () => disposed.push(tag),
        };
      },
    }));
    const { panel, mapLayers } = createPanel(dark);
    await addLayer(panel, mapLayers, { type: 'carto', name: 'Basemap' }, true);
    await addLayer(panel, mapLayers, { type: 'markers', name: 'Markers' }, false);

    Object.assign(panel.props, { theme: light });
    const first = reinitLayers(panel);
    Object.assign(panel.props, { theme: dark });
    const second = reinitLayers(panel);
    await Promise.all([first, second]);

    // The second rebuild replaces what the first one built, rather than both replacing the originals
    expect(disposed).toEqual(['Basemap#1', 'Markers#2', 'Basemap#3', 'Markers#4']);
    expect(panel.layers.map((l) => l.getName())).toEqual(['Basemap', 'Markers']);
    expect(mapLayers).toEqual([panel.layers[0].layer, panel.layers[1].layer]);
  });

  it('does nothing before the map exists', async () => {
    const { panel, mapLayers } = createPanel(dark);
    await addLayer(panel, mapLayers, { type: 'carto', name: 'Basemap' }, true);
    Object.assign(panel, { map: undefined });

    await reinitLayers(panel);

    expect(disposed).toEqual([]);
    expect(panel.setState).not.toHaveBeenCalled();
  });

  it('does nothing while a new map is loading', async () => {
    const { panel, mapLayers, setAt } = createPanel(dark);
    await addLayer(panel, mapLayers, { type: 'carto', name: 'Basemap' }, true);
    // initMapAsync has started again, but `map` still points at the disposed one
    Object.assign(panel, { mapRevision: 2, readyRevision: 1 });

    await reinitLayers(panel);

    expect(setAt).not.toHaveBeenCalled();
    expect(disposed).toEqual([]);
    expect(panel.setState).not.toHaveBeenCalled();
  });

  it('discards a rebuild whose map was replaced while it was running', async () => {
    const { panel, mapLayers, setAt } = createPanel(dark);
    Object.assign(panel, { mapRevision: 1, readyRevision: 1 });
    await addLayer(panel, mapLayers, { type: 'carto', name: 'Basemap' }, true);
    await addLayer(panel, mapLayers, { type: 'markers', name: 'Markers' }, false);

    const freshLayers = [{ getName: () => 'Basemap' }, { getName: () => 'Markers' }] as MapLayerState[];
    getIfExists.mockImplementation((type) => ({
      id: type ?? '',
      name: type ?? '',
      create: async (_map, options) => {
        // A re-initialization finishes while the first layer is still being created
        Object.assign(panel, { mapRevision: 2, readyRevision: 2 });
        panel.layers = freshLayers;
        panel.byName.set('Basemap', freshLayers[0]);
        return {
          init: () => ({ setOpacity: jest.fn() }) as unknown as BaseLayer,
          dispose: () => disposed.push(`new ${options.name}`),
        };
      },
    }));

    await reinitLayers(panel);

    expect(panel.layers).toBe(freshLayers);
    expect(panel.byName.get('Basemap')).toBe(freshLayers[0]);
    expect(disposed).toEqual(['new Basemap']);
    expect(setAt).not.toHaveBeenCalled();
    expect(panel.setState).not.toHaveBeenCalled();
  });
});

describe('getMapLayerState', () => {
  it('returns undefined for an undefined layer', () => {
    expect(getMapLayerState(undefined)).toBeUndefined();
  });

  it('returns undefined for a layer that was never registered', () => {
    expect(getMapLayerState({} as BaseLayer)).toBeUndefined();
  });
});
