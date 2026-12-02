import { createTheme } from '@grafana/data';

import * as v1 from '../../../FlameGraph/colors';
import { ColorSchemeDiff } from '../../../types';

import * as v2 from './colors';

// The owned color engine must render identically to v1. v1 still uses tinycolor2 + d3-scale, so this compares the
// two directly on the operations the renderer performs.

describe('flame graph colors: owned engine matches v1', () => {
  it('getBarColorByValue', () => {
    for (const [value, total] of [
      [1, 100],
      [25, 100],
      [50, 100],
      [100, 100],
    ]) {
      expect(v2.getBarColorByValue(value, total, 0, 1).toHslString()).toBe(
        v1.getBarColorByValue(value, total, 0, 1).toHslString()
      );
    }
  });

  it('getBarColorByPackage', () => {
    const dark = createTheme({ colors: { mode: 'dark' } });
    const light = createTheme({ colors: { mode: 'light' } });
    const labels = ['net/http.HandlerFunc.ServeHTTP', 'main.go', 'foo/bar/baz.qux', 'runtime.mallocgc', ''];

    for (const label of labels) {
      expect(v2.getBarColorByPackage(label, dark).toHslString()).toBe(
        v1.getBarColorByPackage(label, dark).toHslString()
      );
      expect(v2.getBarColorByPackage(label, light).toHexString()).toBe(
        v1.getBarColorByPackage(label, light).toHexString()
      );
    }
  });

  it('getBarColorByDiff', () => {
    const cases: Array<[number, number, number, number]> = [
      [50, 10, 100, 40],
      [10, 50, 100, 40],
      [40, 40, 100, 40],
      [0, 0, 100, 40],
    ];
    for (const [ticks, ticksRight, totalTicks, totalTicksRight] of cases) {
      for (const scheme of [ColorSchemeDiff.Default, ColorSchemeDiff.DiffColorBlind]) {
        expect(v2.getBarColorByDiff(ticks, ticksRight, totalTicks, totalTicksRight, scheme).toRgbString()).toBe(
          v1.getBarColorByDiff(ticks, ticksRight, totalTicks, totalTicksRight, scheme).toRgbString()
        );
      }
    }
  });
});
