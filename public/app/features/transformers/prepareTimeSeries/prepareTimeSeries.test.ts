import { firstValueFrom, of } from 'rxjs';

import {
  standardTransformers,
  toDataFrame,
  type DataFrame,
  FieldType,
  toDataFrameDTO,
  type DataFrameDTO,
  DataFrameType,
  getFrameDisplayName,
} from '@grafana/data';

import { getPrepareTimeSeriesTransformer, type PrepareTimeSeriesOptions, timeSeriesFormat } from './prepareTimeSeries';

const ctx = {
  interpolate: (v: string) => v,
};

describe('Prepare time series transformer', () => {
  const prepareTimeSeriesTransformer = getPrepareTimeSeriesTransformer();

  it('should transform wide to multi', () => {
    const source = [
      toDataFrame({
        name: 'wide',
        refId: 'A',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3, 4, 5, 6] },
          { name: 'count', type: FieldType.number, values: [10, 20, 30, 40, 50, 60] },
          { name: 'more', type: FieldType.number, values: [2, 3, 4, 5, 6, 7] },
        ],
      }),
    ];

    const config: PrepareTimeSeriesOptions = {
      format: timeSeriesFormat.TimeSeriesMulti,
    };

    expect(prepareTimeSeriesTransformer.transformer(config, ctx)(source)).toEqual([
      toEquableDataFrame({
        name: 'wide',
        refId: 'A',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3, 4, 5, 6] },
          { name: 'count', type: FieldType.number, values: [10, 20, 30, 40, 50, 60] },
        ] as DataFrame['fields'],
        meta: {
          type: DataFrameType.TimeSeriesMulti,
        },
        length: 6,
      }),
      toEquableDataFrame({
        name: 'wide',
        refId: 'A',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3, 4, 5, 6] },
          { name: 'more', type: FieldType.number, values: [2, 3, 4, 5, 6, 7] },
        ] as DataFrame['fields'],
        meta: {
          type: DataFrameType.TimeSeriesMulti,
        },
        length: 6,
      }),
    ]);
  });

  it('keeps enum indices and mappings local to each input frame', () => {
    const source = ['FALSE', 'UNKNOWN'].map((state, index) =>
      toDataFrame({
        refId: String(index),
        fields: [
          { name: 'time', type: FieldType.time, values: [2, 1] },
          {
            name: 'state',
            type: FieldType.enum,
            config: { type: { enum: { text: [state, 'ON'] } } },
            values: [1, 0],
          },
        ],
      })
    );

    for (const frame of source) {
      frame.fields[0].nanos = [20, 10];
    }
    const transform = prepareTimeSeriesTransformer.transformer({ format: timeSeriesFormat.TimeSeriesMulti }, ctx);
    const frames = transform(source);

    expect(frames).toHaveLength(2);
    for (const [i, frame] of frames.entries()) {
      expect(frame.refId).toBe(String(i));
      expect(frame.meta?.type).toBe(DataFrameType.TimeSeriesMulti);
      expect(frame.fields[0].values).toEqual([1, 2]);
      expect(frame.fields[0].nanos).toEqual([10, 20]);
      expect(source[i].fields[0].nanos).toEqual([20, 10]);
      expect(frame.fields[1]).toMatchObject({
        type: FieldType.enum,
        config: source[i].fields[1].config,
        values: [0, 1],
      });
      expect(source[i].fields[1].values).toEqual([1, 0]);
    }
  });

  it('separates same-name enum and numeric fields and retains string dimensions', () => {
    const source = toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: [2, 1, 1] },
        { name: 'region', type: FieldType.string, values: ['a', 'a/b', 'a'] },
        { name: 'zone', type: FieldType.string, values: ['b/c', 'c', 'b/c'] },
        ...['FALSE', 'UNKNOWN'].map((state) => ({
          name: 'state',
          type: FieldType.enum,
          labels: { sensor: state },
          config: { type: { enum: { text: [state, 'ON'] } } },
          values: [1, null, 0],
        })),
        { name: 'state', type: FieldType.number, values: [20, 30, 10] },
      ],
    });

    const transform = prepareTimeSeriesTransformer.transformer({ format: timeSeriesFormat.TimeSeriesMulti }, ctx);
    const frames = transform([source]);
    const values = frames.map((frame) => frame.fields[1]);

    expect(values).toHaveLength(6);
    expect(values).toContainEqual(
      expect.objectContaining({
        type: FieldType.number,
        labels: { region: 'a', zone: 'b/c' },
        values: [10, 20],
      })
    );
    for (const sensor of ['FALSE', 'UNKNOWN']) {
      const fields = values.filter((field) => field.labels?.sensor === sensor);
      expect(fields).toHaveLength(2);
      for (const field of fields) {
        expect(field.type).toBe(FieldType.enum);
        expect(field.config.type?.enum?.text).toEqual([sensor, 'ON']);
        expect(field.values).toEqual(field.labels?.region === 'a' ? [0, 1] : [null]);
      }
    }
  });

  it('gives enum field labels precedence over changing dimensions with the same name', () => {
    const source = toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: [1, 2] },
        { name: 'sensor', type: FieldType.string, values: ['x', 'y'] },
        { name: 'site', type: FieldType.string, values: ['east', 'east'] },
        ...['a', 'b'].map((sensor) => ({
          name: 'state',
          type: FieldType.enum,
          labels: { sensor },
          config: { type: { enum: { text: ['OFF', 'ON'] } } },
          values: [0, 1],
        })),
      ],
    });

    const transform = prepareTimeSeriesTransformer.transformer({ format: timeSeriesFormat.TimeSeriesMulti }, ctx);
    expect(transform([source]).map((frame) => frame.fields[1])).toMatchObject([
      { labels: { sensor: 'a', site: 'east' }, values: [0, 1] },
      { labels: { sensor: 'b', site: 'east' }, values: [0, 1] },
    ]);
  });

  it.each([false, true])('skips missing timestamps and undefined enum values with dimensions=%s', (partitioned) => {
    const source = toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: [3, undefined, 1, 4, null] },
        { name: 'state', type: FieldType.enum, values: [1, 0, null, undefined, 0] },
        ...(partitioned ? [{ name: 'sensor', type: FieldType.string, values: ['a', 'a', 'a', 'a', 'a'] }] : []),
      ],
    });
    source.fields[0].nanos = [10, 20, 30, 40, 50];

    const transform = prepareTimeSeriesTransformer.transformer({ format: timeSeriesFormat.TimeSeriesMulti }, ctx);
    expect(transform([source])).toMatchObject([
      {
        length: 2,
        fields: [{ values: [1, 3], nanos: [30, 10] }, { values: [null, 1] }],
      },
    ]);
  });

  it.each([false, true])('keeps raw boolean dimensions with enum=%s', (withEnum) => {
    const source = toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: [1, 2] },
        { name: 'active', type: FieldType.boolean, values: [false, true] },
        { name: 'value', type: FieldType.number, values: [10, 20] },
        ...(withEnum ? [{ name: 'state', type: FieldType.enum, values: [0, 1] }] : []),
      ],
    });

    const transform = prepareTimeSeriesTransformer.transformer({ format: timeSeriesFormat.TimeSeriesMulti }, ctx);
    const labels = transform([source]).map((frame) => frame.fields[1].labels?.active);
    expect(labels).toEqual(withEnum ? [false, true, false, true] : [false, true]);
  });

  it('keeps the last duplicate numeric field per label set alongside enums', () => {
    const source = toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: [1, 1] },
        { name: 'value', type: FieldType.number, labels: { id: 'a' }, values: [2, 1] },
        { name: 'value', type: FieldType.number, labels: { id: 'b' }, values: [4, 3] },
        { name: 'value', type: FieldType.number, labels: { id: 'a' }, values: [6, 5] },
        { name: 'value', type: FieldType.enum, values: [1, 0] },
      ],
    });
    source.fields[0].nanos = [20, 10];

    const transform = prepareTimeSeriesTransformer.transformer({ format: timeSeriesFormat.TimeSeriesMulti }, ctx);
    expect(transform([source]).map((frame) => frame.fields[1])).toMatchObject([
      { labels: { id: 'a' }, values: [5, 6] },
      { labels: { id: 'b' }, values: [3, 4] },
      { type: FieldType.enum, values: [0, 1] },
    ]);
  });

  it('drops fixed display names only when a field splits into multiple partitions', () => {
    const config = { displayName: 'Status', displayNameFromDS: 'State', type: { enum: { text: ['OFF', 'ON'] } } };
    const source = toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: [1, 2] },
        { name: 'sensor', type: FieldType.string, values: ['a', 'b'] },
        { name: 'state', type: FieldType.enum, config, values: [0, 1] },
        { name: 'other', type: FieldType.enum, config, values: [1, undefined] },
      ],
    });

    const transform = prepareTimeSeriesTransformer.transformer({ format: timeSeriesFormat.TimeSeriesMulti }, ctx);
    const fields = transform([source]).map((frame) => frame.fields[1]);
    expect(fields.map((field) => field.config)).toEqual([{ type: config.type }, { type: config.type }, config]);
    expect(source.fields[2].config).toMatchObject({ displayName: 'Status', displayNameFromDS: 'State' });
  });

  it('uses the first duplicate dimension for both grouping and labels', () => {
    const source = toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: [1, 2, 3] },
        { name: 'sensor', type: FieldType.string, values: ['a', 'a', 'b'] },
        { name: 'sensor', type: FieldType.string, values: ['x', 'y', 'x'] },
        { name: 'state', type: FieldType.enum, values: [0, 1, 2] },
      ],
    });

    const transform = prepareTimeSeriesTransformer.transformer({ format: timeSeriesFormat.TimeSeriesMulti }, ctx);
    expect(transform([source]).map((frame) => frame.fields[1])).toMatchObject([
      { labels: { sensor: 'a' }, values: [0, 1] },
      { labels: { sensor: 'b' }, values: [2] },
    ]);
  });

  it('keeps nanos aligned when sorting and partitioning equal millisecond timestamps', () => {
    const source = toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: [2, 1, 1, 1] },
        { name: 'sensor', type: FieldType.string, values: ['a', 'a', 'b', 'a'] },
        { name: 'state', type: FieldType.enum, values: [2, 1, 3, 0] },
      ],
    });
    source.fields[0].nanos = [5, 30, 20, 10];

    const transform = prepareTimeSeriesTransformer.transformer({ format: timeSeriesFormat.TimeSeriesMulti }, ctx);
    expect(transform([source])).toMatchObject([
      {
        length: 3,
        fields: [
          { values: [1, 1, 2], nanos: [10, 30, 5] },
          { labels: { sensor: 'a' }, values: [0, 1, 2] },
        ],
      },
      {
        length: 1,
        fields: [
          { values: [1], nanos: [20] },
          { labels: { sensor: 'b' }, values: [3] },
        ],
      },
    ]);
  });

  it('groups interleaved numeric states and converted enum labels by sensor', async () => {
    const source = toDataFrame({
      fields: [
        { name: 'SensorKey', type: FieldType.string, values: ['sens1', 'sens2', 'sens1', 'sens2'] },
        { name: 'Timestamp', type: FieldType.time, values: [3, 1, 1, 2] },
        { name: 'State', type: FieldType.number, values: [1, 0, 0, 1] },
        { name: 'Label', type: FieldType.string, values: ['TRUE', 'UNKNOWN', 'FALSE', 'WORKING'] },
      ],
    });

    const convert = standardTransformers.convertFieldTypeTransformer.operator(
      {
        conversions: [
          {
            targetField: 'Label',
            destinationType: FieldType.enum,
            enumConfig: { text: ['FALSE', 'TRUE', 'UNKNOWN', 'WORKING'] },
          },
        ],
      },
      ctx
    );
    const converted = await firstValueFrom(of([source]).pipe(convert));
    const transform = prepareTimeSeriesTransformer.transformer({ format: timeSeriesFormat.TimeSeriesMulti }, ctx);
    const frames = transform(converted);

    expect(frames).toHaveLength(4);
    for (const sensor of ['sens1', 'sens2']) {
      const series = frames.filter((frame) => frame.fields[1].labels?.SensorKey === sensor);
      expect(series).toHaveLength(2);
      for (const frame of series) {
        expect(frame.fields[0].values).toEqual(sensor === 'sens1' ? [1, 3] : [1, 2]);
      }
      const [state, label] = series.map((frame) => frame.fields[1]);
      expect(state).toMatchObject({ name: 'State', type: FieldType.number, values: [0, 1] });
      expect(label).toMatchObject({
        name: 'Label',
        type: FieldType.enum,
      });
      expect(label.values.map((index) => label.config.type?.enum?.text?.[index])).toEqual(
        sensor === 'sens1' ? ['FALSE', 'TRUE'] : ['UNKNOWN', 'WORKING']
      );
    }
  });

  it('should treat string fields as labels', () => {
    const source = [
      toDataFrame({
        name: 'wide',
        refId: 'A',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 1, 2, 2] },
          { name: 'region', type: FieldType.string, values: ['a', 'b', 'a', 'b'] },
          { name: 'count', type: FieldType.number, values: [10, 20, 30, 40] },
          { name: 'more', type: FieldType.number, values: [2, 3, 4, 5] },
        ],
      }),
    ];

    const config: PrepareTimeSeriesOptions = {
      format: timeSeriesFormat.TimeSeriesMulti,
    };

    const frames = prepareTimeSeriesTransformer.transformer(config, ctx)(source);
    expect(frames.length).toEqual(4);
    expect(
      frames.map((f) => ({
        name: getFrameDisplayName(f),
        labels: f.fields[1].labels,
        time: f.fields[0].values,
        values: f.fields[1].values,
      }))
    ).toMatchInlineSnapshot(`
      [
        {
          "labels": {
            "region": "a",
          },
          "name": "wide",
          "time": [
            1,
            2,
          ],
          "values": [
            10,
            30,
          ],
        },
        {
          "labels": {
            "region": "b",
          },
          "name": "wide",
          "time": [
            1,
            2,
          ],
          "values": [
            20,
            40,
          ],
        },
        {
          "labels": {
            "region": "a",
          },
          "name": "wide",
          "time": [
            1,
            2,
          ],
          "values": [
            2,
            4,
          ],
        },
        {
          "labels": {
            "region": "b",
          },
          "name": "wide",
          "time": [
            1,
            2,
          ],
          "values": [
            3,
            5,
          ],
        },
      ]
    `);
  });

  it('should transform all wide to multi when mixed', () => {
    const source = [
      toDataFrame({
        name: 'wide',
        refId: 'A',
        fields: [
          { name: 'time', type: FieldType.time, values: [0, 1, 2, 3, 4, 5] },
          { name: 'count', type: FieldType.number, values: [10, 20, 30, 40, 50, 60] },
          { name: 'another', type: FieldType.number, values: [2, 3, 4, 5, 6, 7] },
        ],
      }),
      toDataFrame({
        name: 'long',
        refId: 'B',
        fields: [
          { name: 'time', type: FieldType.time, values: [4, 5, 6, 7, 8, 9] },
          { name: 'value', type: FieldType.number, values: [2, 3, 4, 5, 6, 7] },
        ],
      }),
    ];

    const config: PrepareTimeSeriesOptions = {
      format: timeSeriesFormat.TimeSeriesMulti,
    };

    expect(prepareTimeSeriesTransformer.transformer(config, ctx)(source)).toEqual([
      toEquableDataFrame({
        name: 'wide',
        refId: 'A',
        fields: [
          { name: 'time', type: FieldType.time, values: [0, 1, 2, 3, 4, 5] },
          { name: 'another', type: FieldType.number, values: [2, 3, 4, 5, 6, 7] },
        ] as DataFrame['fields'],
        length: 6,
        meta: {
          type: DataFrameType.TimeSeriesMulti,
        },
      }),
      toEquableDataFrame({
        name: 'wide',
        refId: 'A',
        fields: [
          { name: 'time', type: FieldType.time, values: [0, 1, 2, 3, 4, 5] },
          { name: 'count', type: FieldType.number, values: [10, 20, 30, 40, 50, 60] },
        ] as DataFrame['fields'],
        length: 6,
        meta: {
          type: DataFrameType.TimeSeriesMulti,
        },
      }),
      toEquableDataFrame({
        name: 'long',
        refId: 'B',
        fields: [
          { name: 'time', type: FieldType.time, values: [4, 5, 6, 7, 8, 9] },
          { name: 'value', type: FieldType.number, values: [2, 3, 4, 5, 6, 7] },
        ] as DataFrame['fields'],
        length: 6,
        meta: {
          type: DataFrameType.TimeSeriesMulti,
        },
      }),
    ]);
  });

  it('should transform none when source only has long frames', () => {
    const source = [
      toDataFrame({
        name: 'long',
        refId: 'A',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3, 4, 5, 6] },
          { name: 'count', type: FieldType.number, values: [10, 20, 30, 40, 50, 60] },
        ],
      }),
      toDataFrame({
        name: 'long',
        refId: 'B',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3, 4, 5, 6] },
          { name: 'count', type: FieldType.number, values: [10, 20, 30, 40, 50, 60] },
        ],
      }),
    ];

    const config: PrepareTimeSeriesOptions = {
      format: timeSeriesFormat.TimeSeriesMulti,
    };

    expect(toEquableDataFrames(prepareTimeSeriesTransformer.transformer(config, ctx)(source))).toEqual(
      toEquableDataFrames(
        source.map((frame) => ({
          ...frame,
          meta: {
            type: DataFrameType.TimeSeriesMulti,
          },
        }))
      )
    );
  });

  it('should return empty array when no timeseries exist', () => {
    const source = [
      toDataFrame({
        name: 'wide',
        refId: 'A',
        fields: [
          { name: 'text', type: FieldType.string, values: ['a', 'z', 'b', 'x', 'c', 'b'] },
          { name: 'text', type: FieldType.string, values: ['a', 'z', 'b', 'x', 'c', 'b'] },
          { name: 'text', type: FieldType.string, values: ['a', 'z', 'b', 'x', 'c', 'b'] },
        ],
      }),
      toDataFrame({
        name: 'wide',
        refId: 'B',
        fields: [
          { name: 'text', type: FieldType.string, values: ['a', 'z', 'b', 'x', 'c', 'b'] },
          { name: 'text', type: FieldType.string, values: ['a', 'z', 'b', 'x', 'c', 'b'] },
          { name: 'text', type: FieldType.string, values: ['a', 'z', 'b', 'x', 'c', 'b'] },
        ],
      }),
    ];

    const config: PrepareTimeSeriesOptions = {
      format: timeSeriesFormat.TimeSeriesMulti,
    };

    expect(prepareTimeSeriesTransformer.transformer(config, ctx)(source)).toEqual([]);
  });

  it('should convert long to multi', () => {
    const source = [
      toDataFrame({
        name: 'long',
        refId: 'X',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 1, 2, 2, 3, 3] },
          { name: 'value', type: FieldType.number, values: [10, 20, 30, 40, 50, 60] },
          { name: 'region', type: FieldType.string, values: ['a', 'b', 'a', 'b', 'a', 'b'] },
        ],
      }),
    ];

    const config: PrepareTimeSeriesOptions = {
      format: timeSeriesFormat.TimeSeriesMulti,
    };

    const frames = prepareTimeSeriesTransformer.transformer(config, ctx)(source);
    expect(frames).toEqual([
      toEquableDataFrame({
        name: 'long',
        refId: 'X',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3] },
          { name: 'value', labels: { region: 'a' }, type: FieldType.number, values: [10, 30, 50] },
        ] as DataFrame['fields'],
        length: 3,
        meta: {
          type: DataFrameType.TimeSeriesMulti,
        },
      }),
      toEquableDataFrame({
        name: 'long',
        refId: 'X',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3] },
          { name: 'value', labels: { region: 'b' }, type: FieldType.number, values: [20, 40, 60] },
        ] as DataFrame['fields'],
        length: 3,
        meta: {
          type: DataFrameType.TimeSeriesMulti,
        },
      }),
    ]);
  });

  it('should migrate many to multi and still convert correctly', () => {
    const source = [
      toDataFrame({
        name: 'wants-to-be-many',
        refId: 'X',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 1, 2, 2, 3, 3] },
          { name: 'value', type: FieldType.number, values: [10, 20, 30, 40, 50, 60] },
          { name: 'region', type: FieldType.string, values: ['a', 'b', 'a', 'b', 'a', 'b'] },
        ],
      }),
    ];

    const config: PrepareTimeSeriesOptions = {
      format: timeSeriesFormat.TimeSeriesMany,
    };

    const frames = prepareTimeSeriesTransformer.transformer(config, ctx)(source);

    expect(frames).toEqual([
      toEquableDataFrame({
        name: 'wants-to-be-many',
        refId: 'X',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3] },
          { name: 'value', labels: { region: 'a' }, type: FieldType.number, values: [10, 30, 50] },
        ] as DataFrame['fields'],
        length: 3,
        meta: {
          type: DataFrameType.TimeSeriesMulti,
        },
      }),
      toEquableDataFrame({
        name: 'wants-to-be-many',
        refId: 'X',
        fields: [
          { name: 'time', type: FieldType.time, values: [1, 2, 3] },
          { name: 'value', labels: { region: 'b' }, type: FieldType.number, values: [20, 40, 60] },
        ] as DataFrame['fields'],
        length: 3,
        meta: {
          type: DataFrameType.TimeSeriesMulti,
        },
      }),
    ]);
  });

  it('should handle long to wide', () => {
    expect(
      prepareTimeSeriesTransformer.transformer(
        {
          format: timeSeriesFormat.TimeSeriesWide,
        },
        ctx
      )([
        toDataFrame({
          meta: { type: DataFrameType.TimeSeriesLong },
          refId: 'A',
          fields: [
            { name: 'time', type: FieldType.time, values: [1, 1, 2, 2, 3, 3] },
            { name: 'speed', type: FieldType.number, values: [4, 5, 6, 7, 8, 9] },
            { name: 'sensor', type: FieldType.string, values: ['a', 'b', 'a', 'b', 'a', 'b'] },
          ],
        }),
      ])
    ).toMatchSnapshot();
  });

  it('should handle long to multi', () => {
    expect(
      prepareTimeSeriesTransformer.transformer(
        {
          format: timeSeriesFormat.TimeSeriesMulti,
        },
        ctx
      )([
        toDataFrame({
          meta: { type: DataFrameType.TimeSeriesLong },
          refId: 'A',
          fields: [
            { name: 'time', type: FieldType.time, values: [1, 1, 2, 2, 3, 3] },
            { name: 'speed', type: FieldType.number, values: [4, 5, 6, 7, 8, 9] },
            { name: 'sensor', type: FieldType.string, values: ['a', 'b', 'a', 'b', 'a', 'b'] },
          ],
        }),
      ])
    ).toMatchSnapshot(); // ???? expecting a single frame!!!!
  });
});

function toEquableDataFrame(source: DataFrame): DataFrame {
  return toDataFrame({
    meta: undefined,
    ...source,
    fields: source.fields.map((field) => {
      return {
        ...field,
        config: {},
      };
    }),
  });
}

function toEquableDataFrames(data: DataFrame[]): DataFrameDTO[] {
  return data.map((frame) => toDataFrameDTO(frame));
}
