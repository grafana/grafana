import { map } from 'rxjs/operators';

import {
  type SynchronousDataTransformerInfo,
  type DataFrame,
  DataFrameType,
  FieldType,
  DataTransformerID,
  outerJoinDataFrames,
  fieldMatchers,
  FieldMatcherID,
  type Field,
  MutableDataFrame,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { type Labels } from 'app/types/unified-alerting-dto';

import { partitionByValues } from '../partitionByValues/partitionByValues';

/**
 * There is currently an effort to figure out consistent names
 * for the various formats/types we produce and use.
 *
 * This transformer will eventually include the required metadata that can assert
 * a DataFrame[] is of a given type
 *
 * @internal -- TBD
 */

export enum timeSeriesFormat {
  TimeSeriesWide = 'wide',
  TimeSeriesLong = 'long',
  TimeSeriesMulti = 'multi',

  /** @deprecated use multi */
  TimeSeriesMany = 'many',
}

export type PrepareTimeSeriesOptions = {
  format: timeSeriesFormat;
};

function getTimeOrder(time: Field): number[] | undefined {
  const compare = (a: number, b: number) =>
    (time.values[a] ?? Infinity) - (time.values[b] ?? Infinity) || (time.nanos?.[a] ?? 0) - (time.nanos?.[b] ?? 0);

  for (let i = 1; i < time.values.length; i++) {
    if (compare(i - 1, i) > 0) {
      return Array.from({ length: time.values.length }, (_, index) => index).sort(compare);
    }
  }
  return undefined;
}

function toTimeSeriesMulti(data: DataFrame[]): DataFrame[] {
  if (!Array.isArray(data) || data.length === 0) {
    return data;
  }

  const result: DataFrame[] = [];
  for (const source of data) {
    // Long conversion merges values by name, but each enum field owns its own index-to-text mapping.
    const hasEnum = source.fields.some((field) => field.type === FieldType.enum);
    const frame = hasEnum ? source : toTimeSeriesLong([source])[0];
    const timeField = frame?.fields.find((field) => field.type === FieldType.time);
    if (!timeField) {
      continue;
    }
    const order = hasEnum ? getTimeOrder(timeField) : undefined;
    const valueFields: Field[] = [];
    const labelFields: Field[] = [];
    const numericIndices = new Map<string, number>();
    for (const field of frame.fields) {
      switch (field.type) {
        case FieldType.enum:
          valueFields.push(field);
          break;
        case FieldType.number: {
          if (!hasEnum) {
            valueFields.push(field);
            break;
          }
          // Long conversion keeps the last value for each numeric name and label set.
          const key = JSON.stringify([field.name, field.labels]);
          const index = numericIndices.get(key) ?? valueFields.length;
          numericIndices.set(key, index);
          valueFields[index] = field;
          break;
        }
        case FieldType.boolean:
        case FieldType.string:
          // Match long conversion's first dimension per name.
          if (!labelFields.some((label) => label.name === field.name)) {
            labelFields.push(field);
          }
          break;
      }
    }

    for (const field of valueFields) {
      // As in long conversion, field labels override dimensions of the same name.
      const dimensions = labelFields.filter((label) => !Object.hasOwn(field.labels ?? {}, label.name));
      if (hasEnum || dimensions.length) {
        type frameBuilder = {
          time: number[];
          nanos?: number[];
          value: number[];
          labels: Labels;
        };
        const builders = new Map<string, frameBuilder>();
        for (let row = 0; row < frame.length; row++) {
          const i = order?.[row] ?? row;
          const time = timeField.values[i];
          const value = field.values[i];
          if (value === undefined || time == null) {
            continue; // skip values left over from join
          }

          const key = dimensions.length ? JSON.stringify(dimensions.map((label) => label.values[i])) : '';
          let builder = builders.get(key);
          if (!builder) {
            builder = {
              time: [],
              nanos: timeField.nanos ? [] : undefined,
              value: [],
              labels: { ...field.labels },
            };
            for (const label of dimensions) {
              builder.labels[label.name] = label.values[i];
            }
            builders.set(key, builder);
          }
          builder.time.push(time);
          if (timeField.nanos) {
            builder.nanos?.push(timeField.nanos[i]);
          }
          builder.value.push(value);
        }

        let config = field.config;
        if (hasEnum && builders.size > 1 && (config.displayName || config.displayNameFromDS)) {
          config = { ...config };
          delete config.displayName;
          delete config.displayNameFromDS;
        }

        for (const b of builders.values()) {
          result.push({
            name: frame.name,
            refId: frame.refId,
            meta: {
              ...frame.meta,
              type: DataFrameType.TimeSeriesMulti,
            },
            fields: [
              {
                ...timeField,
                values: b.time,
                ...(b.nanos && { nanos: b.nanos }),
              },
              {
                ...field,
                config,
                values: b.value,
                labels: dimensions.length ? b.labels : field.labels,
              },
            ],
            length: b.time.length,
          });
        }
      } else {
        result.push({
          name: frame.name,
          refId: frame.refId,
          meta: {
            ...frame.meta,
            type: DataFrameType.TimeSeriesMulti,
          },
          fields: [timeField, field],
          length: frame.length,
        });
      }
    }
  }
  return result;
}

function toTimeSeriesLong(data: DataFrame[]): DataFrame[] {
  if (!Array.isArray(data) || data.length === 0) {
    return data;
  }

  const result: DataFrame[] = [];
  for (const frame of data) {
    let timeField: Field | undefined;
    const uniqueValueNames: string[] = [];
    const uniqueValueNamesToType: Record<string, FieldType> = {};
    const uniqueLabelKeys: Record<string, boolean> = {};
    const labelKeyToWideIndices: Record<string, number[]> = {};
    const uniqueFactorNamesToWideIndex: Record<string, number> = {};

    for (let fieldIndex = 0; fieldIndex < frame.fields.length; fieldIndex++) {
      const field = frame.fields[fieldIndex];

      switch (field.type) {
        case FieldType.string:
        case FieldType.boolean:
          if (field.name in uniqueFactorNamesToWideIndex) {
            // TODO error?
          } else {
            uniqueFactorNamesToWideIndex[field.name] = fieldIndex;
            uniqueLabelKeys[field.name] = true;
          }
          break;
        case FieldType.time:
          if (!timeField) {
            timeField = field;
            break;
          }
        default:
          if (field.name in uniqueValueNamesToType) {
            const type = uniqueValueNamesToType[field.name];

            if (field.type !== type) {
              // TODO error?
              continue;
            }
          } else {
            uniqueValueNamesToType[field.name] = field.type;
            uniqueValueNames.push(field.name);
          }

          const tKey = JSON.stringify(field.labels);
          const wideIndices = labelKeyToWideIndices[tKey];

          if (wideIndices !== undefined) {
            wideIndices.push(fieldIndex);
          } else {
            labelKeyToWideIndices[tKey] = [fieldIndex];
          }

          if (field.labels != null) {
            for (const labelKey in field.labels) {
              uniqueLabelKeys[labelKey] = true;
            }
          }
      }
    }

    if (!timeField) {
      continue;
    }

    type TimeWideRowIndex = {
      time: number;
      wideRowIndex: number;
    };
    const sortedTimeRowIndices: TimeWideRowIndex[] = [];
    const sortedUniqueLabelKeys: string[] = [];
    const uniqueFactorNames: string[] = [];
    const uniqueFactorNamesWithWideIndices: string[] = [];

    for (let wideRowIndex = 0; wideRowIndex < frame.length; wideRowIndex++) {
      sortedTimeRowIndices.push({ time: timeField.values[wideRowIndex], wideRowIndex: wideRowIndex });
    }

    for (const labelKeys in labelKeyToWideIndices) {
      sortedUniqueLabelKeys.push(labelKeys);
    }
    for (const labelKey in uniqueLabelKeys) {
      uniqueFactorNames.push(labelKey);
    }
    for (const name in uniqueFactorNamesToWideIndex) {
      uniqueFactorNamesWithWideIndices.push(name);
    }

    sortedTimeRowIndices.sort((a, b) => a.time - b.time);
    sortedUniqueLabelKeys.sort();
    uniqueFactorNames.sort();
    uniqueValueNames.sort();

    const longFrame = new MutableDataFrame({
      ...frame,
      meta: { ...frame.meta, type: DataFrameType.TimeSeriesLong },
      fields: [{ name: timeField.name, type: timeField.type }],
    });

    for (const name of uniqueValueNames) {
      longFrame.addField({ name: name, type: uniqueValueNamesToType[name] });
    }

    for (const name of uniqueFactorNames) {
      longFrame.addField({ name: name, type: FieldType.string });
    }

    for (const timeWideRowIndex of sortedTimeRowIndices) {
      const { time, wideRowIndex } = timeWideRowIndex;

      for (const labelKeys of sortedUniqueLabelKeys) {
        const rowValues: Record<string, unknown> = {};

        for (const name of uniqueFactorNamesWithWideIndices) {
          rowValues[name] = frame.fields[uniqueFactorNamesToWideIndex[name]].values[wideRowIndex];
        }

        let index = 0;

        for (const wideFieldIndex of labelKeyToWideIndices[labelKeys]) {
          const wideField = frame.fields[wideFieldIndex];

          if (index++ === 0 && wideField.labels != null) {
            for (const labelKey in wideField.labels) {
              rowValues[labelKey] = wideField.labels[labelKey];
            }
          }

          rowValues[wideField.name] = wideField.values[wideRowIndex];
        }

        rowValues[timeField.name] = time;
        longFrame.add(rowValues);
      }
    }

    result.push(longFrame);
  }

  return result;
}

function longToMultiTimeSeries(frame: DataFrame): DataFrame[] {
  // All the string fields
  const matcher = (field: Field) => field.type === FieldType.string;

  // transform one dataFrame at a time and concat into DataFrame[]
  return partitionByValues(frame, matcher).map((frame) => {
    if (!frame.meta) {
      frame.meta = {};
    }
    frame.meta.type = DataFrameType.TimeSeriesMulti;
    return frame;
  });
}

export const getPrepareTimeSeriesTransformer: () => SynchronousDataTransformerInfo<PrepareTimeSeriesOptions> = () => ({
  id: DataTransformerID.prepareTimeSeries,
  name: t('transformers.prepare-time-series.name.prepare-time-series', 'Prepare time series'),
  description: t(
    'transformers.prepare-time-series.description.stretch-data-frames',
    'Stretch data frames from the wide format into the long format.'
  ),
  defaultOptions: {},

  operator: (options, ctx) => (source) =>
    source.pipe(map((data) => getPrepareTimeSeriesTransformer().transformer(options, ctx)(data))),

  transformer: (options: PrepareTimeSeriesOptions) => {
    const format = options?.format ?? timeSeriesFormat.TimeSeriesWide;
    if (format === timeSeriesFormat.TimeSeriesMany || format === timeSeriesFormat.TimeSeriesMulti) {
      return toTimeSeriesMulti;
    } else if (format === timeSeriesFormat.TimeSeriesLong) {
      return toTimeSeriesLong;
    }
    const joinBy = fieldMatchers.get(FieldMatcherID.firstTimeField).get({});

    // Single TimeSeriesWide frame (joined by time)
    return (data: DataFrame[]) => {
      if (!data.length) {
        return [];
      }

      // Convert long to wide first
      const join: DataFrame[] = [];
      for (const df of data) {
        if (df.meta?.type === DataFrameType.TimeSeriesLong) {
          longToMultiTimeSeries(df).forEach((v) => join.push(v));
        } else {
          join.push(df);
        }
      }

      // Join by the first frame
      const frame = outerJoinDataFrames({
        frames: join,
        joinBy,
        keepOriginIndices: true,
      });
      if (frame) {
        if (!frame.meta) {
          frame.meta = {};
        }
        frame.meta.type = DataFrameType.TimeSeriesWide;
        return [frame];
      }
      return [];
    };
  },
});
