import { createDataFrame, FieldType, getPanelDataSummary } from '@grafana/data';
import { BigValueColorMode } from '@grafana/schema';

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

  it('offers columns and bands for two numeric fields in one frame', () => {
    const dataSummary = getPanelDataSummary([
      createDataFrame({
        fields: [
          { name: 'CPU', type: FieldType.number, values: [10, 20] },
          { name: 'Memory', type: FieldType.number, values: [30, 40] },
        ],
      }),
    ]);

    const presets = statV2PresetsSupplier({ dataSummary }) ?? [];
    expect(presets.map((preset) => preset.name)).toEqual(expect.arrayContaining(['Columns', 'Bands']));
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

  it('shows the label from the data and the value, so a preset replaces hidden and custom text saved on the panel', () => {
    for (const preset of [...presetsFor(1), ...presetsFor(3), ...presetsFor(6)]) {
      expect(preset.options).toMatchObject({ showLabel: true, labelText: '', showValue: true });
    }
  });

  it('leaves the v1 text mode and percent change options alone, so they survive turning the v2 flag off', () => {
    for (const preset of [...presetsFor(1), ...presetsFor(3), ...presetsFor(6)]) {
      expect(preset.options).not.toHaveProperty('textMode');
      expect(preset.options).not.toHaveProperty('showPercentChange');
    }
  });

  it.each([1, 3, 6])('preserves the saved v1 solid background when applying presets for %i frames', (count) => {
    const savedOptions = { colorMode: BigValueColorMode.BackgroundSolid };

    for (const preset of presetsFor(count)) {
      const options = { ...savedOptions, ...preset.options };

      expect(options.colorMode).toBe(BigValueColorMode.BackgroundSolid);
    }
  });

  describe('color style', () => {
    const all = () => [...presetsFor(1), ...presetsFor(3), ...presetsFor(6)];

    it('sets a color style on every preset, so a preset replaces the style saved on the panel', () => {
      for (const preset of all()) {
        expect(['default', 'wash']).toContain(preset.options?.colorStyle);
      }
    });

    it('colors the washed presets from the thresholds', () => {
      const washed = all().filter((p) => p.options?.colorStyle === 'wash');

      expect(washed.length).toBeGreaterThan(0);
      for (const preset of washed) {
        expect(preset.fieldConfig?.defaults.color?.mode).toBe('thresholds');
      }
    });

    it('does not fill the panel from the thresholds', () => {
      for (const preset of all()) {
        expect(['solid', 'gradient', 'fixed']).not.toContain(preset.options?.colorStyle);
      }
    });

    it('offers a washed preset of each size for a single series, before the neutral ones', () => {
      const presets = presetsFor(1);
      const washed = presets.filter((p) => p.options?.colorStyle === 'wash');

      expect(washed.map((p) => p.options?.size).sort()).toEqual(['large', 'medium', 'small']);
      expect(presets.slice(0, washed.length)).toEqual(washed);
    });

    it('keeps a neutral version of every washed preset', () => {
      for (const frameCount of [1, 3, 6]) {
        const presets = presetsFor(frameCount);
        const key = (p: (typeof presets)[number]) => `${p.options?.size}/${p.options?.layout}`;
        const neutral = presets.filter((p) => p.options?.colorStyle === 'default').map(key);

        for (const washed of presets.filter((p) => p.options?.colorStyle === 'wash')) {
          expect(neutral).toContain(key(washed));
        }
      }
    });

    it('puts the washed bands first for many series', () => {
      const [first] = presetsFor(6);

      expect(first.options).toMatchObject({ colorStyle: 'wash', layout: 'tall' });
    });
  });
});
