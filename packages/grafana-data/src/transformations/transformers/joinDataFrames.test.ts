import { toDataFrame } from '../../dataframe/processDataFrame';
import { getFieldDisplayName } from '../../field/fieldState';
import { type DataFrame, FieldType } from '../../types/dataFrame';
import { mockTransformationsRegistry } from '../../utils/tests/mockTransformationsRegistry';
import { fieldMatchers } from '../matchers';
import { FieldMatcherID } from '../matchers/ids';

import { calculateFieldTransformer } from './calculateField';
import { isLikelyAscendingVector, joinDataFrames } from './joinDataFrames';
import { JoinMode } from './joinShared';

describe('align frames', () => {
  beforeAll(() => {
    mockTransformationsRegistry([calculateFieldTransformer]);
  });

  describe('by first time field', () => {
    const series1 = toDataFrame({
      fields: [
        { name: 'TheTime', type: FieldType.time, values: [1000, 2000] },
        { name: 'A', type: FieldType.number, values: [1, 100] },
      ],
    });
    const series2 = toDataFrame({
      fields: [
        { name: '_time', type: FieldType.time, values: [1000, 1500, 2000] },
        { name: 'A', type: FieldType.number, values: [2, 20, 200] },
        { name: 'B', type: FieldType.number, values: [3, 30, 300] },
        { name: 'C', type: FieldType.string, values: ['first', 'second', 'third'] },
      ],
    });

    // the following does not work for tabular joins where the joined on field value is duplicated
    // the time will never have a duplicated time which is joined on
    it('should perform an outer join - as expected on time series data', () => {
      const out = joinDataFrames({ frames: [series1, series2] })!;
      expect(
        out.fields.map((f) => ({
          name: f.name,
          values: f.values,
        }))
      ).toMatchInlineSnapshot(`
        [
          {
            "name": "TheTime",
            "values": [
              1000,
              1500,
              2000,
            ],
          },
          {
            "name": "A",
            "values": [
              1,
              undefined,
              100,
            ],
          },
          {
            "name": "A",
            "values": [
              2,
              20,
              200,
            ],
          },
          {
            "name": "B",
            "values": [
              3,
              30,
              300,
            ],
          },
          {
            "name": "C",
            "values": [
              "first",
              "second",
              "third",
            ],
          },
        ]
      `);
    });

    it('should perform an inner join - as expected on time series data', () => {
      const out = joinDataFrames({ frames: [series1, series2], mode: JoinMode.inner })!;
      expect(
        out.fields.map((f) => ({
          name: f.name,
          values: f.values,
        }))
      ).toMatchInlineSnapshot(`
        [
          {
            "name": "TheTime",
            "values": [
              1000,
              2000,
            ],
          },
          {
            "name": "A",
            "values": [
              1,
              100,
            ],
          },
          {
            "name": "A",
            "values": [
              2,
              200,
            ],
          },
          {
            "name": "B",
            "values": [
              3,
              300,
            ],
          },
          {
            "name": "C",
            "values": [
              "first",
              "third",
            ],
          },
        ]
      `);
    });
  });

  describe('join tabular data by chosen field', () => {
    // join on gender where there are multiple values, duplicate values which can increase the rows

    const tableData1 = toDataFrame({
      fields: [
        {
          name: 'gender',
          type: FieldType.string,
          values: ['NON-BINARY', 'MALE', 'MALE', 'FEMALE', 'FEMALE', 'NON-BINARY', 'COW'],
        },
        {
          name: 'day',
          type: FieldType.string,
          values: ['Wednesday', 'Tuesday', 'Monday', 'Wednesday', 'Tuesday', 'Monday', 'Monday'],
        },
        { name: 'count', type: FieldType.number, values: [18, 72, 13, 17, 71, 7, 1] },
      ],
    });
    const tableData2 = toDataFrame({
      fields: [
        { name: 'gender', type: FieldType.string, values: ['MALE', 'NON-BINARY', 'FEMALE', 'DOG'] },
        { name: 'count', type: FieldType.number, values: [103, 95, 201, 6] },
      ],
    });

    it('should perform an outer join with duplicated values to join on - as expected for tabular data', () => {
      const out = joinDataFrames({
        frames: [tableData1, tableData2],
        joinBy: fieldMatchers.get(FieldMatcherID.byName).get('gender'),
        mode: JoinMode.outerTabular,
      })!;
      expect(
        out.fields.map((f) => ({
          name: f.name,
          values: f.values,
        }))
      ).toMatchInlineSnapshot(`
        [
          {
            "name": "gender",
            "values": [
              "NON-BINARY",
              "MALE",
              "MALE",
              "FEMALE",
              "FEMALE",
              "NON-BINARY",
              "COW",
              "DOG",
            ],
          },
          {
            "name": "day",
            "values": [
              "Wednesday",
              "Tuesday",
              "Monday",
              "Wednesday",
              "Tuesday",
              "Monday",
              "Monday",
              null,
            ],
          },
          {
            "name": "count",
            "values": [
              18,
              72,
              13,
              17,
              71,
              7,
              1,
              null,
            ],
          },
          {
            "name": "count",
            "values": [
              95,
              103,
              103,
              201,
              201,
              95,
              null,
              6,
            ],
          },
        ]
      `);
    });

    it('should perform an inner join with duplicated values to join on - as expected for tabular data', () => {
      const out = joinDataFrames({
        frames: [tableData1, tableData2],
        joinBy: fieldMatchers.get(FieldMatcherID.byName).get('gender'),
        mode: JoinMode.inner,
      })!;
      expect(
        out.fields.map((f) => ({
          name: f.name,
          values: f.values,
        }))
      ).toMatchInlineSnapshot(`
        [
          {
            "name": "gender",
            "values": [
              "NON-BINARY",
              "MALE",
              "MALE",
              "FEMALE",
              "FEMALE",
              "NON-BINARY",
            ],
          },
          {
            "name": "day",
            "values": [
              "Wednesday",
              "Tuesday",
              "Monday",
              "Wednesday",
              "Tuesday",
              "Monday",
            ],
          },
          {
            "name": "count",
            "values": [
              18,
              72,
              13,
              17,
              71,
              7,
            ],
          },
          {
            "name": "count",
            "values": [
              95,
              103,
              103,
              201,
              201,
              95,
            ],
          },
        ]
      `);
    });

    it('should perform an inner join with empty values', () => {
      const out = joinDataFrames({
        frames: [
          toDataFrame({
            fields: [
              {
                name: 'A',
                type: FieldType.string,
                values: [],
              },
              {
                name: 'B',
                type: FieldType.string,
                values: [],
              },
            ],
          }),
          toDataFrame({
            fields: [
              {
                name: 'A',
                type: FieldType.string,
                values: [],
              },
              {
                name: 'C',
                type: FieldType.string,
                values: [],
              },
            ],
          }),
        ],
        joinBy: fieldMatchers.get(FieldMatcherID.byName).get('A'),
        mode: JoinMode.inner,
      })!;

      expect(
        out.fields.map((f) => ({
          name: f.name,
          values: f.values,
        }))
      ).toMatchInlineSnapshot(`
        [
          {
            "name": "A",
            "values": [],
          },
          {
            "name": "B",
            "values": [],
          },
          {
            "name": "C",
            "values": [],
          },
        ]
      `);
    });

    // Three non-empty frames exercise the iterative merge in joinTabular (the `for (ti = 1...)` loop):
    // the second merge re-joins frame3 against a left table that is itself a previously
    // cartesian-expanded join result, which is where the output-column index bookkeeping is most fragile.
    const f1 = toDataFrame({
      fields: [
        { name: 'key', type: FieldType.string, values: ['A', 'A', 'B', 'C'] },
        { name: 'l', type: FieldType.number, values: [1, 2, 3, 4] },
      ],
    });
    const f2 = toDataFrame({
      fields: [
        { name: 'key', type: FieldType.string, values: ['A', 'B', 'B', 'D'] },
        { name: 'm', type: FieldType.number, values: [10, 20, 30, 40] },
      ],
    });
    const f3 = toDataFrame({
      fields: [
        { name: 'key', type: FieldType.string, values: ['A', 'B', 'E'] },
        { name: 'r', type: FieldType.number, values: [100, 200, 300] },
      ],
    });

    it('should perform an outer join across three frames with duplicated join values', () => {
      const out = joinDataFrames({
        frames: [f1, f2, f3],
        joinBy: fieldMatchers.get(FieldMatcherID.byName).get('key'),
        mode: JoinMode.outerTabular,
      })!;
      expect(
        out.fields.map((f) => ({
          name: f.name,
          values: f.values,
        }))
      ).toEqual([
        { name: 'key', values: ['A', 'A', 'B', 'B', 'C', 'D', 'E'] },
        { name: 'l', values: [1, 2, 3, 3, 4, null, null] },
        { name: 'm', values: [10, 10, 20, 30, null, 40, null] },
        { name: 'r', values: [100, 100, 200, 200, null, null, 300] },
      ]);
    });

    it('should perform an inner join across three frames with duplicated join values', () => {
      const out = joinDataFrames({
        frames: [f1, f2, f3],
        joinBy: fieldMatchers.get(FieldMatcherID.byName).get('key'),
        mode: JoinMode.inner,
      })!;
      expect(
        out.fields.map((f) => ({
          name: f.name,
          values: f.values,
        }))
      ).toEqual([
        { name: 'key', values: ['A', 'A', 'B', 'B'] },
        { name: 'l', values: [1, 2, 3, 3] },
        { name: 'm', values: [10, 10, 20, 30] },
        { name: 'r', values: [100, 100, 200, 200] },
      ]);
    });

    // A null/undefined value in the join column exercises the `v == null` branch in joinTabular:
    // for outer joins the row is carried as an unmatched-left row; for inner joins it is dropped.
    const nullKeyLeft = toDataFrame({
      fields: [
        { name: 'key', type: FieldType.string, values: ['A', null, 'B'] },
        { name: 'l', type: FieldType.number, values: [1, 2, 3] },
      ],
    });
    const nullKeyRight = toDataFrame({
      fields: [
        { name: 'key', type: FieldType.string, values: ['A', 'B'] },
        { name: 'r', type: FieldType.number, values: [10, 20] },
      ],
    });

    it('should carry a null join value as an unmatched-left row for outer tabular joins', () => {
      const out = joinDataFrames({
        frames: [nullKeyLeft, nullKeyRight],
        joinBy: fieldMatchers.get(FieldMatcherID.byName).get('key'),
        mode: JoinMode.outerTabular,
      })!;
      expect(
        out.fields.map((f) => ({
          name: f.name,
          values: f.values,
        }))
      ).toEqual([
        { name: 'key', values: ['A', 'B', null] },
        { name: 'l', values: [1, 3, 2] },
        { name: 'r', values: [10, 20, null] },
      ]);
    });

    it('should drop a null join value for inner tabular joins', () => {
      const out = joinDataFrames({
        frames: [nullKeyLeft, nullKeyRight],
        joinBy: fieldMatchers.get(FieldMatcherID.byName).get('key'),
        mode: JoinMode.inner,
      })!;
      expect(
        out.fields.map((f) => ({
          name: f.name,
          values: f.values,
        }))
      ).toEqual([
        { name: 'key', values: ['A', 'B'] },
        { name: 'l', values: [1, 3] },
        { name: 'r', values: [10, 20] },
      ]);
    });
  });

  it('unsorted input keep indexes', () => {
    //----------
    const series1 = toDataFrame({
      fields: [
        { name: 'TheTime', type: FieldType.time, values: [1000, 2000, 1500] },
        { name: 'A1', type: FieldType.number, values: [1, 2, 15] },
      ],
    });

    const series3 = toDataFrame({
      fields: [
        { name: 'Time', type: FieldType.time, values: [2000, 1000] },
        { name: 'A2', type: FieldType.number, values: [2, 1] },
      ],
    });

    let out = joinDataFrames({ frames: [series1, series3], keepOriginIndices: true })!;
    expect(
      out.fields.map((f) => ({
        name: f.name,
        values: f.values,
        state: f.state,
      }))
    ).toMatchInlineSnapshot(`
      [
        {
          "name": "TheTime",
          "state": {
            "origin": {
              "fieldIndex": 0,
              "frameIndex": 0,
            },
          },
          "values": [
            1000,
            1500,
            2000,
          ],
        },
        {
          "name": "A1",
          "state": {
            "origin": {
              "fieldIndex": 1,
              "frameIndex": 0,
            },
          },
          "values": [
            1,
            15,
            2,
          ],
        },
        {
          "name": "A2",
          "state": {
            "origin": {
              "fieldIndex": 1,
              "frameIndex": 1,
            },
          },
          "values": [
            1,
            undefined,
            2,
          ],
        },
      ]
    `);

    // Fast path still adds origin indecies
    out = joinDataFrames({ frames: [series1], keepOriginIndices: true })!;
    expect(
      out.fields.map((f) => ({
        name: f.name,
        state: f.state,
      }))
    ).toMatchInlineSnapshot(`
      [
        {
          "name": "TheTime",
          "state": {
            "origin": {
              "fieldIndex": 0,
              "frameIndex": 0,
            },
          },
        },
        {
          "name": "A1",
          "state": {
            "origin": {
              "fieldIndex": 1,
              "frameIndex": 0,
            },
          },
        },
      ]
    `);
  });

  it('sort single frame as index zero', () => {
    const series1 = toDataFrame({
      fields: [
        { name: 'A1', type: FieldType.number, values: [1, 22, 15] },
        { name: 'TheTime', type: FieldType.time, values: [6000, 2000, 1500] },
      ],
    });

    const out = joinDataFrames({ frames: [series1], keepOriginIndices: true })!;
    expect(
      out.fields.map((f) => ({
        name: f.name,
        values: f.values,
      }))
    ).toMatchInlineSnapshot(`
      [
        {
          "name": "TheTime",
          "values": [
            1500,
            2000,
            6000,
          ],
        },
        {
          "name": "A1",
          "values": [
            15,
            22,
            1,
          ],
        },
      ]
    `);
  });

  it('maintains naming convention after join', () => {
    const series1 = toDataFrame({
      name: 'Muta',
      fields: [
        { name: 'Time', type: FieldType.time, values: [1000, 2000] },
        { name: 'Value', type: FieldType.number, values: [1, 100] },
      ],
    });
    expect(getFieldDisplayNames([series1])).toMatchInlineSnapshot(`
      [
        "Time",
        "Muta",
      ]
    `);
    expect(getFieldNames([series1])).toMatchInlineSnapshot(`
      [
        "Time",
        "Value",
      ]
    `);

    const series2 = toDataFrame({
      name: 'Muta',
      fields: [
        { name: 'Time', type: FieldType.time, values: [1000] },
        { name: 'Value', type: FieldType.number, values: [150] },
      ],
    });
    expect(getFieldDisplayNames([series2])).toMatchInlineSnapshot(`
      [
        "Time",
        "Muta",
      ]
    `);
    expect(getFieldNames([series2])).toMatchInlineSnapshot(`
      [
        "Time",
        "Value",
      ]
    `);

    const out = joinDataFrames({ frames: [series1, series2] })!;
    expect(getFieldDisplayNames([out])).toMatchInlineSnapshot(`
      [
        "Time",
        "Muta 1",
        "Muta 2",
      ]
    `);
    expect(getFieldNames([out])).toMatchInlineSnapshot(`
      [
        "Time",
        "Muta",
        "Muta",
      ]
    `);
  });

  it('add frame.name as field.labels.name only when field.labels.name does not exist', () => {
    const series1 = toDataFrame({
      name: 'Frame A',
      fields: [
        { name: 'Time', type: FieldType.time, values: [1000, 2000] },
        { name: 'Metric 1', type: FieldType.number, values: [1, 100], labels: { name: 'bar' } },
      ],
    });

    const series2 = toDataFrame({
      name: 'Frame B',
      fields: [
        { name: 'Time', type: FieldType.time, values: [1000] },
        { name: 'Metric 2', type: FieldType.number, values: [150] },
      ],
    });

    const series3 = toDataFrame({
      name: 'Frame C',
      fields: [
        { name: 'Time', type: FieldType.time, values: [1000] },
        { name: 'Value', type: FieldType.number, values: [150] }, // weird that in this "Value" case it doesnt get moved into field.labels.name
      ],
    });

    const out = joinDataFrames({ frames: [series1, series2, series3] })!;

    expect(out.fields[1].labels).toEqual({ name: 'bar' });
    expect(out.fields[2].labels).toEqual({ name: 'Frame B' });
    expect(out.fields[3].labels).toEqual({});
  });

  it('supports duplicate times', () => {
    //----------
    // NOTE!!!
    // * ideally we would *keep* duplicate fields
    //----------
    const series1 = toDataFrame({
      fields: [
        { name: 'TheTime', type: FieldType.time, values: [1000, 2000] },
        { name: 'A', type: FieldType.number, values: [1, 100] },
      ],
    });

    const series3 = toDataFrame({
      fields: [
        { name: 'Time', type: FieldType.time, values: [1000, 1000, 1000] },
        { name: 'A', type: FieldType.number, values: [2, 20, 200] },
      ],
    });

    const out = joinDataFrames({ frames: [series1, series3] })!;
    expect(
      out.fields.map((f) => ({
        name: f.name,
        values: f.values,
      }))
    ).toMatchInlineSnapshot(`
      [
        {
          "name": "TheTime",
          "values": [
            1000,
            2000,
          ],
        },
        {
          "name": "A",
          "values": [
            1,
            100,
          ],
        },
        {
          "name": "A",
          "values": [
            200,
            undefined,
          ],
        },
      ]
    `);
  });

  describe('handles empty tables (no frames match join field)', () => {
    it.each([JoinMode.outer, JoinMode.inner, JoinMode.outerTabular])(
      '%s join should not crash when no frames have the join field',
      (mode) => {
        const frame1 = toDataFrame({
          fields: [
            { name: 'time', type: FieldType.time, values: [1000, 2000] },
            { name: 'A', type: FieldType.number, values: [1, 2] },
          ],
        });
        const frame2 = toDataFrame({
          fields: [
            { name: 'time', type: FieldType.time, values: [1000, 3000] },
            { name: 'B', type: FieldType.number, values: [3, 4] },
          ],
        });

        const out = joinDataFrames({
          frames: [frame1, frame2],
          joinBy: fieldMatchers.get(FieldMatcherID.byName).get('nonexistent_field'),
          mode,
        });

        expect(out).toBeDefined();
        expect(out!.length).toBe(0);
      }
    );
  });

  describe('inner joins with frames that cannot participate', () => {
    // An inner join only yields rows present in every input, so a frame that cannot be joined at
    // all -- because it has no fields, or none matching the join field -- leaves nothing to match
    // against and the result must be empty. Outer joins keep dropping such frames instead, so that
    // one unrelated series in a panel cannot blank out the whole visualization.
    const joinByGA = fieldMatchers.get(FieldMatcherID.byName).get('GA');

    const measurements = toDataFrame({
      refId: 'A',
      fields: [
        { name: 'GA', type: FieldType.string, values: ['a', 'b'] },
        { name: 'Val', type: FieldType.number, values: [1, 2] },
      ],
    });
    const lookup = toDataFrame({
      refId: 'B',
      fields: [
        { name: 'GA', type: FieldType.string, values: ['a', 'b'] },
        { name: 'GA_TEXT', type: FieldType.string, values: ['Alpha', 'Beta'] },
      ],
    });
    const otherLookup = toDataFrame({
      refId: 'C',
      fields: [
        { name: 'PA', type: FieldType.string, values: ['x', 'y'] },
        { name: 'PA_TEXT', type: FieldType.string, values: ['Ex', 'Why'] },
      ],
    });

    it('should return no rows when one of several frames is missing the join field', () => {
      const out = joinDataFrames({
        frames: [measurements, lookup, otherLookup],
        joinBy: joinByGA,
        mode: JoinMode.inner,
      })!;

      expect(out.length).toBe(0);
      expect(out.fields.map((f) => ({ name: f.name, values: f.values }))).toEqual([
        { name: 'GA', values: [] },
        { name: 'Val', values: [] },
        { name: 'GA_TEXT', values: [] },
      ]);
    });

    // Only one frame can be joined, so joinTabular's merge loop never runs and previously returned
    // that frame's rows verbatim -- an inner join that matched nothing yet output everything.
    it('should return no rows when only one frame has the join field', () => {
      const out = joinDataFrames({
        frames: [otherLookup, lookup],
        joinBy: joinByGA,
        mode: JoinMode.inner,
      })!;

      expect(out.length).toBe(0);
      expect(out.fields.map((f) => ({ name: f.name, values: f.values }))).toEqual([
        { name: 'GA', values: [] },
        { name: 'GA_TEXT', values: [] },
      ]);
    });

    it('should return no rows when a frame has no fields at all', () => {
      const out = joinDataFrames({
        frames: [toDataFrame({ refId: 'A', fields: [] }), lookup],
        joinBy: joinByGA,
        mode: JoinMode.inner,
      })!;

      expect(out.length).toBe(0);
      expect(out.fields.map((f) => ({ name: f.name, values: f.values }))).toEqual([
        { name: 'GA', values: [] },
        { name: 'GA_TEXT', values: [] },
      ]);
    });

    // A query that returns nothing often drops the join field along with its rows -- e.g. Prometheus
    // emits only Time/Value columns for an empty result, with no label columns to join on.
    it('should return no rows when an empty frame between two joinable frames lacks the join field', () => {
      const emptyResult = toDataFrame({
        refId: 'B',
        fields: [
          { name: 'Time', type: FieldType.time, values: [] },
          { name: 'Value', type: FieldType.number, values: [] },
        ],
      });

      const out = joinDataFrames({
        frames: [measurements, emptyResult, lookup],
        joinBy: joinByGA,
        mode: JoinMode.inner,
      })!;

      expect(out.length).toBe(0);
      expect(out.fields.map((f) => ({ name: f.name, values: f.values }))).toEqual([
        { name: 'GA', values: [] },
        { name: 'Val', values: [] },
        { name: 'GA_TEXT', values: [] },
      ]);
    });

    // A lone frame is handled by its own code path, but the rule is the same at every arity: with no
    // field to join on there are no matching rows.
    it('should return no rows when the only frame is missing the join field', () => {
      const out = joinDataFrames({
        frames: [otherLookup],
        joinBy: joinByGA,
        mode: JoinMode.inner,
      })!;

      expect(out.length).toBe(0);
      expect(out.fields).toEqual([]);
    });

    // Panels join all of their series with an outer join and must still render a single series that
    // has no field to join by, so outer joins deliberately keep returning a lone frame untouched.
    it.each([JoinMode.outer, JoinMode.outerTabular])(
      '%s join should return a lone frame that is missing the join field untouched',
      (mode) => {
        const out = joinDataFrames({
          frames: [otherLookup],
          joinBy: joinByGA,
          mode,
        })!;

        expect(out.length).toBe(2);
        expect(out.fields.map((f) => ({ name: f.name, values: f.values }))).toEqual([
          { name: 'PA', values: ['x', 'y'] },
          { name: 'PA_TEXT', values: ['Ex', 'Why'] },
        ]);
      }
    );

    it.each([JoinMode.outer, JoinMode.outerTabular])(
      '%s join should keep dropping a frame that is missing the join field',
      (mode) => {
        const out = joinDataFrames({
          frames: [measurements, lookup, otherLookup],
          joinBy: joinByGA,
          mode,
        })!;

        expect(out.length).toBe(2);
        expect(out.fields.map((f) => ({ name: f.name, values: f.values }))).toEqual([
          { name: 'GA', values: ['a', 'b'] },
          { name: 'Val', values: [1, 2] },
          { name: 'GA_TEXT', values: ['Alpha', 'Beta'] },
        ]);
      }
    );
  });

  describe('check ascending data', () => {
    it('simple ascending', () => {
      const v = [1, 2, 3, 4, 5];
      expect(isLikelyAscendingVector(v)).toBeTruthy();
    });
    it('simple ascending with null', () => {
      const v = [null, 2, 3, 4, null];
      expect(isLikelyAscendingVector(v)).toBeTruthy();
    });
    it('single value', () => {
      const v = [null, null, null, 4, null];
      expect(isLikelyAscendingVector(v)).toBeTruthy();
      expect(isLikelyAscendingVector([4])).toBeTruthy();
      expect(isLikelyAscendingVector([])).toBeTruthy();
    });

    it('middle values', () => {
      const v = [null, null, 5, 4, null];
      expect(isLikelyAscendingVector(v)).toBeFalsy();
    });

    it('decending', () => {
      expect(isLikelyAscendingVector([7, 6, null])).toBeFalsy();
      expect(isLikelyAscendingVector([7, 8, 6])).toBeFalsy();
    });

    it('ascending first/last', () => {
      expect(isLikelyAscendingVector([10, 20, 30, 5, 15, 7, 43, 29, 11], 3)).toBeFalsy();
      expect(isLikelyAscendingVector([null, 10, 20, 30, 5, null, 15, 7, 43, 29, 11, null], 3)).toBeFalsy();
    });

    it('null stuffs', () => {
      expect(isLikelyAscendingVector([null, null, 1], 3)).toBeTruthy();
      expect(isLikelyAscendingVector([1, null, null], 3)).toBeTruthy();
      expect(isLikelyAscendingVector([null, null, null], 3)).toBeTruthy();
      expect(isLikelyAscendingVector([null, 1, null], 3)).toBeTruthy();
    });
  });

  describe('tolerance matching', () => {
    const seriesA = toDataFrame({
      fields: [
        { name: 'Time', type: FieldType.time, values: [1000, 2000, 3000, 4000] },
        { name: 'A', type: FieldType.number, values: [1, 2, 3, 4] },
      ],
    });
    const seriesB = toDataFrame({
      fields: [
        { name: 'Time', type: FieldType.time, values: [1000, 2000, 3001, 4001] },
        { name: 'B', type: FieldType.number, values: [10, 20, 30, 40] },
      ],
    });

    it.each([JoinMode.outer, JoinMode.inner, JoinMode.outerTabular])(
      '%s join aligns drifted timestamps within tolerance',
      (mode) => {
        const out = joinDataFrames({ frames: [seriesA, seriesB], mode, tolerance: 5 })!;
        expect(out.length).toBe(4);
        expect(out.fields.map((f) => ({ name: f.name, values: f.values }))).toEqual([
          { name: 'Time', values: [1000, 2000, 3000, 4000] },
          { name: 'A', values: [1, 2, 3, 4] },
          { name: 'B', values: [10, 20, 30, 40] },
        ]);
      }
    );

    it.each([JoinMode.inner, JoinMode.outerTabular])('%s preserves numeric and string key equality', (mode) => {
      const left = toDataFrame({
        fields: [
          { name: 'key', type: FieldType.number, values: [1] },
          { name: 'A', type: FieldType.number, values: [10] },
        ],
      });
      const right = toDataFrame({
        fields: [
          { name: 'key', type: FieldType.string, values: ['1'] },
          { name: 'B', type: FieldType.number, values: [20] },
        ],
      });
      const out = joinDataFrames({
        frames: [left, right],
        joinBy: fieldMatchers.get(FieldMatcherID.byName).get('key'),
        mode,
      })!;
      expect(out.fields.map((f) => f.values)).toEqual([[1], [10], [20]]);
    });

    it('keeps the only feasible key for a later point when tolerance windows overlap', () => {
      const left = toDataFrame({
        fields: [
          { name: 'Time', type: FieldType.time, values: [1000, 1008] },
          { name: 'A', type: FieldType.number, values: [1, 2] },
        ],
      });
      const right = toDataFrame({
        fields: [
          { name: 'Time', type: FieldType.time, values: [1005, 1010] },
          { name: 'B', type: FieldType.number, values: [10, 20] },
        ],
      });
      const out = joinDataFrames({ frames: [left, right], mode: JoinMode.outer, tolerance: 5 })!;
      expect(out.fields.map((f) => f.values)).toEqual([
        [1000, 1008],
        [1, 2],
        [10, 20],
      ]);
    });

    it('does not merge points outside tolerance', () => {
      const farSeries = toDataFrame({
        fields: [
          { name: 'Time', type: FieldType.time, values: [1000, 2010] },
          { name: 'B', type: FieldType.number, values: [10, 20] },
        ],
      });
      const out = joinDataFrames({ frames: [seriesA, farSeries], mode: JoinMode.inner, tolerance: 5 })!;
      expect(out.length).toBe(1);
      expect(out.fields.map((f) => ({ name: f.name, values: f.values }))).toEqual([
        { name: 'Time', values: [1000] },
        { name: 'A', values: [1] },
        { name: 'B', values: [10] },
      ]);
    });

    it('prioritizes exact matches over nearby drifted points in outer join', () => {
      const left = toDataFrame({
        fields: [
          { name: 'Time', type: FieldType.time, values: [1000, 2000] },
          { name: 'A', type: FieldType.number, values: [1, 2] },
        ],
      });
      const right = toDataFrame({
        fields: [
          { name: 'Time', type: FieldType.time, values: [1001, 1000] },
          { name: 'B', type: FieldType.number, values: [11, 10] },
        ],
      });
      const out = joinDataFrames({ frames: [left, right], mode: JoinMode.outer, tolerance: 5 })!;
      expect(out.fields.map((f) => ({ name: f.name, values: f.values }))).toEqual([
        { name: 'Time', values: [1000, 1001, 2000] },
        { name: 'A', values: [1, undefined, 2] },
        { name: 'B', values: [10, 11, undefined] },
      ]);
    });
  });
});

function getFieldDisplayNames(data: DataFrame[]): string[] {
  return data.flatMap((frame) => frame.fields.map((f) => getFieldDisplayName(f, frame, data)));
}

function getFieldNames(data: DataFrame[]): string[] {
  return data.flatMap((frame) => frame.fields.map((f) => f.name));
}
