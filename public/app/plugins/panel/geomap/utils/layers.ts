import type OpenLayersMap from 'ol/Map';
import type BaseLayer from 'ol/layer/Base';
import LayerGroup from 'ol/layer/Group';
import WebGLPointsLayer from 'ol/layer/WebGLPoints';

import { getFrameMatchers, type MapLayerHandler, type MapLayerOptions, type PanelData, textUtil } from '@grafana/data';
import { config } from '@grafana/runtime';

import { type GeomapPanel } from '../GeomapPanel';
import { MARKERS_LAYER_ID } from '../layers/data/markersLayer';
import { DEFAULT_BASEMAP_CONFIG, geomapLayerRegistry } from '../layers/registry';
import { type MapLayerState } from '../types';

import { captureLayerAttribution, guardLayerAttribution, updateAttributionVisibility } from './attribution';
import { getNextLayerName } from './utils';

const layerStateMap = new WeakMap<BaseLayer, MapLayerState>();

export const applyLayerFilter = (
  handler: MapLayerHandler<unknown>,
  options: MapLayerOptions<unknown>,
  panelDataProps: PanelData
): void => {
  if (handler.update) {
    let panelData = panelDataProps;
    if (options.filterData) {
      const matcherFunc = getFrameMatchers(options.filterData);

      const queryExists = panelData.request?.targets.some((target) => {
        return target.refId === options.filterData?.options;
      });

      // Only apply filter if the target query exists
      if (queryExists) {
        panelData = {
          ...panelData,
          series: panelData.series.filter(matcherFunc),
        };
      }
    }
    handler.update(panelData);
  }
};

async function updateLayer(panel: GeomapPanel, uid: string, newOptions: MapLayerOptions): Promise<boolean> {
  if (!panel.map) {
    return false;
  }
  const current = panel.byName.get(uid);
  if (!current) {
    return false;
  }

  let layerIndex = -1;
  const group = panel.map?.getLayers()!;
  for (let i = 0; i < group?.getLength(); i++) {
    if (group.item(i) === current.layer) {
      layerIndex = i;
      break;
    }
  }

  // Special handling for rename
  if (newOptions.name !== uid) {
    if (!newOptions.name) {
      newOptions.name = uid;
    } else if (panel.byName.has(newOptions.name)) {
      return false;
    }
    panel.byName.delete(uid);

    uid = newOptions.name;
    panel.byName.set(uid, current);
  }

  // Type changed -- requires full re-initalization
  if (current.options.type !== newOptions.type) {
    // full init
  } else {
    // just update options
  }

  const layers = panel.layers.slice(0);
  try {
    const info = await initLayer(panel, panel.map, newOptions, current.isBasemap);
    layers[layerIndex]?.handler.dispose?.();
    layers[layerIndex] = info;
    group.setAt(layerIndex, info.layer);

    // initialize with new data
    applyLayerFilter(info.handler, newOptions, panel.props.data);
  } catch (err) {
    console.warn('ERROR', err); // eslint-disable-line no-console
    return false;
  }

  // Just to trigger a state update
  panel.setState({ legends: [] });

  panel.layers = layers;
  panel.doOptionsUpdate(layerIndex);
  return true;
}

export async function initLayer(
  panel: GeomapPanel,
  map: OpenLayersMap,
  options: MapLayerOptions,
  isBasemap?: boolean
): Promise<MapLayerState> {
  if (isBasemap && (!options?.type || config.geomapDisableCustomBaseLayer)) {
    options = DEFAULT_BASEMAP_CONFIG;
  }

  // Use default makers layer
  if (!options?.type) {
    options = {
      type: MARKERS_LAYER_ID,
      name: getNextLayerName(panel),
      config: {},
    };
  }

  const item = geomapLayerRegistry.getIfExists(options.type);
  if (!item) {
    return Promise.reject('unknown layer: ' + options.type);
  }

  if (options.config?.attribution) {
    options.config.attribution = textUtil.sanitizeTextPanelContent(options.config.attribution);
  }

  const revision = panel.mapRevision;
  const handler = await item.create(map, options, panel.props.eventBus, panel.props.theme);
  const layer = handler.init(); // eslint-disable-line
  if (options.opacity != null) {
    layer.setOpacity(options.opacity);
  }

  if (!options.name) {
    options.name = getNextLayerName(panel);
  }

  const UID = options.name;
  const state: MapLayerState<unknown> = {
    // UID, // unique name when added to the map (it may change and will need special handling)
    isBasemap,
    options,
    layer,
    handler,

    getName: () => UID,

    // Used by the editors
    onChange: (cfg: MapLayerOptions) => {
      updateLayer(panel, UID, cfg);
    },
  };

  // A layer for a map that has since been replaced must not take over the name of its successor
  if (panel.mapRevision === revision) {
    panel.byName.set(UID, state);
  }
  layerStateMap.set(state.layer, state);
  // Must run before the attribution is captured so the recorded value is the filtered one
  guardLayerAttribution(layer);
  captureLayerAttribution(layer);
  updateAttributionVisibility([state], panel.props.options.controls);

  // Pass state into WebGLPointsLayers contained in a LayerGroup
  if (layer instanceof LayerGroup) {
    layer
      .getLayers()
      .getArray()
      .forEach((layer: BaseLayer) => {
        if (layer instanceof WebGLPointsLayer) {
          layerStateMap.set(layer, state);
        }
      });
  }

  applyLayerFilter(handler, options, panel.props.data);

  return state;
}

const pendingRebuilds = new WeakMap<GeomapPanel, Promise<void>>();

/**
 * Layers resolve the theme when they are created, so a theme switch needs fresh instances.
 * The map and its view are kept, otherwise switching would move what the user is looking at.
 */
export function reinitLayers(panel: GeomapPanel): Promise<void> {
  // Rebuilds work off the same layer list and layer group, so two of them must never interleave
  const pending = (pendingRebuilds.get(panel) ?? Promise.resolve()).then(() => rebuildLayers(panel));
  pendingRebuilds.set(
    panel,
    pending.catch(() => undefined)
  );
  return pending;
}

async function rebuildLayers(panel: GeomapPanel): Promise<void> {
  const map = panel.map;
  const revision = panel.mapRevision;
  // While a map is loading, `map` is missing or already disposed. initMapAsync handles a theme switch made then.
  if (!map || panel.readyRevision !== revision) {
    return;
  }

  const group = map.getLayers();
  const layers = panel.layers.slice(0);
  const rebuilt: MapLayerState[] = [];
  for (let i = 0; i < layers.length && panel.mapRevision === revision; i++) {
    const current = layers[i];
    // Layers the panel does not own, such as the measure layer, sit in between
    const layerIndex = group.getArray().indexOf(current.layer);
    if (layerIndex < 0) {
      continue;
    }
    try {
      const info = await initLayer(panel, map, current.options, current.isBasemap);
      rebuilt.push(info);
      if (panel.mapRevision !== revision) {
        break;
      }
      current.handler.dispose?.();
      layers[i] = info;
      group.setAt(layerIndex, info.layer);
    } catch (err) {
      console.warn('ERROR', err); // eslint-disable-line no-console
    }
  }

  // The map was replaced or removed meanwhile, so this list no longer describes what is on screen
  if (panel.mapRevision !== revision) {
    rebuilt.forEach((state) => state.handler.dispose?.());
    return;
  }

  panel.layers = layers;
  panel.setState({ legends: panel.getLegends() });
}

export const getMapLayerState = (l: BaseLayer | undefined): MapLayerState | undefined => {
  return l ? layerStateMap.get(l) : undefined;
};
