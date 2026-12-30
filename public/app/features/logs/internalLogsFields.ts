import { type DataFrame, type Field, FieldType } from '@grafana/data';

import { DATAPLANE_LABEL_TYPES_NAME, DATAPLANE_LABELS_NAME, LOGS_DATAPLANE_ID_NAME } from './logsFrame';

const INTERNAL_FIELD_TYPES: Record<string, FieldType> = {
  [LOGS_DATAPLANE_ID_NAME]: FieldType.string,
  [DATAPLANE_LABELS_NAME]: FieldType.other,
  [DATAPLANE_LABEL_TYPES_NAME]: FieldType.other,
};
const INTERNAL_LOKI_LABELS = new Set(['__aggregated_metric__', '__pattern__', '__stream_shard__', '__time_shard__']);

export const isInternalLokiLabel = (name: string) => INTERNAL_LOKI_LABELS.has(name);

export const isInternalLogsField = (field: Field, frame: DataFrame) =>
  (INTERNAL_FIELD_TYPES[field.name] === field.type && !isExtractedLabel(field, frame)) ||
  isInternalLokiLabel(field.name) ||
  Boolean(field.config?.custom?.hidden);

function isExtractedLabel({ name, values }: Field, { fields }: DataFrame) {
  const labels = fields.find((field) => field.name === DATAPLANE_LABELS_NAME)?.values;
  return values.length > 0 && values.every((value, row) => value === labels?.[row]?.[name]);
}
