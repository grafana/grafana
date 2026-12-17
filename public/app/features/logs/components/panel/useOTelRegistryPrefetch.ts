import { useEffect } from 'react';

import { useFlagGrafanaOtelLogDetails } from '@grafana/runtime/internal';

import { OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME } from '../fieldSelector/logFields';
import { prefetchRegistryNamespaces } from '../otel/registry';

import { type LogListModel } from './processing';

function getAttributeNames(logs: LogListModel[]): Set<string> {
  const names = new Set<string>();
  const frames = new Set<LogListModel['dataFrame']>();

  for (const log of logs) {
    if (!log.otelLanguage) {
      continue;
    }
    Object.keys(log.labels).forEach((label) => names.add(label));
    frames.add(log.dataFrame);
  }
  frames.forEach((frame) => frame.fields.forEach((field) => names.add(field.name)));
  names.delete(OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME);

  return names;
}

/**
 * Looks up the semantic categories of the attributes of OTel logs as soon as they are listed, so they are
 * ready by the time a log line's details are opened. Does nothing when log details can't be opened.
 */
export function useOTelRegistryPrefetch(logs: LogListModel[], logDetailsEnabled: boolean) {
  const otelLogDetailsEnabled = useFlagGrafanaOtelLogDetails();
  const enabled = otelLogDetailsEnabled && logDetailsEnabled;

  useEffect(() => {
    if (!enabled) {
      return;
    }
    const names = getAttributeNames(logs);
    if (names.size) {
      prefetchRegistryNamespaces(names);
    }
  }, [logs, enabled]);
}
