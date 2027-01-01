import { toDataFrame } from '../dataframe/processDataFrame';
import {
  type DataFrame,
  TIME_SERIES_TIME_FIELD_NAME,
  FieldType,
  TIME_SERIES_VALUE_FIELD_NAME,
} from '../types/dataFrame';

import {
  cacheFieldDisplayNames,
  cacheFieldUniqueIds,
  getFieldDisplayName,
  getFieldUniqueId,
  getFrameDisplayName,
} from './fieldState';

interface TitleScenario {
  frames: DataFrame[];
  frameIndex?: number; // assume 0
  fieldIndex?: number; // assume 0
}

function checkScenario(scenario: TitleScenario): string {
  const frame = scenario.frames[scenario.frameIndex ?? 0];
  const field = frame.fields[scenario.fieldIndex ?? 0];
  return getFieldDisplayName(field, frame, scenario.frames);
}

describe('getFieldDisplayName', () => {
  it('Should add suffix for comparison frames', () => {
    const frame = toDataFrame({
      meta: {
        timeCompare: {
          diffMs: -86400000,
          isTimeShiftQuery: true,
        },
      },
      fields: [
        { name: TIME_SERIES_TIME_FIELD_NAME, values: [1, 2, 3], type: FieldType.time },
        {
          name: 'Value 1',
          values: [1, 2, 3],
          type: FieldType.number,
          config: {
            displayName: 'ServerA',
          },
        },
        {
          name: 'Value 2',
          values: [1, 2, 3],
          type: FieldType.number,
          config: {
            displayNameFromDS: 'ServerB',
          },
        },
        {
          name: 'Value 3',
          values: [1, 2, 3],
          type: FieldType.number,
        },
      ],
    });

    expect(getFieldDisplayName(frame.fields[1], frame)).toBe('ServerA (comparison)');
    expect(getFieldDisplayName(frame.fields[2], frame)).toBe('ServerB (comparison)');
    expect(getFieldDisplayName(frame.fields[3], frame)).toBe('Value 3 (comparison)');
  });

  // #126189 acceptance criteria — the legend/tooltip should name a compare series
  // "{series name} (comparison)". These guard the label-derived and no-suffix paths.
  it('Should add the (comparison) suffix to label-derived names', () => {
    // A single label across the frame renders as just the label value (e.g. "a"), matching how the
    // non-comparison legend would name it — the compare series only differs by the suffix.
    const frame = toDataFrame({
      meta: { timeCompare: { diffMs: -86400000, isTimeShiftQuery: true } },
      fields: [
        { name: TIME_SERIES_TIME_FIELD_NAME, values: [1, 2, 3], type: FieldType.time },
        { name: TIME_SERIES_VALUE_FIELD_NAME, values: [1, 2, 3], type: FieldType.number, labels: { pod: 'a' } },
      ],
    });

    expect(getFieldDisplayName(frame.fields[1], frame, [frame])).toBe('a (comparison)');
  });

  it('Should add the (comparison) suffix to multi-label names', () => {
    const frame = toDataFrame({
      meta: { timeCompare: { diffMs: -86400000, isTimeShiftQuery: true } },
      fields: [
        { name: TIME_SERIES_TIME_FIELD_NAME, values: [1, 2, 3], type: FieldType.time },
        {
          name: TIME_SERIES_VALUE_FIELD_NAME,
          values: [1, 2, 3],
          type: FieldType.number,
          labels: { pod: 'a', container: 'x' },
        },
      ],
    });

    expect(getFieldDisplayName(frame.fields[1], frame, [frame])).toBe('{container="x", pod="a"} (comparison)');
  });

  it('Should not add the (comparison) suffix for non-comparison frames', () => {
    const frame = toDataFrame({
      fields: [
        { name: TIME_SERIES_TIME_FIELD_NAME, values: [1, 2, 3], type: FieldType.time },
        { name: 'Value 1', values: [1, 2, 3], type: FieldType.number, config: { displayName: 'ServerA' } },
        { name: TIME_SERIES_VALUE_FIELD_NAME, values: [1, 2, 3], type: FieldType.number, labels: { pod: 'a' } },
      ],
    });

    expect(getFieldDisplayName(frame.fields[1], frame)).toBe('ServerA');
    expect(getFieldDisplayName(frame.fields[2], frame, [frame])).not.toContain('(comparison)');
  });

  it('Should pair a current series and its compare series by name plus a suffix', () => {
    const currentFrame = toDataFrame({
      refId: 'A',
      fields: [
        { name: TIME_SERIES_TIME_FIELD_NAME, values: [1, 2, 3], type: FieldType.time },
        { name: 'Value', values: [1, 2, 3], type: FieldType.number, config: { displayName: 'ServerA' } },
      ],
    });
    const compareFrame = toDataFrame({
      refId: 'A-compare',
      meta: { timeCompare: { diffMs: -86400000, isTimeShiftQuery: true } },
      fields: [
        { name: TIME_SERIES_TIME_FIELD_NAME, values: [1, 2, 3], type: FieldType.time },
        { name: 'Value', values: [1, 2, 3], type: FieldType.number, config: { displayName: 'ServerA' } },
      ],
    });

    const currentName = getFieldDisplayName(currentFrame.fields[1], currentFrame);
    const compareName = getFieldDisplayName(compareFrame.fields[1], compareFrame);

    expect(currentName).toBe('ServerA');
    expect(compareName).toBe(`${currentName} (comparison)`);
  });

  it('Should remove common labels', () => {
    const frame = toDataFrame({
      fields: [
        { name: TIME_SERIES_TIME_FIELD_NAME, values: [1, 2, 3], type: FieldType.time },
        {
          name: 'Value 1',
          values: [1, 2, 3],
          type: FieldType.number,
          labels: { __name__: 'up', varying: '1', common: 'common' },
        },
        {
          name: 'Value 2',
          values: [1, 2, 3],
          type: FieldType.number,
          labels: { __name__: 'up', varying: '2', common: 'common' },
        },
      ],
    });
    expect(getFieldDisplayName(frame.fields[1], frame, [frame], { __name__: 'up', common: 'common' })).toBe(
      'Value 1 {varying="1"}'
    );
    expect(getFieldDisplayName(frame.fields[2], frame, [frame], { __name__: 'up', common: 'common' })).toBe(
      'Value 2 {varying="2"}'
    );
  });
});

describe('getFrameDisplayName', () => {
  it('Should use the query reference when only time fields remain', () => {
    const frame = toDataFrame({
      refId: 'A',
      fields: [{ name: TIME_SERIES_TIME_FIELD_NAME, type: FieldType.time, values: [1, 2, 3] }],
    });

    expect(getFrameDisplayName(frame)).toBe('Series (A)');
  });

  it('Should return frame name if set', () => {
    const frame = toDataFrame({
      name: 'Series A',
      fields: [{ name: 'Field 1' }],
    });
    expect(getFrameDisplayName(frame)).toBe('Series A');
  });

  it('Should return field name', () => {
    const frame = toDataFrame({
      fields: [{ name: 'Field 1' }],
    });
    expect(getFrameDisplayName(frame)).toBe('Field 1');
  });

  it('Should return all field names', () => {
    const frame = toDataFrame({
      fields: [{ name: 'Field A' }, { name: 'Field B' }],
    });
    expect(getFrameDisplayName(frame)).toBe('Field A, Field B');
  });

  it.each([
    { refId: 'A', index: undefined, expected: 'Series (A)' },
    { refId: undefined, index: 2, expected: 'Series (2)' },
    { refId: undefined, index: undefined, expected: 'Series' },
  ])('returns $expected for a frame containing only time fields', ({ refId, index, expected }) => {
    const frame = toDataFrame({
      refId,
      fields: [{ name: TIME_SERIES_TIME_FIELD_NAME, values: [1000, 2000], type: FieldType.time }],
    });

    expect(getFrameDisplayName(frame, index)).toBe(expected);
  });

  it('Should return labels if single field with labels', () => {
    const frame = toDataFrame({
      fields: [{ name: 'value', labels: { server: 'A' } }],
    });

    expect(getFrameDisplayName(frame)).toBe('value A');
  });

  it('Should return field names when labels object exist but has no keys', () => {
    const frame = toDataFrame({
      fields: [{ name: 'value', labels: {} }],
    });
    expect(getFrameDisplayName(frame)).toBe('value');
  });

  it('Should return value field name if single value field', () => {
    const frame = toDataFrame({
      fields: [
        { name: TIME_SERIES_TIME_FIELD_NAME, values: [1, 2, 3], type: FieldType.time },
        {
          name: TIME_SERIES_VALUE_FIELD_NAME,
          values: [1, 2, 3],
          type: FieldType.number,
          config: {
            displayName: 'ServerA',
          },
        },
      ],
    });

    expect(getFrameDisplayName(frame, 1)).toBe('ServerA');
  });
});

describe('Check field state calculations (displayName and id)', () => {
  it('should use field name if no frame name', () => {
    const title = checkScenario({
      frames: [
        toDataFrame({
          fields: [{ name: 'Field 1' }],
        }),
      ],
    });
    expect(title).toEqual('Field 1');
  });

  it('should use only field name if only one series', () => {
    const title = checkScenario({
      frames: [
        toDataFrame({
          name: 'Series A',
          fields: [{ name: 'Field 1' }],
        }),
      ],
    });
    expect(title).toEqual('Field 1');
  });

  it('should use frame name and field name if more than one frame', () => {
    const title = checkScenario({
      frames: [
        toDataFrame({
          name: 'Series A',
          fields: [{ name: 'Field 1' }],
        }),
        toDataFrame({
          name: 'Series B',
          fields: [{ name: 'Field 1' }],
        }),
      ],
    });
    expect(title).toEqual('Series A Field 1');
  });

  it('should add field name count to name if it exists more than once and is equal to TIME_SERIES_VALUE_FIELD_NAME', () => {
    const title = checkScenario({
      frames: [
        toDataFrame({
          fields: [{ name: TIME_SERIES_VALUE_FIELD_NAME }, { name: TIME_SERIES_VALUE_FIELD_NAME }],
        }),
      ],
    });
    const title2 = checkScenario({
      frames: [
        toDataFrame({
          fields: [{ name: TIME_SERIES_VALUE_FIELD_NAME }, { name: TIME_SERIES_VALUE_FIELD_NAME }],
        }),
      ],
      fieldIndex: 1,
    });

    expect(title).toEqual('Value 1');
    expect(title2).toEqual('Value 2');
  });

  it('should add field name count to name if field name exists more than once', () => {
    const title2 = checkScenario({
      frames: [
        toDataFrame({
          fields: [{ name: 'A' }, { name: 'A' }],
        }),
      ],
      fieldIndex: 1,
    });

    expect(title2).toEqual('A 2');
  });

  it('should only use label value if only one label', () => {
    const title = checkScenario({
      frames: [
        toDataFrame({
          fields: [{ name: 'Value', labels: { server: 'Server A' } }],
        }),
      ],
    });
    expect(title).toEqual('Server A');
  });

  it('should use label value only if all series have same name', () => {
    const title = checkScenario({
      frames: [
        toDataFrame({
          name: 'cpu',
          fields: [{ name: 'Value', labels: { server: 'Server A' } }],
        }),
        toDataFrame({
          name: 'cpu',
          fields: [{ name: 'Value', labels: { server: 'Server A' } }],
        }),
      ],
    });
    expect(title).toEqual('Server A');
  });

  it('should use label name and value if more than one label', () => {
    const title = checkScenario({
      frames: [
        toDataFrame({
          fields: [{ name: 'Value', labels: { server: 'Server A', mode: 'B' } }],
        }),
      ],
    });
    expect(title).toEqual('{mode="B", server="Server A"}');
  });

  it('should use field name even when it is TIME_SERIES_VALUE_FIELD_NAME if there are no labels', () => {
    const title = checkScenario({
      frames: [
        toDataFrame({
          fields: [{ name: TIME_SERIES_VALUE_FIELD_NAME, labels: {} }],
        }),
      ],
    });
    expect(title).toEqual('Value');
  });

  it('should use series name when field name is TIME_SERIES_VALUE_FIELD_NAME and there are no labels ', () => {
    const title = checkScenario({
      frames: [
        toDataFrame({
          name: 'Series A',
          fields: [{ name: TIME_SERIES_VALUE_FIELD_NAME, labels: {} }],
        }),
      ],
    });
    expect(title).toEqual('Series A');
  });

  it('should reder loki frames', () => {
    const title = checkScenario({
      frames: [
        toDataFrame({
          refId: 'A',
          fields: [
            { name: 'time', type: FieldType.time },
            {
              name: 'line',
              labels: { host: 'ec2-13-53-116-156.eu-north-1.compute.amazonaws.com', region: 'eu-north1' },
            },
          ],
        }),
      ],
      fieldIndex: 1,
    });
    expect(title).toEqual('line {host="ec2-13-53-116-156.eu-north-1.compute.amazonaws.com", region="eu-north1"}');
  });
});

describe('cacheFieldDisplayNames', () => {
  it('caches child display names after a missing nested cell', () => {
    const child = toDataFrame({ fields: [{ name: 'Temperature', values: [20] }] });
    const frame = toDataFrame({
      fields: [{ name: 'rows', type: FieldType.nestedFrames, values: [undefined, [child]] }],
    });

    cacheFieldDisplayNames([frame]);

    expect(child.fields[0].state?.displayName).toBe('Temperature');
  });

  it('ignores invalid entries when caching display names for sibling frames', () => {
    const first = toDataFrame({ name: 'A', fields: [{ name: 'Temperature', values: [20] }] });
    const second = toDataFrame({ name: 'B', fields: [{ name: 'Temperature', values: [21] }] });
    const frame = toDataFrame({
      fields: [{ name: 'rows', type: FieldType.nestedFrames, values: [[first, undefined, null, second]] }],
    });

    cacheFieldDisplayNames([frame]);

    expect(first.fields[0].state?.displayName).toBe('A Temperature');
    expect(second.fields[0].state?.displayName).toBe('B Temperature');
  });
});

describe('getFieldUniqueId', () => {
  // Display names set through config, so several fields can share one.
  const frameOf = (...displayNames: string[]) =>
    toDataFrame({
      fields: displayNames.map((displayName, index) => ({ name: `f${index}`, config: { displayName } })),
    });
  const ids = (frame: DataFrame) => frame.fields.map((field) => getFieldUniqueId(field, frame));

  it('keeps a unique display name and numbers the ones fields share, in field order', () => {
    expect(ids(frameOf('Value', 'Temperature', 'Value'))).toEqual(['Value [1]', 'Temperature', 'Value [2]']);
  });

  it('skips suffixes that are real display names', () => {
    expect(ids(frameOf('Value', 'Value [1]', 'Value', 'Value [3]'))).toEqual([
      'Value [2]',
      'Value [1]',
      'Value [4]',
      'Value [3]',
    ]);
  });

  it('gives a suffix to a shared display name that looks like a suffix', () => {
    expect(ids(frameOf('Value [1]', 'Value', 'Value [1]', 'Value'))).toEqual([
      'Value [1] [1]',
      'Value [2]',
      'Value [1] [2]',
      'Value [3]',
    ]);
  });

  it('gives the same ids eagerly and on demand', () => {
    const eager = frameOf('Same', 'Other', 'Same');
    cacheFieldUniqueIds([eager]);

    expect(eager.fields.map((field) => field.state?.uniqueId)).toEqual(['Same [1]', 'Other', 'Same [2]']);
    expect(ids(frameOf('Same', 'Other', 'Same'))).toEqual(['Same [1]', 'Other', 'Same [2]']);
  });

  it('caches the frames it gets but not their nested frames, which can be absent', () => {
    const child = frameOf('X', 'X');
    const frame = toDataFrame({
      fields: [
        { name: 'a', config: { displayName: 'Same' } },
        { name: 'rows', type: FieldType.nestedFrames, values: [[child], undefined] },
      ],
    });
    cacheFieldUniqueIds([frame]);

    expect(frame.fields.map((field) => field.state?.uniqueId)).toEqual(['Same', 'rows']);
    expect(child.fields.map((field) => field.state?.uniqueId)).toEqual([undefined, undefined]);
  });

  it('returns the cached id until the frame is cached again', () => {
    const frame = frameOf('Value', 'Value');
    const [first, second] = frame.fields;
    expect(getFieldUniqueId(second, frame)).toBe('Value [2]');

    second.state!.displayName = 'Other';
    expect(getFieldUniqueId(second, frame)).toBe('Value [2]');
    cacheFieldUniqueIds([frame]);
    expect(ids(frame)).toEqual(['Value', 'Other']);

    const grown = { ...frame, fields: [first, second, ...frameOf('Value').fields] };
    cacheFieldUniqueIds([grown]);
    expect(ids(grown)).toEqual(['Value [1]', 'Other', 'Value [2]']);
  });

  it('returns the cached id without a frame', () => {
    const frame = frameOf('Value', 'Value');
    cacheFieldUniqueIds([frame]);
    expect(getFieldUniqueId(frame.fields[1])).toBe('Value [2]');
  });
});
