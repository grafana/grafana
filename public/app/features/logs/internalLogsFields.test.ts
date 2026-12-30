import { createDataFrame, type Field, FieldType } from '@grafana/data';
import { addExtractedFields } from 'app/features/transformers/extractFields/extractFields';

import { isInternalLogsField } from './internalLogsFields';

const isInternal = (name: string, type: FieldType, config: Field['config'] = {}) => {
  const frame = createDataFrame({ fields: [{ name, type, config, values: [] }] });
  return isInternalLogsField(frame.fields[0], frame);
};

const getListedFields = (logIds: Array<Partial<Field>>) => {
  const frame = addExtractedFields(
    createDataFrame({
      fields: [
        { name: 'timestamp', type: FieldType.time, values: [1, 2, 3] },
        { name: 'body', type: FieldType.string, values: ['a', 'b', 'c'] },
        ...logIds,
        { name: 'labels', type: FieldType.other, values: [null, { app: 'web', id: 'order-1' }, { id: 'order-2' }] },
      ],
    }),
    { source: 'labels' }
  );
  return frame.fields.filter((field) => !isInternalLogsField(field, frame)).map(({ name }) => name);
};

describe('isInternalLogsField', () => {
  it.each([
    { name: 'id', type: FieldType.string },
    { name: 'labels', type: FieldType.other },
    { name: 'labelTypes', type: FieldType.other },
    { name: '__aggregated_metric__', type: FieldType.string },
    { name: '__pattern__', type: FieldType.string },
    { name: '__stream_shard__', type: FieldType.string },
    { name: '__time_shard__', type: FieldType.string },
  ])('counts a $name field of type $type as internal', ({ name, type }) => {
    expect(isInternal(name, type)).toBe(true);
  });

  it.each([
    { name: 'timestamp', type: FieldType.time },
    { name: 'body', type: FieldType.string },
    { name: 'severity', type: FieldType.string },
    { name: '__error__', type: FieldType.string },
    { name: 'id', type: FieldType.number },
    { name: 'labels', type: FieldType.string },
  ])('leaves a $name field of type $type to the user', ({ name, type }) => {
    expect(isInternal(name, type)).toBe(false);
  });

  it('counts a field that the data source hides as internal', () => {
    expect(isInternal('traceID', FieldType.string, { custom: { hidden: true } })).toBe(true);
    expect(isInternal('traceID', FieldType.string, { custom: { hidden: false } })).toBe(false);
  });

  it('leaves a label named id to the user when the logs have no id of their own', () => {
    expect(getListedFields([])).toEqual(['timestamp', 'body', 'app', 'id']);
  });

  it('counts the id of the logs as internal when there is a label named id too', () => {
    const logIds = { name: 'id', type: FieldType.string, values: ['log-1', 'order-1', 'log-3'] };

    expect(getListedFields([logIds])).toEqual(['timestamp', 'body', 'app', 'id 1']);
  });
});
