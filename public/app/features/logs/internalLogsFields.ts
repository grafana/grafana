import { type Field, FieldType } from '@grafana/data';

import { DATAPLANE_LABEL_TYPES_NAME, DATAPLANE_LABELS_NAME, LOGS_DATAPLANE_ID_NAME } from './logsFrame';

const INTERNAL_FIELD_TYPES: Record<string, FieldType> = {
  [LOGS_DATAPLANE_ID_NAME]: FieldType.string,
  [DATAPLANE_LABELS_NAME]: FieldType.other,
  [DATAPLANE_LABEL_TYPES_NAME]: FieldType.other,
};
const INTERNAL_LOKI_LABELS = new Set(['__aggregated_metric__', '__pattern__', '__stream_shard__', '__time_shard__']);

export const isInternalLokiLabel = (name: string) => INTERNAL_LOKI_LABELS.has(name);

export const isInternalLogsField = ({ name, type, config }: Field) =>
  INTERNAL_FIELD_TYPES[name] === type || isInternalLokiLabel(name) || Boolean(config?.custom?.hidden);
