import { type FieldConfigSource, type PanelModel } from '@grafana/data';
import { StackingMode } from '@grafana/ui';

import { changeToHistogramPanelMigrationHandler } from './migrations';

describe('Histogram migrations', () => {
  let prevFieldConfig: FieldConfigSource;

  beforeEach(() => {
    prevFieldConfig = {
      defaults: {},
      overrides: [],
    };
  });

  it('Should migrate from old graph', () => {
    const old = {
      angular: {
        xaxis: {
          mode: 'histogram',
        },
      },
    };

    const panel = {} as PanelModel;
    panel.options = changeToHistogramPanelMigrationHandler(panel, 'graph', old, prevFieldConfig);
    expect(panel.options.combine).toBe(false);
  });

  it('Should migrate from old graph with percent stacking', () => {
    const old = {
      angular: {
        xaxis: {
          mode: 'histogram',
        },
        stack: true,
        percentage: true,
      },
    };

    const panel = {} as PanelModel;
    panel.options = changeToHistogramPanelMigrationHandler(panel, 'graph', old, prevFieldConfig);
    expect(panel.fieldConfig.defaults.custom.stacking.mode).toBe(StackingMode.Percent);
    expect(panel.options.combine).toBe(false);
  });

  it('Should migrate from old graph with normal stacking', () => {
    const old = {
      angular: {
        xaxis: {
          mode: 'histogram',
        },
        stack: true,
      },
    };

    const panel = {} as PanelModel;
    panel.options = changeToHistogramPanelMigrationHandler(panel, 'graph', old, prevFieldConfig);
    expect(panel.fieldConfig.defaults.custom.stacking.mode).toBe(StackingMode.Normal);
    expect(panel.options.combine).toBe(false);
  });

  it('returns empty options when migrating from a non-graph panel', () => {
    const panel = {} as PanelModel;
    const options = changeToHistogramPanelMigrationHandler(panel, 'timeseries', {}, prevFieldConfig);
    expect(options).toEqual({});
  });

  it('keeps matching options and custom field config from a panel that was showing a histogram', () => {
    const byName = { id: 'byName', options: 'A' };
    // The rules the caller kept (standard) or restored from the edit session (custom.hideFrom)
    const currentOverrides = [
      { matcher: byName, properties: [{ id: 'unit', value: 'ms' }] },
      { matcher: byName, properties: [{ id: 'custom.hideFrom', value: { viz: true } }] },
    ];
    const panel = {
      options: { bucketCount: 30 },
      fieldConfig: { defaults: { unit: 'short', custom: { lineWidth: 1 } }, overrides: currentOverrides },
    } as unknown as PanelModel;

    const options = changeToHistogramPanelMigrationHandler(
      panel,
      'other-panel',
      { bucketCount: 12, combine: true, bucketSize: null, unknown: 1 },
      {
        defaults: { custom: { fillOpacity: 40, drawStyle: 'bars' } },
        overrides: [
          {
            matcher: byName,
            properties: [
              { id: 'custom.lineWidth', value: 3 },
              { id: 'custom.drawStyle', value: 'line' },
              { id: 'unit', value: 'ms' },
            ],
          },
          { matcher: byName, properties: [{ id: 'custom.drawStyle', value: 'line' }] },
        ],
      }
    );

    expect(options).toEqual({ bucketCount: 12, combine: true });
    expect(panel.fieldConfig).toEqual({
      defaults: { unit: 'short', custom: { lineWidth: 1, fillOpacity: 40 } },
      overrides: [
        {
          matcher: byName,
          properties: [
            { id: 'unit', value: 'ms' },
            { id: 'custom.lineWidth', value: 3 },
          ],
        },
        currentOverrides[1],
      ],
    });
  });

  it('keeps a specific line width after a broader rule when the same matcher already sets a unit', () => {
    const prod = { id: 'byRegexp', options: '/^api-prod$/' };
    const unit = { matcher: prod, properties: [{ id: 'unit', value: 'ms' }] };
    const allApis = {
      matcher: { id: 'byRegexp', options: '/^api-/' },
      properties: [{ id: 'custom.lineWidth', value: 1 }],
    };
    const production = { matcher: prod, properties: [{ id: 'custom.lineWidth', value: 5 }] };
    const panel = { options: {}, fieldConfig: { defaults: {}, overrides: [unit] } } as unknown as PanelModel;

    changeToHistogramPanelMigrationHandler(
      panel,
      'other-panel',
      { bucketCount: 12 },
      {
        defaults: {},
        overrides: [unit, allApis, production],
      }
    );

    expect(panel.fieldConfig.overrides).toEqual([unit, allApis, production]);
  });

  it('applies an imported override once when switching away and back repeatedly', () => {
    const byName = { id: 'byName', options: 'A' };
    const hideFrom = { id: 'custom.hideFrom', value: { viz: true } };
    // What the other histogram panel holds after copying the Histogram rule and editing the line width
    const prevFieldConfig = {
      defaults: {},
      overrides: [{ matcher: byName, properties: [{ id: 'custom.lineWidth', value: 5 }] }],
    };
    // What the editor restores from the Histogram settings cached before the switch
    let restored: FieldConfigSource['overrides'] = [
      { matcher: byName, properties: [{ id: 'custom.lineWidth', value: 3 }, hideFrom] },
    ];

    for (let roundTrip = 0; roundTrip < 3; roundTrip++) {
      const panel = { options: {}, fieldConfig: { defaults: {}, overrides: restored } } as unknown as PanelModel;
      changeToHistogramPanelMigrationHandler(panel, 'other-panel', { bucketCount: 12 }, prevFieldConfig);

      expect(panel.fieldConfig.overrides).toEqual([
        { matcher: byName, properties: [hideFrom, { id: 'custom.lineWidth', value: 5 }] },
      ]);
      restored = panel.fieldConfig.overrides;
    }
  });

  it('keeps legend and tooltip from a panel in histogram mode with automatic buckets', () => {
    const panel = { options: {}, fieldConfig: { defaults: {}, overrides: [] } } as unknown as PanelModel;
    const legend = { showLegend: false };

    const options = changeToHistogramPanelMigrationHandler(
      panel,
      'other-panel',
      { seriesType: 'histogram', legend },
      prevFieldConfig
    );

    expect(options).toEqual({ legend });
  });

  it('leaves Histogram alone when the previous panel was not showing a histogram', () => {
    const fieldConfig = { defaults: { custom: { fillOpacity: 80 } }, overrides: [] };
    const panel = { options: {}, fieldConfig } as unknown as PanelModel;

    const options = changeToHistogramPanelMigrationHandler(
      panel,
      'timeseries',
      { legend: { showLegend: false }, tooltip: { mode: 'multi' } },
      {
        defaults: { custom: { fillOpacity: 0, lineWidth: 1 } },
        overrides: [{ matcher: { id: 'byName', options: 'A' }, properties: [{ id: 'custom.fillOpacity', value: 60 }] }],
      }
    );

    expect(options).toEqual({});
    expect(panel.fieldConfig).toBe(fieldConfig);
  });

  it('returns empty options when migrating from graph with non-histogram xaxis mode', () => {
    const panel = {} as PanelModel;
    const old = { angular: { xaxis: { mode: 'time' } } };
    const options = changeToHistogramPanelMigrationHandler(panel, 'graph', old, prevFieldConfig);
    expect(options).toEqual({});
  });
});
