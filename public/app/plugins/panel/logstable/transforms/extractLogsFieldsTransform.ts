import { map } from 'rxjs';

import {
  type CustomTransformOperator,
  type DataFrame,
  DataFrameType,
  type Field,
  FieldType,
  type SystemTransformationsContext,
} from '@grafana/data';
import { addExtractedFields } from 'app/features/transformers/extractFields/extractFields';
import { FieldExtractorID } from 'app/features/transformers/extractFields/types';

type LogsField = Field & {
  typeInfo?: { frame: string };
  /**
   * Set when labels were extracted before the frame reached the panel: on the labels field and on each column that came
   * from it. It is on the fields because Merge, Join and Concatenate build a new frame, without the original `meta`.
   */
  labelExtraction?: 'source' | 'column';
};

export function extractLogsFieldsTransform(dataFrame: DataFrame) {
  return dataFrame?.fields
    .filter((field: LogsField) => {
      const isFieldLokiLabels =
        field.typeInfo?.frame === 'json.RawMessage' &&
        field.name === 'labels' &&
        dataFrame?.meta?.type !== DataFrameType.LogLines;
      const isFieldDataplaneLabels =
        field.name === 'labels' && field.type === FieldType.other && dataFrame?.meta?.type === DataFrameType.LogLines;
      return isFieldLokiLabels || isFieldDataplaneLabels;
    })
    .flatMap((field: Field) => {
      return [
        {
          id: 'extractFields',
          options: {
            format: FieldExtractorID.JSON,
            keepTime: false,
            replace: false,
            source: field.name,
          },
        },
      ];
    });
}

/**
 * Extracts label columns before field overrides and user transformations, so both can target them.
 *
 * Supplies an operator instead of an `extractFields` config because a config also runs on non-log frames that have a
 * `labels` field, and cannot record that it ran.
 */
export function getLogsSystemTransformations({ series }: SystemTransformationsContext): CustomTransformOperator[] {
  return series.some(needsLabelExtraction) ? [extractLabelsOperator] : [];
}

const extractLabelsOperator: CustomTransformOperator = () => (source) =>
  source.pipe(map((frames) => frames.map((frame) => (needsLabelExtraction(frame) ? extractLabels(frame) : frame))));

function needsLabelExtraction(frame: DataFrame): boolean {
  // A "-- Dashboard --" query can hand over frames that another logs table already extracted.
  return !hasExtractedLabels(frame) && extractLogsFieldsTransform(frame).length > 0;
}

function extractLabels(frame: DataFrame): DataFrame {
  const configs = extractLogsFieldsTransform(frame);
  const sources = new Set(configs.map(({ options }) => options.source));
  const extracted = configs.reduce((current, { options }) => addExtractedFields(current, options), frame);

  return {
    ...extracted,
    fields: extracted.fields.map((field, index): LogsField => {
      if (index >= frame.fields.length) {
        return { ...field, labelExtraction: 'column' };
      }
      return sources.has(field.name) ? { ...field, labelExtraction: 'source' } : field;
    }),
  };
}

export function hasExtractedLabels(frame: DataFrame): boolean {
  return frame.fields.some((field: LogsField) => field.labelExtraction !== undefined);
}

/**
 * The frame without the extracted columns, for readers that expect the query result. When a user transformation removed
 * the labels field, it is rebuilt from the columns, because those readers get every label from it.
 */
export function omitExtractedLabels(frame: DataFrame): DataFrame {
  if (!hasExtractedLabels(frame)) {
    return frame;
  }

  const fields = frame.fields.filter((field: LogsField) => field.labelExtraction !== 'column');
  if (!fields.some((field: LogsField) => field.labelExtraction === 'source')) {
    const columns = frame.fields.filter((field: LogsField) => field.labelExtraction === 'column');
    fields.push(buildLabelsField(columns, frame.length));
  }

  return { ...frame, fields };
}

function buildLabelsField(columns: Field[], length: number): LogsField {
  const values = Array.from({ length }, (_, row) =>
    Object.fromEntries(
      columns.filter(({ values }) => values[row] != null).map(({ name, values }) => [name, values[row]])
    )
  );

  return {
    name: 'labels',
    type: FieldType.other,
    typeInfo: { frame: 'json.RawMessage' },
    config: {},
    values,
  };
}
