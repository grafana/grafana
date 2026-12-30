import { type Field, FieldType } from '@grafana/data';

import { isInternalLogsField } from './internalLogsFields';

const createField = (name: string, type: FieldType, config: Field['config'] = {}): Field => ({
  name,
  type,
  config,
  values: [],
});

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
    expect(isInternalLogsField(createField(name, type))).toBe(true);
  });

  it.each([
    { name: 'timestamp', type: FieldType.time },
    { name: 'body', type: FieldType.string },
    { name: 'severity', type: FieldType.string },
    { name: '__error__', type: FieldType.string },
    { name: 'id', type: FieldType.number },
    { name: 'labels', type: FieldType.string },
  ])('leaves a $name field of type $type to the user', ({ name, type }) => {
    expect(isInternalLogsField(createField(name, type))).toBe(false);
  });

  it('counts a field that the data source hides as internal', () => {
    expect(isInternalLogsField(createField('traceID', FieldType.string, { custom: { hidden: true } }))).toBe(true);
    expect(isInternalLogsField(createField('traceID', FieldType.string, { custom: { hidden: false } }))).toBe(false);
  });
});
