import { createDataFrame, FieldType, getPanelDataSummary } from '@grafana/data';

import { statV2PresetsSupplier } from './presets';

function frame(name: string) {
  return createDataFrame({
    fields: [
      { name: 'time', type: FieldType.time, values: [1, 2, 3] },
      { name, type: FieldType.number, values: [10, 20, 30] },
    ],
  });
}

function presetsFor(count: number) {
  const summary = getPanelDataSummary(Array.from({ length: count }, (_, i) => frame(`s${i}`)));
  return statV2PresetsSupplier({ dataSummary: summary }) ?? [];
}

describe('statV2PresetsSupplier', () => {
  it('has no presets without number data', () => {
    expect(statV2PresetsSupplier({ dataSummary: undefined })).toEqual([]);
    expect(statV2PresetsSupplier({ dataSummary: getPanelDataSummary([]) })).toEqual([]);
  });

  it('offers a preset for each size and format of a single series', () => {
    const options = presetsFor(1).map((p) => p.options);

    expect(options.map((o) => o?.size)).toEqual(expect.arrayContaining(['small', 'medium', 'large']));
    expect(options.map((o) => o?.layout)).toEqual(expect.arrayContaining(['wide', 'tall']));
  });

  it('offers each color style that follows the data', () => {
    const styles = presetsFor(1).map((p) => p.options?.colorStyle);

    expect(styles).toEqual(expect.arrayContaining(['default', 'solid', 'gradient', 'wash']));
  });

  it('offers columns and bands for a few series', () => {
    expect(presetsFor(3).map((p) => p.options?.layout)).toEqual(expect.arrayContaining(['wide', 'tall']));
  });

  it('puts the bands first for many series, which do not fit in columns', () => {
    expect(presetsFor(6)[0].options?.layout).toBe('tall');
  });

  it('gives every preset card options and a name', () => {
    for (const preset of [...presetsFor(1), ...presetsFor(3)]) {
      expect(preset.name).toBeTruthy();
      expect(preset.cardOptions?.maxSeries).toBeDefined();
    }
  });
});
