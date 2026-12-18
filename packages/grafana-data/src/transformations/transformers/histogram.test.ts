import { toDataFrame } from '../../dataframe/processDataFrame';
import { type Field, FieldType } from '../../types/dataFrame';
import { DataFrameType } from '../../types/dataFrameTypes';
import { mockTransformationsRegistry } from '../../utils/tests/mockTransformationsRegistry';

import {
  histogramTransformer,
  buildHistogram,
  histogramFieldsToFrame,
  type HistogramFields,
  joinHistograms,
  getHistogramFields,
} from './histogram';

describe('histogram frames frames', () => {
  beforeAll(() => {
    mockTransformationsRegistry([histogramTransformer]);
  });

  it('by first time field', () => {
    const series1 = toDataFrame({
      fields: [
        { name: 'A', type: FieldType.number, values: [1, 2, 3, 4, 5] },
        { name: 'B', type: FieldType.number, values: [3, 4, 5, 6, 7], config: { unit: 'mph' } },
        { name: 'C', type: FieldType.number, values: [5, 6, 7, 8, 9] },
      ],
    });

    const series2 = toDataFrame({
      fields: [{ name: 'C', type: FieldType.number, values: [5, 6, 7, 8, 9] }],
    });

    const series3 = toDataFrame({
      fields: [{ name: 'D', type: FieldType.number, values: [1, 2, 3, null, null] }],
    });

    const series4 = toDataFrame({
      fields: [{ name: 'E', type: FieldType.number, values: [4, 5, null, 6, null], config: { noValue: '0' } }],
    });

    const out = histogramFieldsToFrame(buildHistogram([series1, series2])!);
    expect(
      out.fields.map((f) => ({
        name: f.name,
        values: f.values,
        config: f.config,
      }))
    ).toMatchInlineSnapshot(`
      [
        {
          "config": {
            "unit": "mph",
          },
          "name": "xMin",
          "values": [
            1,
            2,
            3,
            4,
            5,
            6,
            7,
            8,
            9,
          ],
        },
        {
          "config": {
            "unit": "mph",
          },
          "name": "xMax",
          "values": [
            2,
            3,
            4,
            5,
            6,
            7,
            8,
            9,
            10,
          ],
        },
        {
          "config": {
            "unit": undefined,
          },
          "name": "A",
          "values": [
            1,
            1,
            1,
            1,
            1,
            0,
            0,
            0,
            0,
          ],
        },
        {
          "config": {
            "unit": undefined,
          },
          "name": "B",
          "values": [
            0,
            0,
            1,
            1,
            1,
            1,
            1,
            0,
            0,
          ],
        },
        {
          "config": {
            "unit": undefined,
          },
          "name": "C",
          "values": [
            0,
            0,
            0,
            0,
            1,
            1,
            1,
            1,
            1,
          ],
        },
        {
          "config": {
            "unit": undefined,
          },
          "name": "C",
          "values": [
            0,
            0,
            0,
            0,
            1,
            1,
            1,
            1,
            1,
          ],
        },
      ]
    `);

    const out2 = histogramFieldsToFrame(buildHistogram([series1, series2], { combine: true })!);
    expect(
      out2.fields.map((f) => ({
        name: f.name,
        values: f.values,
      }))
    ).toMatchInlineSnapshot(`
      [
        {
          "name": "xMin",
          "values": [
            1,
            2,
            3,
            4,
            5,
            6,
            7,
            8,
            9,
          ],
        },
        {
          "name": "xMax",
          "values": [
            2,
            3,
            4,
            5,
            6,
            7,
            8,
            9,
            10,
          ],
        },
        {
          "name": "count",
          "values": [
            1,
            1,
            2,
            2,
            4,
            3,
            3,
            2,
            2,
          ],
        },
      ]
    `);

    // NULLs filtering test
    const out3 = histogramFieldsToFrame(buildHistogram([series3])!);
    expect(
      out3.fields.map((f) => ({
        name: f.name,
        values: f.values,
      }))
    ).toMatchInlineSnapshot(`
      [
        {
          "name": "xMin",
          "values": [
            1,
            2,
            3,
          ],
        },
        {
          "name": "xMax",
          "values": [
            2,
            3,
            4,
          ],
        },
        {
          "name": "D",
          "values": [
            1,
            1,
            1,
          ],
        },
      ]
    `);

    // NaN and Infinity filtering test: buildHistogram should ignore NaN/Infinity
    // values instead of letting them poison the bucket size auto-detection.
    // A single NaN in the values array causes Array.sort and Math.min to propagate
    // NaN through the bucket size calculation, collapsing the entire histogram.
    const seriesWithNaN = toDataFrame({
      fields: [{ name: 'F', type: FieldType.number, values: [1, 2, NaN, 3, Infinity, 4, -Infinity, 5] }],
    });

    const outNaN = buildHistogram([seriesWithNaN]);
    expect(outNaN).not.toBeNull();
    const outNaNFrame = histogramFieldsToFrame(outNaN!);
    expect(
      outNaNFrame.fields.map((f) => ({
        name: f.name,
        values: f.values,
      }))
    ).toMatchInlineSnapshot(`
      [
        {
          "name": "xMin",
          "values": [
            1,
            2,
            3,
            4,
            5,
          ],
        },
        {
          "name": "xMax",
          "values": [
            2,
            3,
            4,
            5,
            6,
          ],
        },
        {
          "name": "F",
          "values": [
            1,
            1,
            1,
            1,
            1,
          ],
        },
      ]
    `);

    // NaN-only series produces an empty histogram (all values filtered out)
    const seriesAllNaN = toDataFrame({
      fields: [{ name: 'G', type: FieldType.number, values: [NaN, NaN, NaN] }],
    });
    const outAllNaN = buildHistogram([seriesAllNaN]);
    expect(outAllNaN).not.toBeNull();
    expect(outAllNaN!.xMin.values).toEqual([]);
    expect(outAllNaN!.xMax.values).toEqual([]);

    // noValue nulls test
    const out4 = histogramFieldsToFrame(buildHistogram([series4])!);
    expect(
      out4.fields.map((f) => ({
        name: f.name,
        values: f.values,
        config: f.config,
      }))
    ).toMatchInlineSnapshot(`
      [
        {
          "config": {},
          "name": "xMin",
          "values": [
            0,
            4,
            5,
            6,
          ],
        },
        {
          "config": {},
          "name": "xMax",
          "values": [
            1,
            5,
            6,
            7,
          ],
        },
        {
          "config": {
            "noValue": "0",
            "unit": undefined,
          },
          "name": "E",
          "values": [
            2,
            1,
            1,
            1,
          ],
        },
      ]
    `);
  });
});

describe('buildHistogram auto bucket size', () => {
  const bucketSizesOf = (values: number[]) => {
    const out = buildHistogram([toDataFrame({ fields: [{ name: 'V', type: FieldType.number, values }] })])!;
    return out.xMax.values.map((max, i) => max - out.xMin.values[i]);
  };

  it('uses a bucket size of 1 when every value is identical', () => {
    const out = buildHistogram([toDataFrame({ fields: [{ name: 'V', type: FieldType.number, values: [7, 7, 7] }] })])!;

    expect(out.xMin.values).toEqual([7]);
    expect(out.xMax.values).toEqual([8]);
    expect(out.counts[0].values).toEqual([3]);
  });

  it('buckets identical decimal values like a single value', () => {
    const out = buildHistogram([toDataFrame({ fields: [{ name: 'V', type: FieldType.number, values: [2.5, 2.5] }] })])!;

    expect(out.xMin.values).toEqual([2]);
    expect(out.xMax.values).toEqual([3]);
    expect(out.counts[0].values).toEqual([2]);
  });

  it('keeps the 1/2/2.5/4/5 steps for ranges larger than the largest predefined size', () => {
    // range 1e12 / 30 buckets ≈ 3.3e10, beyond the largest predefined size (5e9)
    expect(new Set(bucketSizesOf([0, 1, 1e12]))).toEqual(new Set([4e10]));
  });

  it('chooses a size for large ranges when bucketSize 0 asks for auto sizing', () => {
    const out = buildHistogram(
      [toDataFrame({ fields: [{ name: 'V', type: FieldType.number, values: [0, 1, 1e12] }] })],
      { bucketSize: 0 }
    )!;

    expect(new Set(out.xMax.values.map((max, i) => max - out.xMin.values[i]))).toEqual(new Set([4e10]));
  });

  it('respects the smallest delta for ranges larger than the largest predefined size', () => {
    const values = Array.from({ length: 11 }, (_, i) => i * 1e11);
    const out = buildHistogram([toDataFrame({ fields: [{ name: 'V', type: FieldType.number, values }] })])!;

    expect(out.xMin.values).toEqual(values);
    expect(new Set(bucketSizesOf(values))).toEqual(new Set([1e11]));
    expect(out.counts[0].values.every((count) => count === 1)).toBe(true);
  });

  it('sizes buckets from finite values when a noValue field still holds NaN', () => {
    // With noValue configured, only nulls are replaced, so NaN reaches the bucket size calculation.
    const bucketSizeFor = (values: Array<number | null>) => {
      const out = buildHistogram([
        toDataFrame({ fields: [{ name: 'V', type: FieldType.number, config: { noValue: '0' }, values }] }),
      ])!;
      const finite = out.xMin.values.map((min, i) => out.xMax.values[i] - min).filter(Number.isFinite);
      return new Set(finite);
    };

    // A large range must not hang the size search.
    expect(bucketSizeFor([0, NaN, 1e12, null])).toEqual(new Set([1e12]));
    expect(bucketSizeFor([0, NaN, 5, null])).toEqual(new Set([5]));
  });

  it('never produces NaN bucket bounds', () => {
    for (const values of [
      [5, 5],
      [0, 1e12],
      [-3, -3, -3],
      [0, 1, 1e15],
    ]) {
      const out = buildHistogram([toDataFrame({ fields: [{ name: 'V', type: FieldType.number, values }] })])!;
      expect(out.xMin.values.length).toBeGreaterThan(0);
      expect(out.xMin.values.every(Number.isFinite)).toBe(true);
      expect(out.xMax.values.every(Number.isFinite)).toBe(true);
    }
  });
});

describe('getHistogramFields', () => {
  it('densifies sparse native histograms (heatmap-cells), integer bounds', () => {
    expect(
      getHistogramFields(
        toDataFrame({
          meta: {
            type: DataFrameType.HeatmapCells,
          },
          fields: [
            { name: 'yMin', type: FieldType.number, values: [512, 2048] },
            { name: 'yMax', type: FieldType.number, values: [1024, 4096] },
            { name: 'count', type: FieldType.number, values: [10, 10] },
          ],
        })
      )
    ).toMatchInlineSnapshot(`
      {
        "counts": [
          {
            "config": {},
            "name": "count",
            "type": "number",
            "values": [
              10,
              0,
              10,
            ],
          },
        ],
        "xMax": {
          "config": {},
          "name": "xMax",
          "type": "number",
          "values": [
            1024,
            2048,
            4096,
          ],
        },
        "xMin": {
          "config": {},
          "name": "xMin",
          "type": "number",
          "values": [
            512,
            1024,
            2048,
          ],
        },
      }
  `);
  });

  it('densifies sparse native histograms (heatmap-cells), float bounds', () => {
    let yMinVals = [
      0.00005132424409507534, 0.00005596948505887885, 0.00006103515625, 0.0000725834420778028, 0.00041059395276060273,
      0.0005324744788404579, 0.0008211879055212055, 0.005065779510355506, 0.005524271728019902, 0.006569503244169644,
      0.007164094087536493, 0.011048543456039804, 0.012048522073499537, 0.013139006488339287, 0.014328188175072986,
      0.015625, 0.022097086912079608, 0.028656376350145972, 0.0340783666457893, 0.044194173824159216,
      0.04819408829399815, 0.05255602595335715, 0.057312752700291944, 0.0625, 0.0681567332915786, 0.07432544468767006,
      0.0810524721656881, 0.08838834764831843, 0.0963881765879963, 0.1051120519067143, 0.11462550540058389, 0.125,
      0.2102241038134286, 0.22925101080116778, 0.25, 0.29730177875068026, 0.3242098886627524, 0.35355339059327373, 0.5,
      0.8408964152537144, 1, 1.0905077326652577, 1.189207115002721, 1.2968395546510096, 1.5422108254079407,
      1.6817928305074288, 1.8340080864093422, 5.187358218604039, 6.727171322029715, 7.336032345637369,
      13.45434264405943, 17.448123722644123, 0.00005132424409507534, 0.00005596948505887885, 0.00006103515625,
      0.0000725834420778028, 0.00041059395276060273, 0.0005324744788404579, 0.005524271728019902, 0.006569503244169644,
      0.007164094087536493, 0.011048543456039804, 0.012048522073499537, 0.013139006488339287, 0.014328188175072986,
      0.015625, 0.044194173824159216, 0.0625, 0.0681567332915786, 0.07432544468767006, 0.0810524721656881,
      0.08838834764831843, 0.0963881765879963, 0.1051120519067143, 0.11462550540058389, 0.125, 0.2102241038134286,
      0.22925101080116778, 0.25, 0.3242098886627524, 0.35355339059327373, 0.5, 0.8408964152537144, 1,
      1.0905077326652577, 1.189207115002721, 1.2968395546510096, 1.5422108254079407, 1.6817928305074288,
      1.8340080864093422, 2, 5.187358218604039, 6.727171322029715, 7.336032345637369, 13.45434264405943,
      17.448123722644123, 19.027313840043536,
    ];

    let yMaxVals = [
      0.00005596948505887885, 0.00006103515625, 0.00006655930985505723, 0.00007915280484930479, 0.0004477558804710308,
      0.0005806675366224224, 0.0008955117609420616, 0.005524271728019902, 0.0060242610367497685, 0.007164094087536493,
      0.0078125, 0.012048522073499537, 0.013139006488339287, 0.014328188175072986, 0.015625, 0.01703918332289465,
      0.024097044146999074, 0.03125, 0.03716272234383503, 0.04819408829399815, 0.05255602595335715,
      0.057312752700291944, 0.0625, 0.0681567332915786, 0.07432544468767006, 0.0810524721656881, 0.08838834764831843,
      0.0963881765879963, 0.1051120519067143, 0.11462550540058389, 0.125, 0.1363134665831572, 0.22925101080116778, 0.25,
      0.2726269331663144, 0.3242098886627524, 0.35355339059327373, 0.3855527063519852, 0.5452538663326288,
      0.9170040432046711, 1.0905077326652577, 1.189207115002721, 1.2968395546510096, 1.414213562373095,
      1.6817928305074288, 1.8340080864093422, 2, 5.65685424949238, 7.336032345637369, 8, 14.672064691274738,
      19.027313840043536, 0.00005596948505887885, 0.00006103515625, 0.00006655930985505723, 0.00007915280484930479,
      0.0004477558804710308, 0.0005806675366224224, 0.0060242610367497685, 0.007164094087536493, 0.0078125,
      0.012048522073499537, 0.013139006488339287, 0.014328188175072986, 0.015625, 0.01703918332289465,
      0.04819408829399815, 0.0681567332915786, 0.07432544468767006, 0.0810524721656881, 0.08838834764831843,
      0.0963881765879963, 0.1051120519067143, 0.11462550540058389, 0.125, 0.1363134665831572, 0.22925101080116778, 0.25,
      0.2726269331663144, 0.35355339059327373, 0.3855527063519852, 0.5452538663326288, 0.9170040432046711,
      1.0905077326652577, 1.189207115002721, 1.2968395546510096, 1.414213562373095, 1.6817928305074288,
      1.8340080864093422, 2, 2.1810154653305154, 5.65685424949238, 7.336032345637369, 8, 14.672064691274738,
      19.027313840043536, 20.749432874416154,
    ];

    let countVals = [
      0.02222222222222222, 0.08888888888888888, 0.06666666666666665, 0.02222222222222222, 0.02222222222222222,
      0.04444444444444444, 0.02222222222222222, 0.02222222222222222, 0.02222222222222222, 0.04444444444444444,
      0.04444444444444444, 0.02222222222222222, 0.04444444444444444, 0.06666666666666665, 0.04444444444444444,
      0.04444444444444444, 0.04444444444444444, 0.04444444444444444, 0.06666666666666665, 0.02222222222222222,
      0.02222222222222222, 0.02222222222222222, 0.02222222222222222, 0.1333333333333333, 0.17777777777777776,
      0.15555555555555553, 0.17777777777777776, 0.19999999999999998, 0.1111111111111111, 0.08888888888888888,
      0.04444444444444444, 0.06666666666666665, 0.02222222222222222, 0.04444444444444444, 0.04444444444444444,
      0.02222222222222222, 0.06666666666666665, 0.02222222222222222, 0.02222222222222222, 0.02222222222222222,
      0.04444444444444444, 0.06666666666666665, 0.04444444444444444, 0.06666666666666665, 0.04444444444444444,
      0.06666666666666665, 0.02222222222222222, 0.04444444444444444, 0.04444444444444444, 0.08888888888888888,
      0.1333333333333333, 0.08888888888888888, 0.02222222222222222, 0.11111111111111109, 0.04444444444444444,
      0.02222222222222222, 0.02222222222222222, 0.04444444444444444, 0.04444444444444444, 0.04444444444444444,
      0.02222222222222222, 0.04444444444444444, 0.04444444444444444, 0.02222222222222222, 0.02222222222222222,
      0.02222222222222222, 0.02222222222222222, 0.08888888888888888, 0.13333333333333333, 0.17777777777777776,
      0.17777777777777776, 0.17777777777777776, 0.17777777777777776, 0.06666666666666665, 0.04444444444444444,
      0.02222222222222222, 0.02222222222222222, 0.04444444444444444, 0.04444444444444444, 0.04444444444444444,
      0.02222222222222222, 0.02222222222222222, 0.02222222222222222, 0.06666666666666665, 0.06666666666666665,
      0.04444444444444444, 0.04444444444444444, 0.04444444444444444, 0.06666666666666665, 0.02222222222222222,
      0.02222222222222222, 0.04444444444444444, 0.06666666666666665, 0.06666666666666665, 0.1333333333333333,
      0.04444444444444444, 0.02222222222222222,
    ];

    expect(
      getHistogramFields(
        toDataFrame({
          meta: {
            type: DataFrameType.HeatmapCells,
          },
          fields: [
            { name: 'yMin', type: FieldType.number, values: yMinVals },
            { name: 'yMax', type: FieldType.number, values: yMaxVals },
            { name: 'count', type: FieldType.number, values: countVals },
          ],
        })
      )
    ).toMatchInlineSnapshot(`
      {
        "counts": [
          {
            "config": {},
            "name": "count",
            "type": "number",
            "values": [
              0.04444444444444444,
              0.19999999999999996,
              0.11111111111111109,
              0,
              0.04444444444444444,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0.04444444444444444,
              0,
              0,
              0.08888888888888888,
              0,
              0,
              0,
              0,
              0.02222222222222222,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0.02222222222222222,
              0.06666666666666665,
              0,
              0.08888888888888888,
              0.06666666666666665,
              0,
              0,
              0,
              0,
              0.06666666666666665,
              0.08888888888888888,
              0.08888888888888888,
              0.06666666666666665,
              0.06666666666666665,
              0,
              0,
              0,
              0.04444444444444444,
              0,
              0,
              0.04444444444444444,
              0,
              0.06666666666666665,
              0,
              0,
              0.04444444444444444,
              0.02222222222222222,
              0.02222222222222222,
              0.02222222222222222,
              0.22222222222222218,
              0.3111111111111111,
              0.33333333333333326,
              0.3555555555555555,
              0.37777777777777777,
              0.28888888888888886,
              0.15555555555555553,
              0.08888888888888888,
              0.08888888888888888,
              0,
              0,
              0,
              0,
              0,
              0.04444444444444444,
              0.08888888888888888,
              0.08888888888888888,
              0,
              0.02222222222222222,
              0.11111111111111109,
              0.04444444444444444,
              0,
              0,
              0,
              0.04444444444444444,
              0,
              0,
              0,
              0,
              0,
              0.04444444444444444,
              0,
              0.11111111111111109,
              0.1333333333333333,
              0.08888888888888888,
              0.11111111111111109,
              0,
              0.08888888888888888,
              0.1333333333333333,
              0.04444444444444444,
              0.02222222222222222,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0.08888888888888888,
              0,
              0,
              0.11111111111111109,
              0.15555555555555553,
              0,
              0,
              0,
              0,
              0,
              0,
              0.2666666666666666,
              0,
              0,
              0.1333333333333333,
              0.02222222222222222,
            ],
          },
        ],
        "xMax": {
          "config": {},
          "name": "xMax",
          "type": "number",
          "values": [
            0.00005596948505887885,
            0.00006103515625,
            0.00006655930985505723,
            0.0000725834420778028,
            0.00007915280484930479,
            0.00008631674575031098,
            0.00009412907869921515,
            0.00010264848819015071,
            0.00011193897011775773,
            0.00012207031250000003,
            0.0001331186197101145,
            0.00014516688415560565,
            0.00015830560969860963,
            0.00017263349150062202,
            0.00018825815739843035,
            0.00020529697638030147,
            0.00022387794023551551,
            0.0002441406250000001,
            0.00026623723942022904,
            0.00029033376831121135,
            0.0003166112193972193,
            0.0003452669830012441,
            0.00037651631479686075,
            0.00041059395276060306,
            0.0004477558804710308,
            0.00048828124999999995,
            0.0005324744788404577,
            0.0005806675366224224,
            0.0006332224387944383,
            0.0006905339660024879,
            0.0007530326295937212,
            0.0008211879055212057,
            0.0008955117609420616,
            0.0009765624999999999,
            0.0010649489576809155,
            0.0011613350732448445,
            0.0012664448775888764,
            0.0013810679320049755,
            0.0015060652591874421,
            0.0016423758110424111,
            0.0017910235218841235,
            0.001953125,
            0.0021298979153618314,
            0.0023226701464896895,
            0.002532889755177753,
            0.0027621358640099515,
            0.0030121305183748847,
            0.0032847516220848227,
            0.0035820470437682474,
            0.003906250000000001,
            0.004259795830723664,
            0.004645340292979381,
            0.005065779510355508,
            0.005524271728019902,
            0.0060242610367497685,
            0.0065695032441696445,
            0.007164094087536493,
            0.0078125,
            0.008519591661447326,
            0.009290680585958758,
            0.010131559020711013,
            0.011048543456039806,
            0.012048522073499537,
            0.013139006488339287,
            0.014328188175072986,
            0.015625,
            0.01703918332289465,
            0.018581361171917516,
            0.020263118041422026,
            0.02209708691207961,
            0.024097044146999074,
            0.026278012976678578,
            0.028656376350145975,
            0.03125,
            0.0340783666457893,
            0.03716272234383503,
            0.04052623608284405,
            0.04419417382415922,
            0.04819408829399815,
            0.05255602595335715,
            0.057312752700291944,
            0.0625,
            0.0681567332915786,
            0.07432544468767006,
            0.0810524721656881,
            0.08838834764831843,
            0.0963881765879963,
            0.1051120519067143,
            0.11462550540058389,
            0.125,
            0.1363134665831572,
            0.14865088937534013,
            0.1621049443313762,
            0.1767766952966369,
            0.19277635317599262,
            0.21022410381342865,
            0.22925101080116778,
            0.25,
            0.2726269331663144,
            0.29730177875068026,
            0.3242098886627524,
            0.35355339059327373,
            0.3855527063519852,
            0.42044820762685725,
            0.4585020216023356,
            0.5,
            0.5452538663326288,
            0.5946035575013605,
            0.6484197773255048,
            0.7071067811865476,
            0.7711054127039705,
            0.8408964152537146,
            0.9170040432046711,
            0.9999999999999999,
            1.0905077326652577,
            1.189207115002721,
            1.2968395546510096,
            1.414213562373095,
            1.5422108254079407,
            1.6817928305074288,
            1.8340080864093422,
            2,
            2.1810154653305154,
            2.378414230005442,
            2.5936791093020193,
            2.8284271247461903,
            3.084421650815882,
            3.3635856610148585,
            3.6680161728186853,
            4.000000000000001,
            4.362030930661032,
            4.756828460010886,
            5.18735821860404,
            5.65685424949238,
            6.168843301631763,
            6.727171322029716,
            7.336032345637369,
            8,
            8.724061861322062,
            9.513656920021768,
            10.374716437208077,
            11.313708498984761,
            12.337686603263528,
            13.454342644059434,
            14.672064691274738,
            15.999999999999998,
            17.44812372264412,
            19.027313840043536,
            20.749432874416154,
          ],
        },
        "xMin": {
          "config": {},
          "name": "xMin",
          "type": "number",
          "values": [
            0.00005132424409507534,
            0.00005596948505887885,
            0.00006103515625,
            0.00006655930985505723,
            0.0000725834420778028,
            0.00007915280484930479,
            0.00008631674575031098,
            0.00009412907869921515,
            0.00010264848819015071,
            0.00011193897011775773,
            0.00012207031250000003,
            0.0001331186197101145,
            0.00014516688415560565,
            0.00015830560969860963,
            0.00017263349150062202,
            0.00018825815739843035,
            0.00020529697638030147,
            0.00022387794023551551,
            0.0002441406250000001,
            0.00026623723942022904,
            0.00029033376831121135,
            0.0003166112193972193,
            0.0003452669830012441,
            0.00037651631479686075,
            0.00041059395276060273,
            0.0004477558804710308,
            0.00048828124999999995,
            0.0005324744788404579,
            0.0005806675366224224,
            0.0006332224387944383,
            0.0006905339660024879,
            0.0007530326295937212,
            0.0008211879055212055,
            0.0008955117609420616,
            0.0009765624999999999,
            0.0010649489576809155,
            0.0011613350732448445,
            0.0012664448775888764,
            0.0013810679320049755,
            0.0015060652591874421,
            0.0016423758110424111,
            0.0017910235218841235,
            0.001953125,
            0.0021298979153618314,
            0.0023226701464896895,
            0.002532889755177753,
            0.0027621358640099515,
            0.0030121305183748847,
            0.0032847516220848227,
            0.0035820470437682474,
            0.003906250000000001,
            0.004259795830723664,
            0.004645340292979381,
            0.005065779510355506,
            0.005524271728019902,
            0.0060242610367497685,
            0.006569503244169644,
            0.007164094087536493,
            0.007812499999999999,
            0.008519591661447324,
            0.009290680585958756,
            0.010131559020711011,
            0.011048543456039804,
            0.012048522073499537,
            0.013139006488339287,
            0.014328188175072986,
            0.015625,
            0.01703918332289465,
            0.018581361171917516,
            0.020263118041422026,
            0.022097086912079608,
            0.024097044146999074,
            0.026278012976678578,
            0.028656376350145972,
            0.031249999999999997,
            0.0340783666457893,
            0.03716272234383503,
            0.04052623608284405,
            0.044194173824159216,
            0.04819408829399815,
            0.05255602595335715,
            0.057312752700291944,
            0.0625,
            0.0681567332915786,
            0.07432544468767006,
            0.0810524721656881,
            0.08838834764831843,
            0.0963881765879963,
            0.1051120519067143,
            0.11462550540058389,
            0.125,
            0.1363134665831572,
            0.14865088937534013,
            0.1621049443313762,
            0.1767766952966369,
            0.19277635317599262,
            0.2102241038134286,
            0.22925101080116778,
            0.25,
            0.2726269331663144,
            0.29730177875068026,
            0.3242098886627524,
            0.35355339059327373,
            0.3855527063519852,
            0.42044820762685725,
            0.4585020216023356,
            0.5,
            0.5452538663326288,
            0.5946035575013605,
            0.6484197773255048,
            0.7071067811865476,
            0.7711054127039705,
            0.8408964152537144,
            0.9170040432046711,
            1,
            1.0905077326652577,
            1.189207115002721,
            1.2968395546510096,
            1.4142135623730951,
            1.5422108254079407,
            1.6817928305074288,
            1.8340080864093422,
            2,
            2.1810154653305154,
            2.378414230005442,
            2.5936791093020193,
            2.8284271247461903,
            3.084421650815882,
            3.3635856610148585,
            3.6680161728186853,
            4.000000000000001,
            4.362030930661032,
            4.756828460010886,
            5.187358218604039,
            5.656854249492381,
            6.168843301631764,
            6.727171322029715,
            7.336032345637369,
            7.999999999999999,
            8.72406186132206,
            9.513656920021766,
            10.374716437208075,
            11.31370849898476,
            12.337686603263526,
            13.45434264405943,
            14.672064691274738,
            15.999999999999998,
            17.448123722644123,
            19.027313840043536,
          ],
        },
      }
    `);
  });

  it('should prevent excessive densification when sparse histogram has large gaps', () => {
    const result = getHistogramFields(
      toDataFrame({
        meta: {
          type: DataFrameType.HeatmapCells,
        },
        fields: [
          { name: 'yMin', type: FieldType.number, values: [0.001, 1000] },
          { name: 'yMax', type: FieldType.number, values: [0.00101, 1010] },
          { name: 'count', type: FieldType.number, values: [10, 20] },
        ],
      })
    );

    expect(result).toBeDefined();
    expect(result!.counts[0].values.length).toBeLessThanOrEqual(1001);
  });

  it('should handle multiple observed buckets when hitting densification limit', () => {
    const result = getHistogramFields(
      toDataFrame({
        meta: {
          type: DataFrameType.HeatmapCells,
        },
        fields: [
          { name: 'yMin', type: FieldType.number, values: [0.001, 1000, 2000] },
          { name: 'yMax', type: FieldType.number, values: [0.00101, 1010, 2020] },
          { name: 'count', type: FieldType.number, values: [10, 20, 30] },
        ],
      })
    );

    expect(result).toBeDefined();
    expect(result!.counts[0].values.every((v) => !isNaN(v))).toBe(true);
  });

  it.each(['yMin', 'yMax', 'count'])('returns undefined for heatmap-cells frames without a %s field', (missing) => {
    const fields = [
      { name: 'xMin', type: FieldType.time, values: [1000, 1000, 2000, 2000] },
      { name: 'yMin', type: FieldType.number, values: [1, 2, 1, 2] },
      { name: 'yMax', type: FieldType.number, values: [2, 4, 2, 4] },
      { name: 'count', type: FieldType.number, values: [1, 2, 3, 4] },
    ].filter((field) => field.name !== missing);

    const result = getHistogramFields(toDataFrame({ meta: { type: DataFrameType.HeatmapCells }, fields }));

    expect(result).toBeUndefined();
  });

  it('reads heatmap-cells frames that have yMin, yMax and count fields', () => {
    const result = getHistogramFields(
      toDataFrame({
        meta: { type: DataFrameType.HeatmapCells },
        fields: [
          { name: 'xMin', type: FieldType.time, values: [1000, 1000, 2000, 2000] },
          { name: 'yMin', type: FieldType.number, values: [1, 2, 1, 2] },
          { name: 'yMax', type: FieldType.number, values: [2, 4, 2, 4] },
          { name: 'count', type: FieldType.number, values: [1, 2, 3, 4] },
        ],
      })
    );

    expect(result).toBeDefined();
  });
});

describe('joinHistograms', () => {
  type TestHistogram = {
    xMin: number[];
    xMax: number[];
    counts: number[][];
  };

  function toField(name: string, values: number[]): Field {
    return {
      config: {},
      name,
      type: FieldType.number,
      values,
    };
  }

  function testHistogramToHistogram(test: TestHistogram): HistogramFields {
    return {
      xMin: toField('xMin', test.xMin),
      xMax: toField('xMax', test.xMax),
      counts: test.counts.map((values) => toField(`count`, values)),
    };
  }

  type TestCase = {
    name: string;
    histograms: TestHistogram[];
    expected: TestHistogram;
  };

  const testCases: TestCase[] = [
    {
      name: 'just one histogram',
      histograms: [
        {
          xMin: [1, 2, 3],
          xMax: [2, 3, 4],
          counts: [[1, 2, 3]],
        },
      ],
      expected: {
        xMin: [1, 2, 3],
        xMax: [2, 3, 4],
        counts: [[1, 2, 3]],
      },
    },
    {
      name: 'two histograms with same bucket sizes',
      histograms: [
        {
          xMin: [1, 3, 4],
          xMax: [2, 4, 5],
          counts: [[1, 2, 3]],
        },
        {
          xMin: [1, 3, 4],
          xMax: [2, 4, 5],
          counts: [[4, 5, 6]],
        },
      ],
      expected: {
        xMin: [1, 3, 4],
        xMax: [2, 4, 5],
        counts: [
          [1, 2, 3],
          [4, 5, 6],
        ],
      },
    },
    {
      name: 'two histograms with same bucket sizes but counts in some different buckets',
      histograms: [
        {
          xMin: [1, 3, 4],
          xMax: [2, 4, 5],
          counts: [[1, 2, 3]],
        },
        {
          xMin: [2, 3, 6],
          xMax: [3, 4, 7],
          counts: [[4, 5, 6]],
        },
      ],
      expected: {
        xMin: [1, 2, 3, 4, 6],
        xMax: [2, 3, 4, 5, 7],
        counts: [
          [1, 0, 2, 3, 0],
          [0, 4, 5, 0, 6],
        ],
      },
    },
  ];

  testCases.forEach((tc) => {
    it(tc.name, () => {
      const result = joinHistograms(tc.histograms.map(testHistogramToHistogram));

      expect({
        xMin: result.xMin.values,
        xMax: result.xMax.values,
        counts: result.counts.map((f) => f.values),
      }).toEqual(tc.expected);
    });
  });
});
