import type OpenLayersMap from 'ol/Map';
import { Group as LayerGroup } from 'ol/layer';
import VectorImage from 'ol/layer/VectorImage';
import WebGLPointsLayer from 'ol/layer/WebGLPoints.js';

import {
  createTheme,
  EventBusSrv,
  FieldType,
  FrameGeometrySourceMode,
  getDefaultTimeRange,
  LoadingState,
  type MapLayerOptions,
  type PanelData,
  toDataFrame,
} from '@grafana/data';
import { TextDimensionMode } from '@grafana/schema';

import { defaultStyleConfig } from '../../style/types';
import { ensureInstanceOf } from '../test-utils';

import { type MarkersConfig, markersLayer } from './markersLayer';

jest.mock('app/features/geo/gazetteer/gazetteer', () => ({
  ...jest.requireActual('app/features/geo/gazetteer/gazetteer'),
  getGazetteer: jest.fn().mockResolvedValue(undefined),
}));

const pointData = (lats: number[], lons: number[]): PanelData => ({
  state: LoadingState.Done,
  timeRange: getDefaultTimeRange(),
  series: [
    toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: lats.map((_, i) => i) },
        { name: 'lat', type: FieldType.number, values: lats },
        { name: 'lon', type: FieldType.number, values: lons },
      ],
    }),
  ],
});

async function setup(config: Partial<MarkersConfig> = {}) {
  const options: MapLayerOptions<MarkersConfig> = {
    type: 'markers',
    name: 'Markers',
    location: { mode: FrameGeometrySourceMode.Coords, latitude: 'lat', longitude: 'lon' },
    config: { style: defaultStyleConfig, showLegend: false, ...config },
  };
  const handler = await markersLayer.create({} as OpenLayersMap, options, new EventBusSrv(), createTheme());
  return { handler, group: ensureInstanceOf(handler.init(), LayerGroup) };
}

const textStyle = {
  ...defaultStyleConfig,
  text: { mode: TextDimensionMode.Fixed, fixed: 'label' },
};

describe('markersLayer', () => {
  it('renders symbols through a single WebGL layer when the style has no text', async () => {
    const { group } = await setup();
    const layers = group.getLayers().getArray();
    expect(layers).toHaveLength(1);
    expect(layers[0]).toBeInstanceOf(WebGLPointsLayer);
  });

  it('adds a vector layer alongside the symbols when the style has text', async () => {
    const { group } = await setup({ style: textStyle });
    const layers = group.getLayers().getArray();
    expect(layers).toHaveLength(2);
    expect(layers[0]).toBeInstanceOf(WebGLPointsLayer);
    expect(layers[1]).toBeInstanceOf(VectorImage);
  });

  it('update() adds one feature per row and sets its size, opacity and color from the style', async () => {
    const { handler, group } = await setup({ style: { ...defaultStyleConfig, color: { fixed: '#204060' } } });
    handler.update!(pointData([46, 47], [6, 7]));

    const source = ensureInstanceOf(group.getLayers().item(0), WebGLPointsLayer).getSource()!;
    const features = source.getFeatures();
    expect(features).toHaveLength(2);
    // WebGLPointsLayer styles from feature properties rather than a style function
    expect(features[0].get('size')).toBe(10); // DEFAULT_SIZE (5) rendered at 2x
    expect(features[0].get('opacity')).toBeCloseTo(0.4);
    expect([features[0].get('red'), features[0].get('green'), features[0].get('blue')]).toEqual([32, 64, 96]);
  });

  it.each([
    {
      name: 'scales numeric sizes and rotates by degrees',
      sizeType: FieldType.number,
      trackType: FieldType.number,
      sizes: [15, 20, 25],
      tracks: [90, 180, 270],
      diameters: [2, 101, 200],
      radians: [Math.PI / 2, Math.PI, 1.5 * Math.PI],
    },
    {
      name: 'scales numeric sizes when angles are strings',
      sizeType: FieldType.number,
      trackType: FieldType.string,
      sizes: [15, 20, 25],
      tracks: ['90', '180', '270'],
      diameters: [2, 101, 200],
      radians: [0, 0, 0],
    },
    {
      name: 'uses the minimum diameter for a constant numeric size field',
      sizeType: FieldType.number,
      trackType: FieldType.number,
      sizes: [20, 20, 20],
      tracks: [90, 180, 270],
      diameters: [2, 2, 2],
      radians: [Math.PI / 2, Math.PI, 1.5 * Math.PI],
    },
    {
      name: 'keeps numeric rotation when only size is converted to strings',
      sizeType: FieldType.string,
      trackType: FieldType.number,
      sizes: ['15', '20', '25'],
      tracks: [90, 180, 270],
      diameters: [10, 10, 10],
      radians: [Math.PI / 2, Math.PI, 1.5 * Math.PI],
    },
    {
      name: 'ignores string sizes and angles',
      sizeType: FieldType.string,
      trackType: FieldType.string,
      sizes: ['15', '20', '25'],
      tracks: ['90', '180', '270'],
      diameters: [10, 10, 10],
      radians: [0, 0, 0],
    },
    {
      name: 'scales zero and falls back for null values',
      sizeType: FieldType.number,
      trackType: FieldType.number,
      sizes: [0, null, 25],
      tracks: [0, null, 450],
      diameters: [2, 10, 200],
      radians: [0, 0, Math.PI / 2],
    },
  ])('$name', async ({ sizeType, trackType, sizes, tracks, diameters, radians }) => {
    const { handler, group } = await setup({
      style: {
        ...defaultStyleConfig,
        size: { field: 'size', fixed: 5, min: 1, max: 100 },
        rotation: { ...defaultStyleConfig.rotation, field: 'track' },
      },
    });
    const data = pointData([37, 35, 31], [126, 136, 121]);
    data.series[0].fields.push(
      { name: 'size', type: sizeType, values: sizes, config: {} },
      { name: 'track', type: trackType, values: tracks, config: {} }
    );
    handler.update!(data);

    const source = ensureInstanceOf(group.getLayers().item(0), WebGLPointsLayer).getSource()!;
    const features = source.getFeatures().sort((a, b) => a.get('rowIndex') - b.get('rowIndex'));
    expect(features.map((feature) => feature.get('size'))).toEqual(diameters);
    expect(features.map((feature) => feature.get('rotation'))).toEqual(radians);
  });

  it('update() skips markers that would render identically on top of each other', async () => {
    const { handler, group } = await setup();
    handler.update!(pointData([46, 46], [6, 6]));

    const source = ensureInstanceOf(group.getLayers().item(0), WebGLPointsLayer).getSource()!;
    const [first, duplicate] = source.getFeatures();
    expect(first.get('size')).toBe(10);
    expect(duplicate.get('size')).toBeUndefined();
  });

  it('update() clears the features when there is no data', async () => {
    const { handler, group } = await setup();
    handler.update!(pointData([46], [6]));
    handler.update!({ state: LoadingState.Done, timeRange: getDefaultTimeRange(), series: [] });

    const source = ensureInstanceOf(group.getLayers().item(0), WebGLPointsLayer).getSource()!;
    expect(source.getFeatures()).toHaveLength(0);
  });

  it('only builds a legend when one is configured', async () => {
    const { handler: withLegend } = await setup({ showLegend: true });
    const { handler: without } = await setup({ showLegend: false });
    expect(withLegend.legend).not.toBeNull();
    expect(without.legend).toBeNull();
  });
});
