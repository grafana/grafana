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

/** `meta.custom` key that lists the columns extracted before the frame reached the panel. */
const EXTRACTED_LABELS_META_KEY = 'logsTableExtractedLabels';

export function extractLogsFieldsTransform(dataFrame: DataFrame) {
  return dataFrame?.fields
    .filter((field: Field & { typeInfo?: { frame: string } }) => {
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
  const extracted = extractLogsFieldsTransform(frame).reduce(
    (current, { options }) => addExtractedFields(current, options),
    frame
  );

  return {
    ...extracted,
    meta: {
      ...extracted.meta,
      custom: {
        ...extracted.meta?.custom,
        [EXTRACTED_LABELS_META_KEY]: extracted.fields.slice(frame.fields.length).map((field) => field.name),
      },
    },
  };
}

export function hasExtractedLabels(frame: DataFrame): boolean {
  return frame.meta?.custom?.[EXTRACTED_LABELS_META_KEY] !== undefined;
}

/** The frame without the extracted columns, for readers that expect the query result. */
export function omitExtractedLabels(frame: DataFrame): DataFrame {
  if (!hasExtractedLabels(frame)) {
    return frame;
  }

  const extracted = new Set<string>(frame.meta?.custom?.[EXTRACTED_LABELS_META_KEY]);
  return { ...frame, fields: frame.fields.filter((field) => !extracted.has(field.name)) };
}
