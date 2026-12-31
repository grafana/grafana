import { toDataFrame } from '../../dataframe/processDataFrame';
import { FieldType } from '../../types/dataFrame';
import { type DataTransformerConfig } from '../../types/transformations';
import { mockTransformationsRegistry } from '../../utils/tests/mockTransformationsRegistry';
import { transformDataFrame } from '../transformDataFrame';

import { DataTransformerID } from './ids';
import { type JoinByFieldOptions, joinByFieldTransformer } from './joinByField';
import { JoinMode } from './joinShared';

describe('JOIN Transformer', () => {
  beforeAll(() => {
    mockTransformationsRegistry([joinByFieldTransformer]);
  });

  describe('outer join', () => {
    const everySecondSeries = toDataFrame({
      refId: 'A',
      name: 'even',
      fields: [
        { name: 'time', type: FieldType.time, values: [3000, 4000, 5000, 6000] },
        { name: 'temperature', type: FieldType.number, values: [10.3, 10.4, 10.5, 10.6] },
        { name: 'humidity', type: FieldType.number, values: [10000.3, 10000.4, 10000.5, 10000.6] },
      ],
    });

    const everyOtherSecondSeries = toDataFrame({
      refId: 'B',
      name: 'odd',
      fields: [
        { name: 'time', type: FieldType.time, values: [1000, 3000, 5000, 7000] },
        { name: 'temperature', type: FieldType.number, values: [11.1, 11.3, 11.5, 11.7] },
        { name: 'humidity', type: FieldType.number, values: [11000.1, 11000.3, 11000.5, 11000.7] },
      ],
    });

    it('joins by time field with defined refId', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.seriesToColumns,
        options: {
          byField: 'time',
        },
        refId: 'test',
      };

      await expect(transformDataFrame([cfg], [everySecondSeries, everyOtherSecondSeries])).toEmitValuesWith(
        (received) => {
          const data = received[0];
          const filtered = data[0];
          expect(filtered.refId).toBe('test');
          expect(filtered.fields).toMatchInlineSnapshot(`
            [
              {
                "config": {},
                "name": "time",
                "state": {},
                "type": "time",
                "values": [
                  1000,
                  3000,
                  4000,
                  5000,
                  6000,
                  7000,
                ],
              },
              {
                "config": {},
                "labels": {
                  "name": "even",
                },
                "name": "temperature",
                "state": {},
                "type": "number",
                "values": [
                  undefined,
                  10.3,
                  10.4,
                  10.5,
                  10.6,
                  undefined,
                ],
              },
              {
                "config": {},
                "labels": {
                  "name": "even",
                },
                "name": "humidity",
                "state": {},
                "type": "number",
                "values": [
                  undefined,
                  10000.3,
                  10000.4,
                  10000.5,
                  10000.6,
                  undefined,
                ],
              },
              {
                "config": {},
                "labels": {
                  "name": "odd",
                },
                "name": "temperature",
                "state": {},
                "type": "number",
                "values": [
                  11.1,
                  11.3,
                  undefined,
                  11.5,
                  undefined,
                  11.7,
                ],
              },
              {
                "config": {},
                "labels": {
                  "name": "odd",
                },
                "name": "humidity",
                "state": {},
                "type": "number",
                "values": [
                  11000.1,
                  11000.3,
                  undefined,
                  11000.5,
                  undefined,
                  11000.7,
                ],
              },
            ]
          `);
        }
      );
    });

    it('joins by temperature field with dynamic refId', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.seriesToColumns,
        options: {
          byField: 'temperature',
        },
      };

      await expect(transformDataFrame([cfg], [everySecondSeries, everyOtherSecondSeries])).toEmitValuesWith(
        (received) => {
          const data = received[0];
          const filtered = data[0];
          expect(filtered.refId).toBe('joinByField-A-B');
          expect(filtered.fields).toMatchInlineSnapshot(`
            [
              {
                "config": {},
                "name": "temperature",
                "state": {},
                "type": "number",
                "values": [
                  10.3,
                  10.4,
                  10.5,
                  10.6,
                  11.1,
                  11.3,
                  11.5,
                  11.7,
                ],
              },
              {
                "config": {},
                "labels": {
                  "name": "even",
                },
                "name": "time",
                "state": {
                  "multipleFrames": true,
                },
                "type": "time",
                "values": [
                  3000,
                  4000,
                  5000,
                  6000,
                  undefined,
                  undefined,
                  undefined,
                  undefined,
                ],
              },
              {
                "config": {},
                "labels": {
                  "name": "even",
                },
                "name": "humidity",
                "state": {},
                "type": "number",
                "values": [
                  10000.3,
                  10000.4,
                  10000.5,
                  10000.6,
                  undefined,
                  undefined,
                  undefined,
                  undefined,
                ],
              },
              {
                "config": {},
                "labels": {
                  "name": "odd",
                },
                "name": "time",
                "state": {
                  "multipleFrames": true,
                },
                "type": "time",
                "values": [
                  undefined,
                  undefined,
                  undefined,
                  undefined,
                  1000,
                  3000,
                  5000,
                  7000,
                ],
              },
              {
                "config": {},
                "labels": {
                  "name": "odd",
                },
                "name": "humidity",
                "state": {},
                "type": "number",
                "values": [
                  undefined,
                  undefined,
                  undefined,
                  undefined,
                  11000.1,
                  11000.3,
                  11000.5,
                  11000.7,
                ],
              },
            ]
          `);
        }
      );
    });

    it('joins by time field in reverse order', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.seriesToColumns,
        options: {
          byField: 'time',
        },
      };

      everySecondSeries.fields[0].values = everySecondSeries.fields[0].values.reverse();
      everySecondSeries.fields[1].values = everySecondSeries.fields[1].values.reverse();
      everySecondSeries.fields[2].values = everySecondSeries.fields[2].values.reverse();

      await expect(transformDataFrame([cfg], [everySecondSeries, everyOtherSecondSeries])).toEmitValuesWith(
        (received) => {
          const data = received[0];
          const filtered = data[0];
          expect(filtered.fields).toMatchInlineSnapshot(`
            [
              {
                "config": {},
                "name": "time",
                "state": {
                  "multipleFrames": true,
                },
                "type": "time",
                "values": [
                  1000,
                  3000,
                  4000,
                  5000,
                  6000,
                  7000,
                ],
              },
              {
                "config": {},
                "labels": {
                  "name": "even",
                },
                "name": "temperature",
                "state": {},
                "type": "number",
                "values": [
                  undefined,
                  10.3,
                  10.4,
                  10.5,
                  10.6,
                  undefined,
                ],
              },
              {
                "config": {},
                "labels": {
                  "name": "even",
                },
                "name": "humidity",
                "state": {},
                "type": "number",
                "values": [
                  undefined,
                  10000.3,
                  10000.4,
                  10000.5,
                  10000.6,
                  undefined,
                ],
              },
              {
                "config": {},
                "labels": {
                  "name": "odd",
                },
                "name": "temperature",
                "state": {},
                "type": "number",
                "values": [
                  11.1,
                  11.3,
                  undefined,
                  11.5,
                  undefined,
                  11.7,
                ],
              },
              {
                "config": {},
                "labels": {
                  "name": "odd",
                },
                "name": "humidity",
                "state": {},
                "type": "number",
                "values": [
                  11000.1,
                  11000.3,
                  undefined,
                  11000.5,
                  undefined,
                  11000.7,
                ],
              },
            ]
          `);
        }
      );
    });

    describe('Field names', () => {
      const seriesWithSameFieldAndDataFrameName = toDataFrame({
        name: 'temperature',
        fields: [
          { name: 'time', type: FieldType.time, values: [1000, 2000, 3000, 4000] },
          { name: 'temperature', type: FieldType.number, values: [1, 3, 5, 7] },
        ],
      });

      const seriesB = toDataFrame({
        name: 'B',
        fields: [
          { name: 'time', type: FieldType.time, values: [1000, 2000, 3000, 4000] },
          { name: 'temperature', type: FieldType.number, values: [2, 4, 6, 8] },
        ],
      });

      it('when dataframe and field share the same name then use the field name', async () => {
        const cfg: DataTransformerConfig<JoinByFieldOptions> = {
          id: DataTransformerID.seriesToColumns,
          options: {
            byField: 'time',
          },
        };

        await expect(transformDataFrame([cfg], [seriesWithSameFieldAndDataFrameName, seriesB])).toEmitValuesWith(
          (received) => {
            const data = received[0];
            const filtered = data[0];
            expect(filtered.fields).toMatchInlineSnapshot(`
              [
                {
                  "config": {},
                  "name": "time",
                  "state": {},
                  "type": "time",
                  "values": [
                    1000,
                    2000,
                    3000,
                    4000,
                  ],
                },
                {
                  "config": {},
                  "labels": {
                    "name": "temperature",
                  },
                  "name": "temperature",
                  "state": {},
                  "type": "number",
                  "values": [
                    1,
                    3,
                    5,
                    7,
                  ],
                },
                {
                  "config": {},
                  "labels": {
                    "name": "B",
                  },
                  "name": "temperature",
                  "state": {},
                  "type": "number",
                  "values": [
                    2,
                    4,
                    6,
                    8,
                  ],
                },
              ]
            `);
          }
        );
      });
    });

    it('joins if fields are missing', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.seriesToColumns,
        options: {
          byField: 'time',
        },
      };

      const frame1 = toDataFrame({
        name: 'A',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3] },
          { name: 'temperature', type: FieldType.number, values: [10, 11, 12] },
        ],
      });

      const frame2 = toDataFrame({
        name: 'B',
        fields: [],
      });

      const frame3 = toDataFrame({
        name: 'C',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3] },
          { name: 'temperature', type: FieldType.number, values: [20, 22, 24] },
        ],
      });

      await expect(transformDataFrame([cfg], [frame1, frame2, frame3])).toEmitValuesWith((received) => {
        const data = received[0];
        const filtered = data[0];
        expect(filtered.fields).toMatchInlineSnapshot(`
          [
            {
              "config": {},
              "name": "time",
              "state": {},
              "type": "time",
              "values": [
                1,
                2,
                3,
              ],
            },
            {
              "config": {},
              "labels": {
                "name": "A",
              },
              "name": "temperature",
              "state": {},
              "type": "number",
              "values": [
                10,
                11,
                12,
              ],
            },
            {
              "config": {},
              "labels": {
                "name": "C",
              },
              "name": "temperature",
              "state": {},
              "type": "number",
              "values": [
                20,
                22,
                24,
              ],
            },
          ]
        `);
      });
    });

    it('handles duplicate field name', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.seriesToColumns,
        options: {
          byField: 'time',
        },
      };

      const frame1 = toDataFrame({
        fields: [
          { name: 'time', type: FieldType.time, values: [1] },
          { name: 'temperature', type: FieldType.number, values: [10] },
        ],
      });

      const frame2 = toDataFrame({
        fields: [
          { name: 'time', type: FieldType.time, values: [1] },
          { name: 'temperature', type: FieldType.number, values: [20] },
        ],
      });

      await expect(transformDataFrame([cfg], [frame1, frame2])).toEmitValuesWith((received) => {
        const data = received[0];
        const filtered = data[0];
        expect(filtered.fields).toMatchInlineSnapshot(`
          [
            {
              "config": {},
              "name": "time",
              "state": {},
              "type": "time",
              "values": [
                1,
              ],
            },
            {
              "config": {},
              "labels": {},
              "name": "temperature",
              "state": {},
              "type": "number",
              "values": [
                10,
              ],
            },
            {
              "config": {},
              "labels": {},
              "name": "temperature",
              "state": {},
              "type": "number",
              "values": [
                20,
              ],
            },
          ]
        `);
      });
    });
  });

  describe('missing join field', () => {
    it('should not crash when byField does not exist in any frame', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.seriesToColumns,
        options: {
          byField: 'nonexistent_field',
          mode: JoinMode.outer,
        },
      };

      const frame1 = toDataFrame({
        fields: [
          { name: 'time', type: FieldType.time, values: [1000, 2000] },
          { name: 'value', type: FieldType.number, values: [1, 2] },
        ],
      });

      const frame2 = toDataFrame({
        fields: [
          { name: 'time', type: FieldType.time, values: [1000, 3000] },
          { name: 'value', type: FieldType.number, values: [3, 4] },
        ],
      });

      await expect(transformDataFrame([cfg], [frame1, frame2])).toEmitValuesWith((received) => {
        const data = received[0];
        expect(data).toBeDefined();
        expect(data.length).toBeGreaterThanOrEqual(1);
        expect(data[0].length).toBe(0);
      });
    });
  });

  describe('static refId', () => {
    const seriesA = toDataFrame({
      refId: 'A',
      fields: [
        { name: 'time', type: FieldType.time, values: [1000, 2000] },
        { name: 'temperature', type: FieldType.number, values: [10.3, 10.4] },
      ],
    });

    const seriesB = toDataFrame({
      refId: 'B',
      fields: [
        { name: 'time', type: FieldType.time, values: [1000, 3000] },
        { name: 'temperature', type: FieldType.number, values: [11.1, 11.3] },
      ],
    });

    const staticCfg: DataTransformerConfig<JoinByFieldOptions> = {
      id: DataTransformerID.seriesToColumns,
      options: { byField: 'time', mode: JoinMode.outer },
      refId: 'T-A',
    };

    it('keeps the static refId when the input shrinks from two frames to one', async () => {
      await expect(transformDataFrame([staticCfg], [seriesA, seriesB])).toEmitValuesWith((received) => {
        expect(received[0][0].refId).toBe('T-A');
      });

      // With one frame there is nothing to join, but a downstream byRefId filter is still
      // pointed at the static name and has to keep matching.
      await expect(transformDataFrame([staticCfg], [seriesA])).toEmitValuesWith((received) => {
        expect(received[0]).toHaveLength(1);
        expect(received[0][0].refId).toBe('T-A');
      });
    });

    it('leaves the passthrough frame alone when no static refId is set', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.seriesToColumns,
        options: { byField: 'time', mode: JoinMode.outer },
      };

      await expect(transformDataFrame([cfg], [seriesA])).toEmitValuesWith((received) => {
        expect(received[0][0]).toBe(seriesA);
      });
    });
  });

  describe('keepUnjoinedFrames', () => {
    // Star schema: one fact table holding two foreign keys, one lookup table per key.
    const fact = toDataFrame({
      refId: 'A',
      fields: [
        { name: 'GA', type: FieldType.string, values: ['a'] },
        { name: 'PA', type: FieldType.string, values: ['x'] },
        { name: 'Val', type: FieldType.number, values: [1] },
      ],
    });

    const lookupGA = toDataFrame({
      refId: 'B',
      fields: [
        { name: 'GA', type: FieldType.string, values: ['a'] },
        { name: 'GA_TEXT', type: FieldType.string, values: ['Alpha'] },
      ],
    });

    const lookupPA = toDataFrame({
      refId: 'C',
      fields: [
        { name: 'PA', type: FieldType.string, values: ['x'] },
        { name: 'PA_TEXT', type: FieldType.string, values: ['Ex'] },
      ],
    });

    const modes = [JoinMode.outer, JoinMode.outerTabular, JoinMode.inner];

    it.each(modes)('passes frames without the join field through untouched (%s)', async (mode) => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.joinByField,
        options: { byField: 'GA', mode, keepUnjoinedFrames: true },
      };

      await expect(transformDataFrame([cfg], [fact, lookupGA, lookupPA])).toEmitValuesWith((received) => {
        const data = received[0];
        expect(data).toHaveLength(2);
        // joined result comes first so panels default to it
        expect(data[0].fields.map((f) => f.name)).toEqual(['GA', 'PA', 'Val', 'GA_TEXT']);
        // the bystander is forwarded as-is
        expect(data[1]).toBe(lookupPA);
      });
    });

    it.each(modes)('supports chaining two joins on different fields (%s)', async (mode) => {
      const cfgs: Array<DataTransformerConfig<JoinByFieldOptions>> = [
        {
          id: DataTransformerID.joinByField,
          options: { byField: 'GA', mode, keepUnjoinedFrames: true },
        },
        {
          id: DataTransformerID.joinByField,
          options: { byField: 'PA', mode },
        },
      ];

      await expect(transformDataFrame(cfgs, [fact, lookupGA, lookupPA])).toEmitValuesWith((received) => {
        const data = received[0];
        expect(data).toHaveLength(1);
        // the join field is hoisted to the front, so PA leads rather than GA
        expect(data[0].fields.map((f) => f.name)).toEqual(['PA', 'GA', 'Val', 'GA_TEXT', 'PA_TEXT']);
        expect(data[0].fields.map((f) => f.values[0])).toEqual(['x', 'a', 1, 'Alpha', 'Ex']);
      });
    });

    it('drops frames without the join field when not enabled', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.joinByField,
        options: { byField: 'GA', mode: JoinMode.outer },
      };

      await expect(transformDataFrame([cfg], [fact, lookupGA, lookupPA])).toEmitValuesWith((received) => {
        const data = received[0];
        expect(data).toHaveLength(1);
        expect(data[0].fields.map((f) => f.name)).toEqual(['GA', 'PA', 'Val', 'GA_TEXT']);
      });
    });

    it('is a no-op when every frame has the join field', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.joinByField,
        options: { byField: 'GA', mode: JoinMode.outer, keepUnjoinedFrames: true },
      };

      await expect(transformDataFrame([cfg], [fact, lookupGA])).toEmitValuesWith((received) => {
        const data = received[0];
        expect(data).toHaveLength(1);
        expect(data[0].fields.map((f) => f.name)).toEqual(['GA', 'PA', 'Val', 'GA_TEXT']);
      });
    });

    it('has no effect without an explicit byField, since the join field is inferred', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.joinByField,
        options: { mode: JoinMode.outer, keepUnjoinedFrames: true },
      };

      const a = toDataFrame({
        refId: 'A',
        fields: [
          { name: 'time', type: FieldType.time, values: [1000, 2000] },
          { name: 'left', type: FieldType.number, values: [1, 2] },
        ],
      });
      const b = toDataFrame({
        refId: 'B',
        fields: [
          { name: 'time', type: FieldType.time, values: [1000, 2000] },
          { name: 'right', type: FieldType.number, values: [3, 4] },
        ],
      });

      await expect(transformDataFrame([cfg], [a, b])).toEmitValuesWith((received) => {
        const data = received[0];
        expect(data).toHaveLength(1);
        expect(data[0].fields.map((f) => f.name)).toEqual(['time', 'left', 'right']);
      });
    });

    it('forwards the bystander when only one frame has the join field', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.joinByField,
        options: { byField: 'GA', mode: JoinMode.outer, keepUnjoinedFrames: true },
      };

      // only the fact table has GA, so the join has a single participant
      await expect(transformDataFrame([cfg], [fact, lookupPA])).toEmitValuesWith((received) => {
        const data = received[0];
        expect(data).toHaveLength(2);
        expect(data[0].fields.map((f) => f.name)).toEqual(['GA', 'PA', 'Val']);
        expect(data[1]).toBe(lookupPA);
      });
    });

    it('does not rename the input frame when there is a single participant', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.joinByField,
        options: { byField: 'GA', mode: JoinMode.outer, keepUnjoinedFrames: true },
      };

      // joinDataFrames returns the frame itself when given one frame, so naming the
      // result must not write through to the caller's input
      await expect(transformDataFrame([cfg], [fact, lookupPA])).toEmitValuesWith((received) => {
        expect(received[0][0].refId).toBe('joinByField-A');
        expect(fact.refId).toBe('A');
      });
    });

    it('returns the input untouched when no frame has the join field', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.joinByField,
        options: { byField: 'nonexistent', mode: JoinMode.outer, keepUnjoinedFrames: true },
      };

      await expect(transformDataFrame([cfg], [fact, lookupGA, lookupPA])).toEmitValuesWith((received) => {
        const data = received[0];
        expect(data).toHaveLength(3);
        expect(data[0]).toBe(fact);
        expect(data[1]).toBe(lookupGA);
        expect(data[2]).toBe(lookupPA);
      });
    });

    it('names the joined frame after the participating frames only', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.joinByField,
        options: { byField: 'GA', mode: JoinMode.outer, keepUnjoinedFrames: true },
      };

      await expect(transformDataFrame([cfg], [fact, lookupGA, lookupPA])).toEmitValuesWith((received) => {
        const data = received[0];
        expect(data[0].refId).toBe('joinByField-A-B');
      });
    });
  });

  describe('inner join', () => {
    const seriesA = toDataFrame({
      name: 'A',
      fields: [
        { name: 'time', type: FieldType.time, values: [3000, 4000, 5000, 6000] },
        { name: 'temperature', type: FieldType.number, values: [10.3, 10.4, 10.5, 10.6] },
        { name: 'humidity', type: FieldType.number, values: [10000.3, 10000.4, 10000.5, 10000.6] },
      ],
    });

    const seriesB = toDataFrame({
      name: 'B',
      fields: [
        { name: 'time', type: FieldType.time, values: [1000, 3000, 5000, 7000] },
        { name: 'temperature', type: FieldType.number, values: [11.1, 10.3, 10.5, 11.7] },
        { name: 'humidity', type: FieldType.number, values: [11000.1, 10000.3, 10000.5, 11000.7] },
      ],
    });

    it('inner joins by time field', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.seriesToColumns,
        options: {
          byField: 'time',
          mode: JoinMode.inner,
        },
      };

      await expect(transformDataFrame([cfg], [seriesA, seriesB])).toEmitValuesWith((received) => {
        const data = received[0];
        const filtered = data[0];
        expect(filtered.fields).toMatchInlineSnapshot(`
          [
            {
              "config": {},
              "name": "time",
              "state": {},
              "type": "time",
              "values": [
                3000,
                5000,
              ],
            },
            {
              "config": {},
              "labels": {
                "name": "A",
              },
              "name": "temperature",
              "state": {},
              "type": "number",
              "values": [
                10.3,
                10.5,
              ],
            },
            {
              "config": {},
              "labels": {
                "name": "A",
              },
              "name": "humidity",
              "state": {},
              "type": "number",
              "values": [
                10000.3,
                10000.5,
              ],
            },
            {
              "config": {},
              "labels": {
                "name": "B",
              },
              "name": "temperature",
              "state": {},
              "type": "number",
              "values": [
                10.3,
                10.5,
              ],
            },
            {
              "config": {},
              "labels": {
                "name": "B",
              },
              "name": "humidity",
              "state": {},
              "type": "number",
              "values": [
                10000.3,
                10000.5,
              ],
            },
          ]
        `);
      });
    });

    it('inner joins by temperature field', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.seriesToColumns,
        options: {
          byField: 'temperature',
          mode: JoinMode.inner,
        },
      };

      await expect(transformDataFrame([cfg], [seriesA, seriesB])).toEmitValuesWith((received) => {
        const data = received[0];
        const filtered = data[0];
        expect(filtered.fields).toMatchInlineSnapshot(`
          [
            {
              "config": {},
              "name": "temperature",
              "state": {},
              "type": "number",
              "values": [
                10.3,
                10.5,
              ],
            },
            {
              "config": {},
              "labels": {
                "name": "A",
              },
              "name": "time",
              "state": {
                "multipleFrames": true,
              },
              "type": "time",
              "values": [
                3000,
                5000,
              ],
            },
            {
              "config": {},
              "labels": {
                "name": "A",
              },
              "name": "humidity",
              "state": {},
              "type": "number",
              "values": [
                10000.3,
                10000.5,
              ],
            },
            {
              "config": {},
              "labels": {
                "name": "B",
              },
              "name": "time",
              "state": {
                "multipleFrames": true,
              },
              "type": "time",
              "values": [
                3000,
                5000,
              ],
            },
            {
              "config": {},
              "labels": {
                "name": "B",
              },
              "name": "humidity",
              "state": {},
              "type": "number",
              "values": [
                10000.3,
                10000.5,
              ],
            },
          ]
        `);
      });
    });

    describe('Field names', () => {
      const seriesWithSameFieldAndDataFrameName = toDataFrame({
        name: 'temperature',
        fields: [
          { name: 'time', type: FieldType.time, values: [1000, 2000, 3000, 4000] },
          { name: 'temperature', type: FieldType.number, values: [1, 3, 5, 7] },
        ],
      });

      const seriesB = toDataFrame({
        name: 'B',
        fields: [
          { name: 'time', type: FieldType.time, values: [1000, 2000, 3000, 4000] },
          { name: 'temperature', type: FieldType.number, values: [2, 4, 6, 8] },
        ],
      });

      it('when dataframe and field share the same name then use the field name', async () => {
        const cfg: DataTransformerConfig<JoinByFieldOptions> = {
          id: DataTransformerID.seriesToColumns,
          options: {
            byField: 'time',
            mode: JoinMode.inner,
          },
        };

        await expect(transformDataFrame([cfg], [seriesWithSameFieldAndDataFrameName, seriesB])).toEmitValuesWith(
          (received) => {
            const data = received[0];
            const filtered = data[0];
            expect(filtered.fields).toMatchInlineSnapshot(`
              [
                {
                  "config": {},
                  "name": "time",
                  "state": {},
                  "type": "time",
                  "values": [
                    1000,
                    2000,
                    3000,
                    4000,
                  ],
                },
                {
                  "config": {},
                  "labels": {
                    "name": "temperature",
                  },
                  "name": "temperature",
                  "state": {},
                  "type": "number",
                  "values": [
                    1,
                    3,
                    5,
                    7,
                  ],
                },
                {
                  "config": {},
                  "labels": {
                    "name": "B",
                  },
                  "name": "temperature",
                  "state": {},
                  "type": "number",
                  "values": [
                    2,
                    4,
                    6,
                    8,
                  ],
                },
              ]
            `);
          }
        );
      });
    });

    // A frame that has no fields contributes no join values, so there is nothing for the other
    // frames to match against and an inner join must produce no rows. The outer join equivalent of
    // this test drops the empty frame and joins the rest instead.
    it('does not join if fields are missing', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.seriesToColumns,
        options: {
          byField: 'time',
          mode: JoinMode.inner,
        },
      };

      const frame1 = toDataFrame({
        name: 'A',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3] },
          { name: 'temperature', type: FieldType.number, values: [10, 11, 12] },
        ],
      });

      const frame2 = toDataFrame({
        name: 'B',
        fields: [],
      });

      const frame3 = toDataFrame({
        name: 'C',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3] },
          { name: 'temperature', type: FieldType.number, values: [20, 22, 24] },
        ],
      });

      await expect(transformDataFrame([cfg], [frame1, frame2, frame3])).toEmitValuesWith((received) => {
        const data = received[0];
        const filtered = data[0];
        expect(filtered.length).toBe(0);
        expect(filtered.fields).toMatchInlineSnapshot(`
          [
            {
              "config": {},
              "name": "time",
              "state": {},
              "type": "time",
              "values": [],
            },
            {
              "config": {},
              "labels": {
                "name": "A",
              },
              "name": "temperature",
              "state": {},
              "type": "number",
              "values": [],
            },
            {
              "config": {},
              "labels": {
                "name": "C",
              },
              "name": "temperature",
              "state": {},
              "type": "number",
              "values": [],
            },
          ]
        `);
      });
    });

    it('handles duplicate field name', async () => {
      const cfg: DataTransformerConfig<JoinByFieldOptions> = {
        id: DataTransformerID.seriesToColumns,
        options: {
          byField: 'time',
          mode: JoinMode.inner,
        },
      };

      const frame1 = toDataFrame({
        fields: [
          { name: 'time', type: FieldType.time, values: [1] },
          { name: 'temperature', type: FieldType.number, values: [10] },
        ],
      });

      const frame2 = toDataFrame({
        fields: [
          { name: 'time', type: FieldType.time, values: [1] },
          { name: 'temperature', type: FieldType.number, values: [20] },
        ],
      });

      await expect(transformDataFrame([cfg], [frame1, frame2])).toEmitValuesWith((received) => {
        const data = received[0];
        const filtered = data[0];
        expect(filtered.fields).toMatchInlineSnapshot(`
          [
            {
              "config": {},
              "name": "time",
              "state": {},
              "type": "time",
              "values": [
                1,
              ],
            },
            {
              "config": {},
              "labels": {},
              "name": "temperature",
              "state": {},
              "type": "number",
              "values": [
                10,
              ],
            },
            {
              "config": {},
              "labels": {},
              "name": "temperature",
              "state": {},
              "type": "number",
              "values": [
                20,
              ],
            },
          ]
        `);
      });
    });
  });

  describe('tolerance', () => {
    it.each([JoinMode.outer, JoinMode.inner])(
      'joins series with 1ms timestamp drift on recent rows in %s mode',
      async (mode) => {
        const cfg: DataTransformerConfig<JoinByFieldOptions> = {
          id: DataTransformerID.joinByField,
          options: { byField: 'time', mode, tolerance: 5 },
        };
        const series1 = toDataFrame({
          refId: 'A',
          fields: [
            { name: 'time', type: FieldType.time, values: [1000, 2000, 3000, 4000] },
            { name: 'value', type: FieldType.number, values: [1, 2, 3, 4] },
          ],
        });
        const series2 = toDataFrame({
          refId: 'B',
          fields: [
            { name: 'time', type: FieldType.time, values: [1000, 2000, 3001, 4001] },
            { name: 'value', type: FieldType.number, values: [10, 20, 30, 40] },
          ],
        });

        await expect(transformDataFrame([cfg], [series1, series2])).toEmitValuesWith((received) => {
          const joined = received[0][0];
          expect(joined.length).toBe(4);
          expect(joined.fields.map((f) => f.values)).toEqual([
            [1000, 2000, 3000, 4000],
            [1, 2, 3, 4],
            [10, 20, 30, 40],
          ]);
        });
      }
    );
  });
});
