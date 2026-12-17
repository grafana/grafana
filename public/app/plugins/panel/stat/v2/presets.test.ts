import { createDataFrame, FieldType, getPanelDataSummary } from '@grafana/data';

import { resolveLabel } from './label';
import { statV2PresetsSupplier } from './presets';

function summaryOf(frameCount: number) {
  return getPanelDataSummary(
    Array.from({ length: frameCount }, (_, i) =>
      createDataFrame({
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3] },
          { name: `value${i}`, type: FieldType.number, values: [1, 2, 3] },
        ],
      })
    )
  );
}

const presetsFor = (frameCount: number) => statV2PresetsSupplier({ dataSummary: summaryOf(frameCount) }) ?? [];

describe('statV2PresetsSupplier', () => {
  it.each([1, 3, 6])('turns the text mode of every preset for %i series into label options', (frameCount) => {
    const presets = presetsFor(frameCount);

    expect(presets.length).toBeGreaterThan(0);
    for (const preset of presets) {
      expect(preset.options).not.toHaveProperty('textMode');
      expect(preset.options).toMatchObject({ showLabel: expect.any(Boolean), labelText: '' });
    }
  });

  it('shows the label in the name-and-value presets', () => {
    const presets = presetsFor(1);
    const list = presets.find((p) => p.name === 'List');

    expect(list?.options).toMatchObject({ showLabel: true, labelText: '' });
  });

  it('overrides a hidden label and custom text saved on the panel', () => {
    const [preset] = presetsFor(1);
    // Presets are applied over the panel's options, so what the preset leaves out stays.
    const applied = { showLabel: false, labelText: 'CPU', ...preset.options };

    expect(resolveLabel(applied, 'cpu', (v) => v)).toBe('cpu');
  });

  it('returns no presets without number data', () => {
    expect(statV2PresetsSupplier({ dataSummary: undefined })).toEqual([]);
  });
});
