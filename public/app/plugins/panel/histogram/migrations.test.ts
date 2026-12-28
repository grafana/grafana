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

  it('keeps matching options and custom field config from a non-graph panel', () => {
    const panel = {
      options: { bucketCount: 30 },
      fieldConfig: { defaults: { unit: 'short', custom: { lineWidth: 1 } }, overrides: [] },
    } as unknown as PanelModel;
    const byName = { id: 'byName', options: 'A' };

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
            { id: 'custom.lineWidth', value: 3 },
            { id: 'unit', value: 'ms' },
          ],
        },
      ],
    });
  });

  it('returns empty options when migrating from graph with non-histogram xaxis mode', () => {
    const panel = {} as PanelModel;
    const old = { angular: { xaxis: { mode: 'time' } } };
    const options = changeToHistogramPanelMigrationHandler(panel, 'graph', old, prevFieldConfig);
    expect(options).toEqual({});
  });
});
