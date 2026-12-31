import { lastValueFrom } from 'rxjs';

import {
  type DataFrame,
  DataFrameType,
  FieldType,
  standardTransformers,
  toDataFrame,
  transformDataFrame,
} from '@grafana/data';
import { mockTransformationsRegistry } from '@grafana/data/internal';
import { LOGS_DATAPLANE_BODY_NAME, LOGS_DATAPLANE_TIMESTAMP_NAME } from 'app/features/logs/logsFrame';

import { getLogsSystemTransformations, hasExtractedLabels, omitExtractedLabels } from './extractLogsFieldsTransform';

const labelsField = {
  name: 'labels',
  type: FieldType.other,
  values: [
    { service: 'frontend', level: 'info' },
    { service: 'backend', level: 'error' },
  ],
};

const logsFrame = toDataFrame({
  refId: 'A',
  meta: { type: DataFrameType.LogLines, custom: { limit: 100 } },
  fields: [
    { name: LOGS_DATAPLANE_TIMESTAMP_NAME, type: FieldType.time, values: [1, 2] },
    { name: LOGS_DATAPLANE_BODY_NAME, type: FieldType.string, values: ['log 1', 'log 2'] },
    labelsField,
  ],
});

const nonLogsFrame = toDataFrame({ refId: 'B', fields: [labelsField] });

const applySystemTransformations = (series: DataFrame[]) =>
  lastValueFrom(transformDataFrame(getLogsSystemTransformations({ series }), series));

const fieldNames = (frame: DataFrame) => frame.fields.map((field) => field.name);

describe('getLogsSystemTransformations', () => {
  beforeAll(() => {
    mockTransformationsRegistry([
      standardTransformers.mergeTransformer,
      standardTransformers.joinByFieldTransformer,
      standardTransformers.concatenateTransformer,
    ]);
  });

  it('appends a column for each label and keeps the metadata of the frame', async () => {
    const [extracted] = await applySystemTransformations([logsFrame]);

    expect(fieldNames(extracted)).toEqual(['timestamp', 'body', 'labels', 'service', 'level']);
    expect(extracted.fields[3].values).toEqual(['frontend', 'backend']);
    expect(extracted.meta).toEqual(logsFrame.meta);
    expect(hasExtractedLabels(extracted)).toBe(true);
  });

  it('extracts each logs frame once and leaves other frames with a labels field alone', async () => {
    const [first, other, second] = await applySystemTransformations([logsFrame, nonLogsFrame, logsFrame]);

    expect(fieldNames(first)).toEqual(['timestamp', 'body', 'labels', 'service', 'level']);
    expect(fieldNames(second)).toEqual(['timestamp', 'body', 'labels', 'service', 'level']);
    expect(other).toBe(nonLogsFrame);
  });

  it('does not extract again when another logs table already extracted the frame', async () => {
    const extracted = await applySystemTransformations([logsFrame]);

    expect(getLogsSystemTransformations({ series: extracted })).toEqual([]);
  });

  it.each([
    { id: 'merge', options: {} },
    { id: 'joinByField', options: { byField: 'Time' } },
    { id: 'concatenate', options: {} },
  ])('does not extract again after $id builds a new frame', async (transformation) => {
    const lokiFrame = (refId: string, time: number, app: string) => {
      const frame = toDataFrame({
        refId,
        fields: [
          { name: 'Time', type: FieldType.time, values: [time] },
          { name: 'Line', type: FieldType.string, values: [`log from ${app}`] },
          { name: 'labels', type: FieldType.other, values: [{ level: 'info', app }] },
        ],
      });
      Object.assign(frame.fields[2], { typeInfo: { frame: 'json.RawMessage' } });
      return frame;
    };
    const extracted = await applySystemTransformations([lokiFrame('A', 1, 'web'), lokiFrame('B', 2, 'db')]);
    expect(fieldNames(extracted[0])).toEqual(['Time', 'Line', 'labels', 'level', 'app']);

    const combined = await lastValueFrom(transformDataFrame([transformation], extracted));

    expect(combined).toHaveLength(1);
    expect(hasExtractedLabels(combined[0])).toBe(true);
    expect(getLogsSystemTransformations({ series: combined })).toEqual([]);
    expect(fieldNames(omitExtractedLabels(combined[0]))).not.toContain('level');
    expect(fieldNames(omitExtractedLabels(combined[0]))).toContain('labels');
  });

  it('registers nothing when no frame has log labels', () => {
    expect(getLogsSystemTransformations({ series: [nonLogsFrame] })).toEqual([]);
  });

  it('returns the same operator each time, so scenes does not see a changed pipeline', () => {
    const [first] = getLogsSystemTransformations({ series: [logsFrame] });
    const [second] = getLogsSystemTransformations({ series: [logsFrame] });

    expect(first).toBe(second);
  });
});

describe('omitExtractedLabels', () => {
  it('removes only the extracted columns, including one renamed because of a collision', async () => {
    const frame = toDataFrame({
      meta: { type: DataFrameType.LogLines },
      fields: [...logsFrame.fields, { name: 'level', type: FieldType.string, values: ['warn', 'warn'] }],
    });
    const [extracted] = await applySystemTransformations([frame]);
    expect(fieldNames(extracted)).toEqual(['timestamp', 'body', 'labels', 'level', 'service', 'level 1']);

    expect(fieldNames(omitExtractedLabels(extracted))).toEqual(['timestamp', 'body', 'labels', 'level']);
  });

  it('rebuilds a removed labels field from the columns that are left', async () => {
    const labels = [{ service: 'frontend', level: 'info' }, { service: 'backend' }];
    const frame = toDataFrame({
      meta: { type: DataFrameType.LogLines },
      fields: [...logsFrame.fields.slice(0, 2), { ...labelsField, values: labels }],
    });
    const [extracted] = await applySystemTransformations([frame]);
    const withoutLabels = { ...extracted, fields: extracted.fields.filter(({ name }) => name !== 'labels') };

    const restored = omitExtractedLabels(withoutLabels);

    expect(fieldNames(restored)).toEqual(['timestamp', 'body', 'labels']);
    expect(restored.fields[2].type).toBe(FieldType.other);
    expect(restored.fields[2].values).toEqual(labels);
  });

  it('returns a frame that was not extracted as is', () => {
    expect(omitExtractedLabels(logsFrame)).toBe(logsFrame);
  });
});
