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
      overrides: [...currentOverrides, { matcher: byName, properties: [{ id: 'custom.lineWidth', value: 3 }] }],
    });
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
