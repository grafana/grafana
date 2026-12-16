import { type DataFrame, type LogLabelStatsModel } from '@grafana/data';

import { parseLogsFrame } from '../../logsFrame';
import { calculateStats } from '../../utils';

/**
 * Value stats for a field, computed like the log line details do: the proportion is relative to the lines that have
 * the field. Looks the field up like getFieldsWithStats does: a label wins over a field with the same name.
 */
export function getFieldValueStats(dataFrames: DataFrame[], fieldName: string): LogLabelStatsModel[] {
  const values: unknown[] = [];

  for (const dataFrame of dataFrames) {
    const logsFrame = parseLogsFrame(dataFrame);
    if (!logsFrame) {
      continue;
    }

    const labels = logsFrame.getLogFrameLabelsAsLabels();
    if (labels?.some((rowLabels) => fieldName in rowLabels)) {
      labels.forEach((rowLabels) => values.push(rowLabels[fieldName]));
      continue;
    }

    const field = [...logsFrame.extraFields, logsFrame.severityField].find(
      (candidate) => candidate?.name === fieldName
    );
    field?.values.forEach((value) => values.push(value));
  }

  return calculateStats(values);
}
