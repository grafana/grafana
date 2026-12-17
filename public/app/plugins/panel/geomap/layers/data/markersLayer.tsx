import { type Point } from 'ol/geom';
import { VectorImage } from 'ol/layer';
import LayerGroup from 'ol/layer/Group';
import WebGLPointsLayer from 'ol/layer/WebGLPoints.js';
import { Style } from 'ol/style';
import { type ReactNode } from 'react';
import { ReplaySubject } from 'rxjs';
import tinycolor from 'tinycolor2';

import {
  type MapLayerRegistryItem,
  type MapLayerOptions,
  type PanelData,
  FrameGeometrySourceMode,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { FrameVectorSource } from 'app/features/geo/utils/frameVectorSource';
import { getLocationMatchers } from 'app/features/geo/utils/location';

import { MarkersLegend, type MarkersLegendProps } from '../../components/MarkersLegend';
import { ObservablePropsWrapper } from '../../components/ObservablePropsWrapper';
import { StyleEditor } from '../../editor/StyleEditor';
import { getDisplacement, getWebGLStyle, polyStyle, textMarker } from '../../style/markers';
import { DEFAULT_SIZE, defaultStyleConfig, type StyleConfig, type StyleConfigValues } from '../../style/types';
import { getRGBValues, getStyleConfigState, styleUsesText } from '../../style/utils';
import { getStyleDimension } from '../../utils/utils';

// Configuration options for Circle overlays
export interface MarkersConfig {
  style: StyleConfig;
  showLegend?: boolean;
}

const defaultOptions: MarkersConfig = {
  style: defaultStyleConfig,
  showLegend: true,
};

export const MARKERS_LAYER_ID = 'markers';

const emptyStyle = new Style();

// Used by default when nothing is configured
export const defaultMarkersConfig: MapLayerOptions<MarkersConfig> = {
  type: MARKERS_LAYER_ID,
  name: '', // will get replaced
  config: defaultOptions,
  location: {
    mode: FrameGeometrySourceMode.Auto,
  },
  tooltip: true,
};

/**
 * Map layer configuration for circle overlay
 */
export const markersLayer: MapLayerRegistryItem<MarkersConfig> = {
  id: MARKERS_LAYER_ID,
  name: 'Markers',
  description: 'Use markers to render each data point',
  isBaseMap: false,
  showLocation: true,
  hideOpacity: true,

  /**
   * Function that configures transformation and returns a transformer
   * @param map
   * @param options
   * @param theme
   */
  create: async (_map, options, _eventBus, theme) => {
    // Assert default values
    const config = {
      ...defaultOptions,
      ...options?.config,
    };

    const style = await getStyleConfigState(config.style);
    const symbol = config.style.symbol?.fixed;
    const webGLStyle = await getWebGLStyle(symbol, config.style.opacity);
    const hasText = styleUsesText(config.style);
    const location = await getLocationMatchers(options.location);
    const source = new FrameVectorSource<Point>(location);
    const symbolLayer = new WebGLPointsLayer({ source, style: webGLStyle });
    const vectorLayer = new VectorImage({ source, declutter: true });
    // Initialize hasVector with just text check, will be updated when features are available
    let hasVector = hasText;

    const layers = new LayerGroup({
      layers: hasVector ? (symbol ? [symbolLayer, vectorLayer] : [vectorLayer]) : [symbolLayer],
    });

    const legendProps = new ReplaySubject<MarkersLegendProps>(1);
    let legend: ReactNode = null;
    if (config.showLegend) {
      legend = <ObservablePropsWrapper watch={legendProps} initialSubProps={{}} child={MarkersLegend} />;
    }

    return {
      init: () => layers,
      legend: legend,
      update: (data: PanelData) => {
        if (!data.series?.length) {
          source.clear();
          return; // ignore empty
        }

        for (const frame of data.series) {
          style.dims = getStyleDimension(frame, style, theme);

          // Post updates to the legend component
          if (legend) {
            legendProps.next({
              styleConfig: style,
              layerName: options.name,
            });
          }

          source.update(frame);

          let hasVectorGeometry = false;
          // Track coordinates to avoid rendering duplicate markers at the same location
          const processedMarkers = new Set<string>();

          // Helper function to create a robust uniqueness key
          const createMarkerKey = (coordinates: number[], markerValues: StyleConfigValues): string => {
            const coord = `${coordinates[0]},${coordinates[1]}`;
            const { color, size, text, rotation } = markerValues;
            return `markerAddressKey|${coord}|${color}|${size}|${text}|${rotation}`;
          };

          source.forEachFeature((feature) => {
            const geometry = feature.getGeometry();
            const geometryType = geometry?.getType();
            const isPoint = geometryType === 'Point' || geometryType === 'MultiPoint';
            // WebGLPointsLayer can only draw points, so lines and polygons go on the vector layer
            const isVectorGeometry = geometry != null && !isPoint;

            if (isVectorGeometry) {
              hasVectorGeometry = true;
            }

            const idx: number = feature.get('rowIndex');
            const dims = style.dims;
            const values = { ...style.base };

            if (dims?.color) {
              values.color = dims.color.get(idx);
            }
            if (dims?.lineColor) {
              values.lineColor = dims.lineColor.get(idx);
            }
            if (dims?.size) {
              values.size = dims.size.get(idx);
            }
            if (dims?.text) {
              values.text = dims.text.get(idx);
            }
            if (dims?.rotation) {
              values.rotation = dims.rotation.get(idx);
            }

            // For point geometries, check if we've already processed this marker
            // Points share the source with the vector layer, which draws its default circle for unstyled features
            if (geometry?.getType() === 'Point') {
              feature.setStyle(emptyStyle);
              const coordinates = geometry.getCoordinates();

              // Skip this feature if coordinates are invalid
              if (!coordinates || coordinates.length < 2) {
                return;
              }

              const markerKey = createMarkerKey(coordinates, values);

              // Skip this feature if we've already processed a marker with identical properties
              if (processedMarkers.has(markerKey)) {
                return;
              }
              processedMarkers.add(markerKey);
            }

            if (isVectorGeometry) {
              feature.setStyle(polyStyle(values));
            } else {
              const colorString = tinycolor(theme.visualization.getColorByName(values.color)).toString();
              const colorValues = getRGBValues(colorString);

              const radius = values.size ?? DEFAULT_SIZE;
              const displacement = getDisplacement(values.symbolAlign ?? defaultStyleConfig.symbolAlign, radius);

              // WebGLPointsLayer uses style expressions instead of style functions
              feature.setProperties({ red: colorValues?.r ?? 255 });
              feature.setProperties({ green: colorValues?.g ?? 255 });
              feature.setProperties({ blue: colorValues?.b ?? 255 });
              feature.setProperties({ size: (values.size ?? 1) * 2 }); // TODO unify sizing across all source types
              feature.setProperties({ rotation: ((values.rotation ?? 0) * Math.PI) / 180 });
              feature.setProperties({ opacity: (values.opacity ?? 1) * (colorValues?.a ?? 1) });
              feature.setProperties({ offsetX: displacement[0] });
              feature.setProperties({ offsetY: displacement[1] });
            }

            // Set style to be used by VectorLayer (text only)
            // polyStyle already draws the label for lines and polygons; replacing it would drop fill and stroke
            if (hasText && !isVectorGeometry) {
              const textStyle = textMarker(values);
              feature.setStyle(textStyle);
            }
          });

          // Update hasVector state after processing all features
          hasVector = hasText || hasVectorGeometry;

          // Update layer visibility based on current hasVector state
          const layersArray = layers.getLayers();
          layersArray.clear();
          if (hasVector) {
            layersArray.extend(symbol ? [symbolLayer, vectorLayer] : [vectorLayer]);
          } else {
            layersArray.extend([symbolLayer]);
          }

          break; // Only the first frame for now!
        }
      },

      // Marker overlay options
      registerOptionsUI: (builder) => {
        builder
          .addCustomEditor({
            id: 'config.style',
            path: 'config.style',
            name: t('geomap.markers-layer.name-styles', 'Styles'),
            editor: StyleEditor,
            settings: {
              displayRotation: true,
              displayStroke: true,
            },
            defaultValue: defaultOptions.style,
          })
          .addBooleanSwitch({
            path: 'config.showLegend',
            name: t('geomap.markers-layer.name-show-legend', 'Show legend'),
            description: t('geomap.markers-layer.description-show-legend', 'Show map legend'),
            defaultValue: defaultOptions.showLegend,
          });
      },
    };
  },

  // fill in the default values
  defaultOptions,
};
